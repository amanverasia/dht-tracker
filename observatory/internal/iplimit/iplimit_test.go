package iplimit

import (
	"net/netip"
	"testing"
	"time"
)

func TestOneOutstandingAndPerMinute(t *testing.T) {
	l := New(2)
	ip := netip.MustParseAddr("1.2.3.4")
	t0 := time.Unix(1_800_000_000, 0)
	if !l.TryAcquire(ip, t0) {
		t.Fatal("first acquire refused")
	}
	if l.TryAcquire(ip, t0) {
		t.Fatal("second concurrent acquire allowed")
	}
	if !l.TryAcquire(netip.MustParseAddr("5.6.7.8"), t0) {
		t.Fatal("other ip refused")
	}
	l.Release(ip)
	if !l.TryAcquire(ip, t0.Add(time.Second)) {
		t.Fatal("acquire after release refused")
	}
	l.Release(ip)
	if l.TryAcquire(ip, t0.Add(2*time.Second)) {
		t.Fatal("third query in one minute allowed")
	}
	if !l.TryAcquire(ip, t0.Add(time.Minute)) {
		t.Fatal("new window refused")
	}
}

func TestMappedAddrSharesBudget(t *testing.T) {
	l := New(10)
	now := time.Now()
	if !l.TryAcquire(netip.MustParseAddr("1.2.3.4"), now) || l.TryAcquire(netip.MustParseAddr("::ffff:1.2.3.4"), now) {
		t.Fatal("mapped address escaped the limit")
	}
}

func TestDisabledAndSweep(t *testing.T) {
	var nl *Limiter
	ip := netip.MustParseAddr("1.2.3.4")
	if !nl.TryAcquire(ip, time.Now()) || !New(0).TryAcquire(ip, time.Now()) || !New(0).TryAcquire(ip, time.Now()) {
		t.Fatal("disabled limiter refused")
	}
	l := New(5)
	t0 := time.Unix(1_800_000_000, 0)
	l.TryAcquire(ip, t0)
	l.Sweep(t0.Add(time.Hour))
	if l.Len() != 1 {
		t.Fatal("swept an in-flight ip")
	}
	l.Release(ip)
	l.Sweep(t0.Add(time.Hour))
	if l.Len() != 0 {
		t.Fatal("idle ip kept")
	}
}
