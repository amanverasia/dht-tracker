package routing

import (
	"net/netip"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func node(first byte, port uint16) krpc.NodeInfo {
	id := krpc.RandomID()
	id[0] = first
	return krpc.NodeInfo{ID: id, Addr: netip.AddrPortFrom(netip.MustParseAddr("1.2.3.4"), port)}
}

func TestAddIgnoresSelfAndRefreshes(t *testing.T) {
	self := krpc.RandomID()
	tb := New(self)
	now := time.Now()
	tb.Add(krpc.NodeInfo{ID: self, Addr: netip.MustParseAddrPort("1.1.1.1:1")}, now)
	if tb.Len() != 0 {
		t.Fatal("self added")
	}
	n := node(0x80, 1)
	tb.Add(n, now)
	n.Addr = netip.MustParseAddrPort("2.2.2.2:2")
	tb.Add(n, now)
	if tb.Len() != 1 || tb.Closest(n.ID, 1)[0].Addr != n.Addr {
		t.Fatal("refresh did not update address")
	}
}

func TestFullBucketKeepsFreshNodesAndReplacesStale(t *testing.T) {
	var self krpc.ID // all-zero, so IDs with a top bit set share bucket 0
	tb := New(self)
	t0 := time.Now()
	var first krpc.NodeInfo
	for i := 0; i < K; i++ {
		n := node(0x80, uint16(i+1))
		if i == 0 {
			first = n
		}
		tb.Add(n, t0)
	}
	extra := node(0x81, 99)
	tb.Add(extra, t0.Add(time.Minute))
	if tb.Len() != K {
		t.Fatalf("len = %d", tb.Len())
	}
	for _, n := range tb.Closest(extra.ID, K) {
		if n.ID == extra.ID {
			t.Fatal("fresh full bucket accepted a new node")
		}
	}
	// Refresh all but the first, then let the first go stale.
	for _, n := range tb.Closest(first.ID, K) {
		if n.ID != first.ID {
			tb.Add(n, t0.Add(20*time.Minute))
		}
	}
	tb.Add(extra, t0.Add(20*time.Minute))
	found := false
	for _, n := range tb.Closest(extra.ID, K) {
		if n.ID == extra.ID {
			found = true
		}
		if n.ID == first.ID {
			t.Fatal("stale node not replaced")
		}
	}
	if !found {
		t.Fatal("new node missing after stale replacement")
	}
}

func TestClosestOrdering(t *testing.T) {
	tb := New(krpc.RandomID())
	now := time.Now()
	for i := 0; i < 200; i++ {
		tb.Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:1")}, now)
	}
	target := krpc.RandomID()
	got := tb.Closest(target, 8)
	if len(got) != 8 {
		t.Fatalf("len = %d", len(got))
	}
	for i := 1; i < len(got); i++ {
		if krpc.Closer(target, got[i].ID, got[i-1].ID) {
			t.Fatal("not sorted by distance")
		}
	}
}

func TestRemove(t *testing.T) {
	tb := New(krpc.RandomID())
	n := node(0x10, 1)
	tb.Add(n, time.Now())
	tb.Remove(n.ID)
	if tb.Len() != 0 {
		t.Fatal("not removed")
	}
}

func TestTokens(t *testing.T) {
	t0 := time.Now()
	tk := NewTokens(t0)
	a := netip.MustParseAddr("1.2.3.4")
	b := netip.MustParseAddr("5.6.7.8")
	tok := tk.Make(a, t0)
	if !tk.Valid(tok, a, t0) {
		t.Fatal("fresh token invalid")
	}
	if tk.Valid(tok, b, t0) {
		t.Fatal("token valid for another IP")
	}
	if !tk.Valid(tok, a, t0.Add(6*time.Minute)) {
		t.Fatal("token invalid after one rotation")
	}
	if tk.Valid(tok, a, t0.Add(12*time.Minute)) {
		t.Fatal("token valid after two rotations")
	}
}

func TestClosestNonPositiveN(t *testing.T) {
	tb := New(krpc.RandomID())
	tb.Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:1")}, time.Now())
	for _, n := range []int{0, -1, -100} {
		if got := tb.Closest(krpc.RandomID(), n); len(got) != 0 {
			t.Fatalf("Closest(%d) = %v", n, got)
		}
	}
}

func TestAddUnverifiedNeverOverwritesAddress(t *testing.T) {
	tb := New(krpc.RandomID())
	now := time.Now()
	n := node(0x80, 1)
	tb.AddUnverified(n, now)
	if tb.Len() != 1 {
		t.Fatal("unverified node not inserted")
	}
	spoof := n
	spoof.Addr = netip.MustParseAddrPort("6.6.6.6:6")
	tb.AddUnverified(spoof, now)
	if got := tb.Closest(n.ID, 1)[0].Addr; got != n.Addr {
		t.Fatalf("unverified query moved entry to %v", got)
	}
	tb.Add(spoof, now) // a verified response may move it
	if got := tb.Closest(n.ID, 1)[0].Addr; got != spoof.Addr {
		t.Fatalf("verified add did not update address: %v", got)
	}
}

func TestTimeoutRemovesAfterRepeatedFailures(t *testing.T) {
	tb := New(krpc.RandomID())
	now := time.Now()
	n := node(0x80, 1)
	tb.Add(n, now)
	for i := 0; i < 2; i++ {
		if tb.Timeout(n.Addr, 3) {
			t.Fatal("removed too early")
		}
	}
	tb.Add(n, now) // a response resets the count
	for i := 0; i < 2; i++ {
		if tb.Timeout(n.Addr, 3) {
			t.Fatal("failure count was not reset by a response")
		}
	}
	if tb.Len() != 1 {
		t.Fatal("node dropped early")
	}
	if !tb.Timeout(n.Addr, 3) || tb.Len() != 0 {
		t.Fatal("node not removed after 3 consecutive timeouts")
	}
	if tb.Timeout(n.Addr, 3) {
		t.Fatal("unknown address reported removed")
	}
}
