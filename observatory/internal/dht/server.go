package dht

import (
	"net/netip"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep42"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/routing"
)

const sampleInterval = 60 // seconds; our samples change quickly

func (n *Node) replyError(m *krpc.Msg, to netip.AddrPort, code int64, text string) {
	_ = n.send(&krpc.Msg{T: m.T, Y: "e", E: []any{code, text}, V: n.cfg.Version}, to)
}

func (n *Node) handleQuery(m *krpc.Msg, from netip.AddrPort) {
	id, ok := m.SenderID()
	if !ok {
		n.replyError(m, from, krpc.ErrProtocol, "invalid id")
		return
	}
	sender := krpc.NodeInfo{ID: id, Addr: from}
	now := time.Now()
	n.bus.Emit(events.Event{Kind: events.QueryReceived, At: now, Method: m.Q, NodeID: id, Addr: from, Client: m.V})
	if !m.RO && n.Allowed(from) {
		// A query proves nothing about the sender's address, so only
		// BEP 42 valid IDs enter the table, and never over a known address.
		if bep42.Valid(from.Addr(), id) {
			n.table.AddUnverified(sender, now)
		}
		if n.hooks.OnNode != nil {
			n.hooks.OnNode(sender)
		}
	}

	r := map[string]any{"id": n.cfg.ID.Raw()}
	switch m.Q {
	case "ping":
	case "find_node":
		target, ok := targetArg(m, "target")
		if !ok {
			n.replyError(m, from, krpc.ErrProtocol, "invalid target")
			return
		}
		r["nodes"] = krpc.EncodeNodes(n.closestExcept(target, from))
	case "get_peers":
		ih, ok := targetArg(m, "info_hash")
		if !ok {
			n.replyError(m, from, krpc.ErrProtocol, "invalid info_hash")
			return
		}
		if n.hooks.OnInfohash != nil {
			n.hooks.OnInfohash(ih, "get_peers", sender)
		}
		r["token"] = n.tokens.Make(from.Addr(), now)
		if n.hooks.PeersFor != nil {
			if peers := n.hooks.PeersFor(ih); len(peers) > 0 {
				vals := make([]any, 0, len(peers))
				for _, p := range peers {
					if s, ok := krpc.EncodePeer(p); ok {
						vals = append(vals, s)
					}
				}
				if len(vals) > 0 {
					r["values"] = vals
				}
			}
		}
		r["nodes"] = krpc.EncodeNodes(n.closestExcept(ih, from))
	case "announce_peer":
		ih, ok := targetArg(m, "info_hash")
		if !ok {
			n.replyError(m, from, krpc.ErrProtocol, "invalid info_hash")
			return
		}
		tok, _ := krpc.Str(m.A, "token")
		if !n.tokens.Valid(tok, from.Addr(), now) {
			n.replyError(m, from, krpc.ErrProtocol, "bad token")
			return
		}
		if n.hooks.OnInfohash != nil {
			n.hooks.OnInfohash(ih, "announce", sender)
		}
	case "sample_infohashes":
		target, ok := targetArg(m, "target")
		if !ok {
			n.replyError(m, from, krpc.ErrProtocol, "invalid target")
			return
		}
		var samples []krpc.ID
		total := 0
		if n.hooks.Samples != nil {
			samples, total = n.hooks.Samples(20)
		}
		buf := make([]byte, 0, 20*len(samples))
		for _, s := range samples {
			buf = append(buf, s[:]...)
		}
		r["samples"] = string(buf)
		r["num"] = int64(total)
		r["interval"] = int64(sampleInterval)
		r["nodes"] = krpc.EncodeNodes(n.closestExcept(target, from))
	default:
		n.replyError(m, from, krpc.ErrMethodUnknown, "method unknown")
		return
	}
	_ = n.send(&krpc.Msg{T: m.T, Y: "r", R: r, V: n.cfg.Version}, from)
}

func targetArg(m *krpc.Msg, key string) (krpc.ID, bool) {
	s, _ := krpc.Str(m.A, key)
	return krpc.IDFromString(s)
}

// closestExcept returns up to K nodes closest to target, leaving out the
// requester itself (it was just added to our table and knows where it is).
func (n *Node) closestExcept(target krpc.ID, from netip.AddrPort) []krpc.NodeInfo {
	nodes := n.table.Closest(target, routing.K+1)
	out := nodes[:0]
	for _, x := range nodes {
		if x.Addr != from {
			out = append(out, x)
		}
	}
	if len(out) > routing.K {
		out = out[:routing.K]
	}
	return out
}
