package dht

import (
	"encoding/binary"
	"net/netip"
	"testing"
	"time"
)

func TestInboundSpoofedFloodDoesNotEvictTrackedPerIPLimiter(t *testing.T) {
	in := newInbound(Config{
		InboundPerIPPerSecond: 1,
		InboundPerIPBurst:     2,
		InboundPerSecond:      1,
		InboundBurst:          2,
	})
	now := time.Unix(1_800_000_000, 0)
	victim := netip.MustParseAddr("198.51.100.1")

	// Consume both the global burst and victim's per-IP burst.
	for i := 0; i < 2; i++ {
		if v := in.allow(victim, now); v != allowed {
			t.Fatalf("victim warm %d = %v, want allowed", i, v)
		}
	}
	if v := in.allow(victim, now); v != limitedPerIP {
		t.Fatalf("victim over burst = %v, want limitedPerIP", v)
	}

	// Global budget is now exhausted; flood more random IPs than inboundIPs.
	var b [4]byte
	for i := 0; i < inboundIPs+100; i++ {
		binary.BigEndian.PutUint32(b[:], 0xcb007100+uint32(i))
		ip := netip.AddrFrom4(b)
		if v := in.allow(ip, now); v != limitedGlobal {
			t.Fatalf("spoofed flood %d = %v, want limitedGlobal", i, v)
		}
	}

	// Victim must still be in the LRU and stay blocked by per-IP limit.
	if v := in.allow(victim, now); v != limitedPerIP {
		t.Fatalf("victim after spoofed flood = %v, want limitedPerIP", v)
	}
}
