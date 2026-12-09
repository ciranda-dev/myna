// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"cmp"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	kolorelay "github.com/ciranda-dev/kolo-relay"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	koloswarm "github.com/ciranda-dev/kolo-swarm"
)

// The way to another device, only from kolo-swarm's events: unseen is not found since this one joined the topic, no_path
// is found but no connection worked, through the relays either.
const (
	ReachUnseen = "unseen"
	ReachNoPath = "no_path"
)

const (
	unseenAfter = 45 * time.Second
	noPathFresh = 5 * time.Minute
	// kolo-dht keeps a record 20 minutes after its last refresh: unreachable longer, the device refreshes it, so it is on.
	recordLife = 22 * time.Minute
)

// Reach is the way to one device of the roster that is not syncing with this one. Sure: no_path past recordLife.
type Reach struct {
	Device string    `json:"device"`
	State  string    `json:"state"`
	Since  time.Time `json:"since"`
	Sure   bool      `json:"sure"`
}

// RelayState is the reservation at one of Config.Relays as the swarm last reported it; Err says why it is not held.
type RelayState struct {
	Key  string `json:"key"`
	Held bool   `json:"held"`
	Err  string `json:"err,omitempty"`
}

const (
	RelayNotAllowed  = "not_allowed"
	RelayWrongKey    = "wrong_key"
	RelayBusy        = "busy"
	RelayUnreachable = "unreachable"
	RelayIdle        = "idle"
	RelayUnusable    = "unusable"
)

type reachState struct {
	found       bool
	first, last time.Time // the current run of Unreachable events
}

func (n *Node) reachOf(key string) *reachState {
	r := n.reach[key]
	if r == nil {
		r = &reachState{}
		n.reach[key] = r
	}
	return r
}

// onSwarm records what Found, Unreachable, Connected and RelayChanged say about other devices and relays.
func (n *Node) onSwarm(ev koloswarm.Event) {
	key := ev.PublicKey
	if ev.Peer != nil {
		key = ev.Peer.PublicKey()
	}
	k := hex.EncodeToString(key)
	now := time.Now()
	n.mu.Lock()
	w := n.joinWait
	ours := n.person != nil && ev.Topic == n.topic
	linking := w != nil && ev.Topic == w.code.Topic() && w.code.Matches(key)
	var step string
	switch ev.Kind {
	case koloswarm.Connected:
		r := n.reachOf(k)
		r.found, r.first, r.last = true, time.Time{}, time.Time{}
	case koloswarm.Found:
		if ours {
			n.reachOf(k).found = true
		}
		if linking {
			w.found = true
		}
	case koloswarm.Unreachable:
		if ours {
			r := n.reachOf(k)
			r.found = true
			if r.first.IsZero() || now.Sub(r.last) > noPathFresh {
				r.first = now
			}
			r.last = now
		}
		if linking {
			w.found, step = true, "nopath"
		}
	case koloswarm.RelayChanged:
		st := RelayState{Key: k, Held: ev.Err == nil}
		if ev.Err != nil {
			st.Err = relayErr(ev.Err)
		}
		if n.relays[k] != st && ev.Err != nil {
			defer n.logf("relay %s: %v", k[:8], ev.Err)
		}
		n.relays[k] = st
	}
	n.mu.Unlock()
	if step != "" {
		n.emit(Event{Kind: EventLink, Step: step})
	}
	if ours || ev.Kind == koloswarm.RelayChanged {
		n.kick()
	}
}

func relayErr(err error) string {
	switch {
	case errors.Is(err, kolorelay.ErrNotAllowed):
		return RelayNotAllowed
	case errors.Is(err, kolosecure.ErrUnexpectedPeer):
		return RelayWrongKey
	case errors.Is(err, kolorelay.ErrLimit):
		return RelayBusy
	case errors.Is(err, koloswarm.ErrClosed):
		return RelayIdle
	case errors.Is(err, koloswarm.ErrInvalidConfig):
		return RelayUnusable
	}
	return RelayUnreachable
}

// Relays lists the reservations at Config.Relays the swarm reported, sorted by key.
func (n *Node) Relays() []RelayState {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]RelayState, 0, len(n.relays))
	for _, st := range n.relays {
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b RelayState) int { return cmp.Compare(a.Key, b.Key) })
	return out
}

// reachLocked is the way to the device with key k, or nil when nothing is known. Call with mu held.
func (n *Node) reachLocked(k string, now time.Time) *Reach {
	r := n.reach[k]
	if r != nil && !r.first.IsZero() && now.Sub(r.last) <= noPathFresh {
		return &Reach{Device: k, State: ReachNoPath, Since: r.first, Sure: r.last.Sub(r.first) >= recordLife}
	}
	if (r == nil || !r.found) && !n.topicSince.IsZero() && n.net == NetOnline && now.Sub(n.topicSince) >= n.unseenAfter() {
		return &Reach{Device: k, State: ReachUnseen, Since: n.topicSince}
	}
	return nil
}

func (n *Node) unseenAfter() time.Duration { return cmp.Or(n.cfg.tune.unseen, unseenAfter) }
