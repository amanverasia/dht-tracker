package dht

import (
	"net/netip"
	"time"

	"github.com/hashicorp/golang-lru/v2/simplelru"
	"golang.org/x/time/rate"
)

// inboundIPs bounds how many source IPs the per-IP limiter tracks. A flood
// of spoofed random sources only evicts idle entries; the global cap is what
// holds it back.
const inboundIPs = 100_000

// inbound rate-limits incoming queries. It is used only from the UDP read
// loop, so it needs no locking.
type inbound struct {
	perIP  rate.Limit
	burst  int
	ips    *simplelru.LRU[netip.Addr, *rate.Limiter]
	global *rate.Limiter
}

func newInbound(cfg Config) *inbound {
	in := &inbound{}
	if cfg.InboundPerIPPerSecond > 0 {
		in.perIP = rate.Limit(cfg.InboundPerIPPerSecond)
		in.burst = burstFor(cfg.InboundPerIPBurst, cfg.InboundPerIPPerSecond)
		in.ips, _ = simplelru.NewLRU[netip.Addr, *rate.Limiter](inboundIPs, nil)
	}
	if cfg.InboundPerSecond > 0 {
		in.global = rate.NewLimiter(rate.Limit(cfg.InboundPerSecond), burstFor(cfg.InboundBurst, cfg.InboundPerSecond))
	}
	return in
}

func burstFor(burst int, perSecond float64) int {
	if burst > 0 {
		return burst
	}
	return max(1, int(perSecond))
}

// verdict is the outcome of the inbound limits for one query.
type verdict uint8

const (
	allowed       verdict = iota
	limitedPerIP          // dropped by the per-IP limit
	limitedGlobal         // dropped by the global limit
)

// allow decides whether a query from ip may be handled now. Unknown IPs check
// the global cap before entering the per-IP LRU so a flood of spoofed random
// addresses cannot evict tracked noisy sources.
func (in *inbound) allow(ip netip.Addr, now time.Time) verdict {
	if in.ips != nil {
		if l, ok := in.ips.Get(ip); ok {
			rsv := l.ReserveN(now, 1)
			if !rsv.OK() || rsv.DelayFrom(now) > 0 {
				rsv.CancelAt(now)
				return limitedPerIP
			}
			if in.global != nil && !in.global.AllowN(now, 1) {
				rsv.CancelAt(now)
				return limitedGlobal
			}
			return allowed
		}
	}
	if in.global != nil && !in.global.AllowN(now, 1) {
		return limitedGlobal
	}
	if in.ips != nil {
		l := rate.NewLimiter(in.perIP, in.burst)
		allow := l.AllowN(now, 1)
		in.ips.Add(ip, l)
		if !allow {
			return limitedPerIP
		}
	}
	return allowed
}

// InboundLimited counts inbound queries dropped by the inbound limits.
func (n *Node) InboundLimited() uint64 {
	return n.inboundLimitedIP.Load() + n.inboundLimitedGlobal.Load()
}

// InboundLimitedPerIP counts inbound queries dropped by the per-IP limit:
// one noisy source.
func (n *Node) InboundLimitedPerIP() uint64 { return n.inboundLimitedIP.Load() }

// InboundLimitedGlobal counts inbound queries dropped by the global limit:
// many sources together (or a spoofed flood).
func (n *Node) InboundLimitedGlobal() uint64 { return n.inboundLimitedGlobal.Load() }

// MalformedReplies counts replies to our queries that lacked a valid sender id.
func (n *Node) MalformedReplies() uint64 { return n.malformedReplies.Load() }
