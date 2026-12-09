// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	koloid "github.com/ciranda-dev/kolo-id"
	invite "github.com/ciranda-dev/kolo-invite"
	koloswarm "github.com/ciranda-dev/kolo-swarm"
	"rsc.io/qr"
)

const (
	linkPrefix    = "myna://link/"
	oldLinkPrefix = "arara://link/"
)

// DeviceInvite is what an approving device shows to link a new one: valid 10 minutes, for one device.
type DeviceInvite struct {
	Code      string
	Link      string
	QR        []byte // PNG of Link
	ExpiresAt time.Time
}

// LinkRequest is a new device waiting for the person to type the 12 digits it shows.
type LinkRequest struct {
	ID      string    `json:"id"`
	Label   string    `json:"label"` // "Mac · 1a2b3c"
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Device  string    `json:"device"`
	AskedAt time.Time `json:"askedAt"`
	invite  invite.ID
}

type joinWait struct {
	code  invite.Code
	ch    chan *koloswarm.Peer
	found bool // a lookup found the inviting device; guarded by Node.mu
}

// NewDeviceInvite makes a one-use link for a new device, on a device that can approve devices.
func (n *Node) NewDeviceInvite() (DeviceInvite, error) {
	n.mu.Lock()
	cert, b := n.cert, n.braid
	n.mu.Unlock()
	if b == nil {
		return DeviceInvite{}, ErrNotReady
	}
	if !cert.Approver() {
		return DeviceInvite{}, ErrNotApprover
	}
	code, info, err := n.inv.CreateDevice(&invite.DeviceOptions{TTL: cmp.Or(n.cfg.tune.linkTTL, defaultLinkTTL)})
	if err != nil {
		return DeviceInvite{}, err
	}
	if c, err := invite.Parse(code); err == nil {
		n.mu.Lock()
		n.inviteTopics[c.Topic()] = info.Expires.Add(devicePendingTTL)
		n.mu.Unlock()
	}
	link := linkPrefix + code
	q, err := qr.Encode(link, qr.H)
	if err != nil {
		return DeviceInvite{}, err
	}
	q.Scale = 8
	return DeviceInvite{Code: code, Link: link, QR: q.PNG(), ExpiresAt: info.Expires}, nil
}

// Pending lists the devices waiting for approval, oldest first.
func (n *Node) Pending() []LinkRequest {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]LinkRequest, 0, len(n.requests))
	for _, r := range n.requests {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b LinkRequest) int { return a.AskedAt.Compare(b.AskedAt) })
	return out
}

// Approve links the new device that shows these 12 digits: this device signs its certificate. Wrong digits are
// ErrWrongDigits and do not use the link up.
func (n *Node) Approve(digits string) error {
	n.mu.Lock()
	cert := n.cert
	n.mu.Unlock()
	if cert == nil || !cert.Approver() {
		return ErrNotApprover
	}
	m, err := n.inv.MatchDevice(digits)
	if errors.Is(err, invite.ErrFingerprint) {
		return ErrWrongDigits
	}
	if err != nil {
		return err
	}
	if err := n.inv.ApproveDevice(m, &invite.DeviceApproval{Signer: n.id, Cert: cert, Serial: 1}); err != nil {
		return err
	}
	n.mu.Lock()
	r := n.requests[m.Request()]
	delete(n.requests, m.Request())
	n.mu.Unlock()
	n.emit(Event{Kind: EventLink, Step: "approved", Device: r.Device})
	n.emit(Event{Kind: EventRequests})
	return nil
}

// Deny refuses a waiting device; the link it used can no longer be used.
func (n *Node) Deny(requestID string) error {
	id, err := strconv.ParseUint(requestID, 10, 64)
	if err != nil {
		return invite.ErrNotFound
	}
	err = n.inv.Deny(invite.RequestID(id))
	n.mu.Lock()
	delete(n.requests, invite.RequestID(id))
	n.mu.Unlock()
	n.emit(Event{Kind: EventRequests})
	return err
}

func (n *Node) inviteLoop() {
	for {
		ev, err := n.inv.Next(n.ctx)
		if err != nil {
			return
		}
		switch ev.Kind {
		case invite.Requested:
			lr, err := n.inv.PendingLink(ev.Request)
			if err != nil {
				n.inv.Deny(ev.Request)
				continue
			}
			kind, name := splitName(lr.Name)
			dev := hex.EncodeToString(lr.Device)
			r := LinkRequest{ID: strconv.FormatUint(uint64(ev.Request), 10), Label: kind + " · " + dev[:6], Kind: kind, Name: name,
				Device: dev, AskedAt: time.Now(), invite: lr.Invite}
			n.mu.Lock()
			n.requests[ev.Request] = r
			n.mu.Unlock()
			n.emit(Event{Kind: EventLink, Step: "request", Device: dev})
		case invite.Withdrawn:
			n.mu.Lock()
			delete(n.requests, ev.Request)
			n.mu.Unlock()
		case invite.Ended:
			n.mu.Lock()
			for id, r := range n.requests {
				if r.invite == ev.Invite {
					delete(n.requests, id)
				}
			}
			n.mu.Unlock()
		}
		n.emit(Event{Kind: EventRequests})
	}
}

