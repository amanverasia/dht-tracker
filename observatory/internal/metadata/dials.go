package metadata

import (
	"net/netip"
	"sync"
	"time"
)

const (
	// Peer addresses come from the DHT, so anyone can announce a victim's
	// address as a peer for hashes of their choosing. These limits keep the
	// TCP connections we open on third parties' behalf small.
	defaultDialsPerIP  = 10  // per minute
	defaultDialsPerNet = 100 // per minute, per /24 (IPv4) or /48 (IPv6)

	dialWindow  = time.Minute
	maxDialKeys = 200_000 // bounds each map; at the cap, new addresses are refused
)

// DialLimiter bounds how often peers are dialled: at most perIP dials per
// minute to one address and perNet per minute to one /24 (IPv4) or /48 (IPv6).
// It is safe for concurrent use. A nil DialLimiter allows everything.
type DialLimiter struct {
	perIP, perNet int

	mu   sync.Mutex
	ips  map[netip.Addr]*dialWin
	nets map[netip.Prefix]*dialWin
}

type dialWin struct {
	start time.Time
	n     int
}

func NewDialLimiter(perIP, perNet int) *DialLimiter {
	return &DialLimiter{perIP: perIP, perNet: perNet, ips: map[netip.Addr]*dialWin{}, nets: map[netip.Prefix]*dialWin{}}
}

func netOf(ip netip.Addr) netip.Prefix {
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	p, _ := ip.Prefix(bits)
	return p
}

// take counts one dial in w's window and reports whether it is within max.
func (w *dialWin) take(now time.Time, max int) bool {
	if now.Sub(w.start) >= dialWindow {
		w.start, w.n = now, 0
	}
	if w.n >= max {
		return false
	}
	w.n++
	return true
}

func sweepWins[K comparable](m map[K]*dialWin, now time.Time) {
	for k, w := range m {
		if now.Sub(w.start) >= dialWindow {
			delete(m, k)
		}
	}
}

// Allow reports whether ip may be dialled now, and counts the dial if so.
func (l *DialLimiter) Allow(ip netip.Addr, now time.Time) bool {
	if l == nil {
		return true
	}
	ip = ip.Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.ips) >= maxDialKeys {
		sweepWins(l.ips, now)
		sweepWins(l.nets, now)
	}
	if len(l.ips) >= maxDialKeys {
		return false
	}
	pw, nw := l.ips[ip], l.nets[netOf(ip)]
	if pw == nil {
		pw = &dialWin{start: now}
	}
	if nw == nil {
		nw = &dialWin{start: now}
	}
	// Check both before counting either, so a refusal costs nothing.
	if (now.Sub(pw.start) < dialWindow && pw.n >= l.perIP) || (now.Sub(nw.start) < dialWindow && nw.n >= l.perNet) {
		return false
	}
	pw.take(now, l.perIP)
	nw.take(now, l.perNet)
	l.ips[ip], l.nets[netOf(ip)] = pw, nw
	return true
}
