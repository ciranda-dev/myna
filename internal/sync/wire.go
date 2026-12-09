// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"time"

	kolocodec "github.com/ciranda-dev/kolo-codec"
	koloswarm "github.com/ciranda-dev/kolo-swarm"
	kolotransport "github.com/ciranda-dev/kolo-transport"
)

// The arara tag predates the rename to Myna: devices of either name read each other's messages.
const (
	msgTag = "arara/sync/msg/v1"

	msgHello   = 1 // a: this device's certificate, b: the group ID or nothing, flag: an admin of the group
	msgJoin    = 2 // a: the braid join request with the device proof
	msgWelcome = 3 // a: the braid welcome
	msgKeys    = 4 // a: data keys, sent only to devices in the roster
	msgRemoved = 5 // a: the revocation of the receiver's certificate
	msgOffer   = 6 // a: a certificate offer for the receiver, when the approver that linked it is being removed

	maxMsgA  = 1 << 20
	maxMsgB  = 4 << 10
	maxFrame = maxMsgA + maxMsgB + 64

	tagBraid = 'b'
	tagCtl   = 'k'
	tagWait  = 5 * time.Second
	codeBad  = 3
)

type msg struct {
	kind uint64
	a, b []byte
	flag bool
}

func (m msg) encode() []byte {
	var e kolocodec.Encoder
	e.PutString(msgTag)
	e.PutUvarint(m.kind)
	e.PutBytes(m.a)
	e.PutBytes(m.b)
	e.PutBool(m.flag)
	return e.Bytes()
}

func decodeMsg(b []byte) (msg, error) {
	var m msg
	d := kolocodec.NewDecoder(b)
	if t, err := d.String(len(msgTag)); err != nil || t != msgTag {
		return m, errMalformed
	}
	var err error
	if m.kind, err = d.Uvarint(); err != nil || m.kind < msgHello || m.kind > msgOffer {
		return m, errMalformed
	}
	if m.a, err = d.Bytes(maxMsgA); err != nil {
		return m, errMalformed
	}
	if m.b, err = d.Bytes(maxMsgB); err != nil {
		return m, errMalformed
	}
	if m.flag, err = d.Bool(); err != nil || d.Done() != nil {
		return m, errMalformed
	}
	return m, nil
}

func writeFrame(w io.Writer, m msg) error {
	body := m.encode()
	frame := binary.AppendUvarint(make([]byte, 0, len(body)+binary.MaxVarintLen64), uint64(len(body)))
	_, err := w.Write(append(frame, body...))
	return err
}

func readFrame(r *bufio.Reader) (msg, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return msg{}, err
	}
	if n > maxFrame {
		return msg{}, errMalformed
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return msg{}, err
	}
	return decodeMsg(body)
}

// mux splits one connection between the braid and this package's control messages: kolo-swarm keeps one connection per
// device and the braid must be the only acceptor of its streams, so every stream starts with a tag byte, as in the
// Kolo Group example.
type mux struct {
	conn  koloswarm.Conn
	braid *part
	ctl   *part
	wg    sync.WaitGroup
}

func newMux(c koloswarm.Conn) *mux {
	m := &mux{conn: c}
	m.braid, m.ctl = m.newPart(tagBraid), m.newPart(tagCtl)
	return m
}

func (m *mux) newPart(tag byte) *part {
	ctx, cancel := context.WithCancel(m.conn.Context())
	return &part{m: m, tag: tag, ctx: ctx, cancel: cancel, uni: make(chan *kolotransport.ReceiveStream), bidi: make(chan *kolotransport.Stream)}
}

func (m *mux) run(safe func(func()) func()) {
	m.wg.Go(safe(func() {
		for {
			st, err := m.conn.AcceptUniStream(m.conn.Context())
			if err != nil {
				return
			}
			m.wg.Go(safe(func() { handoff(m, st, false, func(p *part) chan *kolotransport.ReceiveStream { return p.uni }) }))
		}
	}))
	m.wg.Go(safe(func() {
		for {
			st, err := m.conn.AcceptStream(m.conn.Context())
			if err != nil {
				return
			}
			m.wg.Go(safe(func() { handoff(m, st, true, func(p *part) chan *kolotransport.Stream { return p.bidi }) }))
		}
	}))
}

func (m *mux) stop() {
	m.braid.cancel()
	m.ctl.cancel()
	m.wg.Wait()
}

type tagged interface {
	io.Reader
	SetReadDeadline(time.Time) error
	CancelRead(code uint64) error
}

func handoff[S tagged](m *mux, st S, bidi bool, ch func(*part) chan S) {
	refuse := func() {
		st.CancelRead(codeBad)
		if s, ok := any(st).(*kolotransport.Stream); ok {
			s.CancelWrite(codeBad)
		}
	}
	st.SetReadDeadline(time.Now().Add(tagWait))
	var tag [1]byte
	if _, err := io.ReadFull(st, tag[:]); err != nil || (tag[0] != tagBraid && (bidi || tag[0] != tagCtl)) {
		refuse()
		return
	}
	st.SetReadDeadline(time.Time{})
	p := m.braid
	if tag[0] == tagCtl {
		p = m.ctl
	}
	select {
	case ch(p) <- st:
	case <-p.ctx.Done():
		refuse()
	}
}

// part is one side of a connection, with the methods kolo-braid needs of a connection; Close ends the part only.
type part struct {
	m      *mux
	tag    byte
	ctx    context.Context
	cancel context.CancelFunc
	uni    chan *kolotransport.ReceiveStream
	bidi   chan *kolotransport.Stream
}

var errPartClosed = errors.New("sync: connection part closed")

func (p *part) RemotePublicKey() ed25519.PublicKey { return p.m.conn.RemotePublicKey() }
func (p *part) Context() context.Context           { return p.ctx }
func (p *part) Close() error                       { p.cancel(); return nil }
func (p *part) CloseWithError(uint64, string) error {
	p.cancel()
	return nil
}

func (p *part) OpenStream(ctx context.Context) (*kolotransport.Stream, error) {
	if p.ctx.Err() != nil {
		return nil, errPartClosed
	}
	st, err := p.m.conn.OpenStream(ctx)
	if err != nil {
		return nil, err
	}
	st.SetWriteDeadline(time.Now().Add(tagWait))
	if _, err := st.Write([]byte{p.tag}); err != nil {
		st.CancelWrite(codeBad)
		st.CancelRead(codeBad)
		return nil, err
	}
	st.SetWriteDeadline(time.Time{})
	return st, nil
}

func (p *part) OpenUniStream(ctx context.Context) (*kolotransport.SendStream, error) {
	if p.ctx.Err() != nil {
		return nil, errPartClosed
	}
	st, err := p.m.conn.OpenUniStream(ctx)
	if err != nil {
		return nil, err
	}
	st.SetWriteDeadline(time.Now().Add(tagWait))
	if _, err := st.Write([]byte{p.tag}); err != nil {
		st.CancelWrite(codeBad)
		return nil, err
	}
	st.SetWriteDeadline(time.Time{})
	return st, nil
}

func (p *part) AcceptStream(ctx context.Context) (*kolotransport.Stream, error) {
	return accept(ctx, p, p.bidi)
}

func (p *part) AcceptUniStream(ctx context.Context) (*kolotransport.ReceiveStream, error) {
	return accept(ctx, p, p.uni)
}

func accept[S any](ctx context.Context, p *part, ch chan S) (S, error) {
	var zero S
	select {
	case st := <-ch:
		return st, nil
	case <-p.ctx.Done():
		return zero, errPartClosed
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