// ParseLink reads a myna://link/ link, an arara://link/ one made before the rename, or a bare code, ignoring spaces
// and line breaks.
func ParseLink(s string) (invite.Code, error) {
	if len(s) > 1024 {
		return invite.Code{}, invite.ErrInvalidCode
	}
	s = strings.Join(strings.Fields(s), "")
	return invite.Parse(strings.TrimPrefix(strings.TrimPrefix(s, linkPrefix), oldLinkPrefix))
}

// Join links this new device with a link from a device of the account. It finds that device, shows the 12 digits in an
// EventLink event (Step "waiting", with the time left), waits until the person types them there, keeps the
// certificate, and returns once the account and its data key arrived. A failed Join can be tried again with a new link.
func (n *Node) Join(ctx context.Context, link, name string) error {
	code, err := ParseLink(link)
	if err != nil {
		return err
	}
	n.mu.Lock()
	switch {
	case n.cert != nil:
		n.mu.Unlock()
		return ErrLinked
	case n.joinWait != nil:
		n.mu.Unlock()
		return errors.New("sync: already joining")
	}
	w := &joinWait{code: code, ch: make(chan *koloswarm.Peer, 1)}
	n.joinWait = w
	n.mu.Unlock()
	stopWaiting := func() {
		n.mu.Lock()
		n.joinWait = nil
		n.mu.Unlock()
	}
	defer stopWaiting()
	n.emit(Event{Kind: EventLink, Step: "looking"})
	lo, hi := n.retry()
	for wait := lo; ; wait = min(2*wait, hi) {
		err := n.sw.Join(ctx, code.Topic(), &koloswarm.JoinOptions{Lookup: true})
		if err == nil {
			break
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-n.ctx.Done():
			t.Stop()
			return ErrClosed
		case <-t.C:
		}
	}
	defer n.sw.Leave(code.Topic())
	// Nothing found in time says so; the lookups go on.
	notFound := time.AfterFunc(cmp.Or(n.cfg.tune.linkFind, unseenAfter), func() {
		n.mu.Lock()
		missing := n.joinWait == w && !w.found
		n.mu.Unlock()
		if missing {
			n.emit(Event{Kind: EventLink, Step: "notfound"})
		}
	})
	defer notFound.Stop()
	var got *invite.DeviceLink
	for {
		var p *koloswarm.Peer
		select {
		case p = <-w.ch:
			notFound.Stop()
		case <-ctx.Done():
			return ctx.Err()
		case <-n.ctx.Done():
			return ErrClosed
		}
		n.emit(Event{Kind: EventLink, Step: "found"})
		digits, err := invite.DeviceFingerprint(code, p.PublicKey(), n.id.PublicKey())
		if err != nil {
			return err
		}
		n.emit(Event{Kind: EventLink, Step: "waiting", Digits: digits, Deadline: time.Now().Add(devicePendingTTL)})
		got, err = invite.JoinDevice(ctx, p.Conn(), n.id, code, &invite.DeviceJoinOptions{Name: requestName(name), FirstDevice: true})
		// the swarm closed this connection for a newer one to the inviter before the request reached it: ask on that one
		if errors.Is(err, invite.ErrUnreachable) && ctx.Err() == nil {
			p.Conn().Close()
			continue
		}
		n.sw.Leave(code.Topic())
		p.Conn().Close()
		if err != nil {
			return err
		}
		break
	}
	stopWaiting()
	n.emit(Event{Kind: EventLink, Step: "approved"})
	if n.cfg.CertPath != "" {
		if err := koloid.SaveCert(n.cfg.CertPath, got.Cert); err != nil {
			return err
		}
	}
	n.setPerson(got.Cert, got.Person)
	n.emit(Event{Kind: EventLink, Step: "receiving"})
	n.joinTopic()
	select {
	case <-n.keyReady:
	case <-ctx.Done():
		return ctx.Err()
	case <-n.ctx.Done():
		return ErrClosed
	}
	n.emit(Event{Kind: EventLink, Step: "done"})
	return nil
}

func (n *Node) offerJoin(p *koloswarm.Peer) bool {
	n.mu.Lock()
	w := n.joinWait
	n.mu.Unlock()
	if w == nil || !w.code.Matches(p.PublicKey()) {
		return false
	}
	// the newest connection to the inviter is the one the swarm keeps
	select {
	case <-w.ch:
	default:
	}
	select {
	case w.ch <- p:
	default:
	}
	return true
}

func deviceKind() string {
	switch runtime.GOOS {
	case "darwin":
		return "Mac"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return runtime.GOOS
}

// requestName is what the approving device reads: the kind of this computer and the name the person gave it, within
// kolo-invite's 64 bytes and single spaces.
func requestName(name string) string {
	s := deviceKind() + " · " + cmp.Or(strings.Join(strings.Fields(name), " "), "New device")
	for len(s) > 64 {
		_, size := utf8.DecodeLastRuneInString(s)
		s = strings.TrimSpace(s[:len(s)-size])
	}
	return strings.TrimSuffix(strings.TrimSpace(s), " ·")
}

func splitName(s string) (kind, name string) {
	if k, rest, ok := strings.Cut(s, " · "); ok {
		return k, rest
	}
	if k, ok := strings.CutSuffix(s, " ·"); ok {
		return k, ""
	}
	return "Device", s
}

func hexKey(k []byte) string { return hex.EncodeToString(k) }
