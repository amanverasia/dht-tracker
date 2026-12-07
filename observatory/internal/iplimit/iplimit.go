// Package iplimit enforces the per-IP query budget shared by every component
// that sends queries: at most one outstanding query per IP and at most N
// queries per IP per minute.
package iplimit

import (
	"net/netip"
	"sync"
	"time"
)

type state struct {
	windowStart time.Time
	count       int
	inflight    bool
}

// Limiter is safe for concurrent use. A nil Limiter, or one built with
// perMinute <= 0, allows everything.
type Limiter struct {
	perMinute int
	mu        sync.Mutex
	ips       map[netip.Addr]*state
}

func New(perMinute int) *Limiter {
	return &Limiter{perMinute: perMinute, ips: map[netip.Addr]*state{}}
}

func (l *Limiter) disabled() bool { return l == nil || l.perMinute <= 0 }

// TryAcquire reserves one query to ip. It returns false when ip already has a
// query outstanding or has used its budget for the current minute. Every
// successful TryAcquire must be paired with a Release.
func (l *Limiter) TryAcquire(ip netip.Addr, now time.Time) bool {
	if l.disabled() {
		return true
	}
	ip = ip.Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.ips[ip]
	if s == nil {
		s = &state{windowStart: now}
		l.ips[ip] = s
	}
	if now.Sub(s.windowStart) >= time.Minute {
		s.windowStart, s.count = now, 0
	}
	if s.inflight || s.count >= l.perMinute {
		return false
	}
	s.inflight = true
	s.count++
	return true
}

// Release ends the outstanding query to ip.
func (l *Limiter) Release(ip netip.Addr) {
	if l.disabled() {
		return
	}
	l.mu.Lock()
	if s := l.ips[ip.Unmap()]; s != nil {
		s.inflight = false
	}
	l.mu.Unlock()
}

// Sweep forgets idle IPs whose window ended long ago, bounding memory.
func (l *Limiter) Sweep(now time.Time) {
	if l.disabled() {
		return
	}
	l.mu.Lock()
	for ip, s := range l.ips {
		if !s.inflight && now.Sub(s.windowStart) > 2*time.Minute {
			delete(l.ips, ip)
		}
	}
	l.mu.Unlock()
}

// Len is the number of IPs being tracked.
func (l *Limiter) Len() int {
	if l.disabled() {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.ips)
}
