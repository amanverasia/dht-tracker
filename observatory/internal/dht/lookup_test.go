package dht_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep33"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht/dhttest"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func TestLookupCollectsPeersAndScrape(t *testing.T) {
	ih := krpc.RandomID()
	peer := netip.MustParseAddrPort("10.1.2.3:51413")
	var seeds, leech bep33.Bloom
	for _, ip := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"} {
		seeds.Insert(netip.MustParseAddr(ip))
	}
	leech.Insert(netip.MustParseAddr("10.0.0.9"))
	scraped := make(chan bool, 4)

	// "far" points the lookup at "near", which has the peers.
	near := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		s, _ := krpc.Int(q.A, "scrape")
		scraped <- s == 1
		enc, _ := krpc.EncodePeer(peer)
		return map[string]any{"token": "tok", "values": []any{enc},
			"BFsd": string(seeds[:]), "BFpe": string(leech[:]), "nodes": ""}
	})
	nearID := krpc.RandomID()
	far := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		return map[string]any{"token": "tok", "nodes": krpc.EncodeNodes([]krpc.NodeInfo{{ID: nearID, Addr: near}})}
	})

	n := newNode(t, nil, dht.Hooks{})
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: far}, time.Now())

	res := dht.Lookup(context.Background(), n, ih, true)
	if res.Responders != 2 {
		t.Fatalf("responders = %d, want 2", res.Responders)
	}
	if len(res.Peers) != 1 || res.Peers[0] != peer {
		t.Fatalf("peers = %v", res.Peers)
	}
	if !<-scraped {
		t.Fatal("scrape=1 not sent")
	}
	if res.Seeders() != 3 || res.Leechers() != 1 {
		t.Fatalf("seeders=%d leechers=%d", res.Seeders(), res.Leechers())
	}
	if !res.Scraped {
		t.Fatal("Scraped = false although BEP 33 filters arrived")
	}
}

// A node that answers without BEP 33 filters must not count as a scrape:
// the empty filter union would otherwise estimate the swarm at zero (#9).
func TestLookupWithoutFiltersIsNotScraped(t *testing.T) {
	addr, _ := getPeersCounter(t)
	n := newNode(t, nil, dht.Hooks{})
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, time.Now())
	res := dht.Lookup(context.Background(), n, krpc.RandomID(), true)
	if res.Responders == 0 {
		t.Fatal("no responders")
	}
	if res.Scraped {
		t.Fatal("Scraped = true without any BFsd/BFpe")
	}
}

func TestLookupWithEmptyTable(t *testing.T) {
	n := newNode(t, nil, dht.Hooks{})
	res := dht.Lookup(context.Background(), n, krpc.RandomID(), true)
	if res.Responders != 0 || len(res.Peers) != 0 {
		t.Fatalf("res = %+v", res)
	}
}

// getPeersCounter is a responder that counts get_peers queries.
func getPeersCounter(t *testing.T) (netip.AddrPort, *atomic.Int32) {
	var hits atomic.Int32
	addr := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		hits.Add(1)
		return map[string]any{"token": "tok", "nodes": ""}
	})
	return addr, &hits
}

func TestLookupRefusesSecondConcurrentQueryToSameIP(t *testing.T) {
	addr, hits := getPeersCounter(t)
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) { c.PerIPPerMinute = 10 })
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, time.Now())

	// Another component (e.g. the crawler) holds the only outstanding slot.
	if !n.IPLimiter().TryAcquire(addr.Addr(), time.Now()) {
		t.Fatal("could not take the IP slot")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	res := dht.Lookup(ctx, n, krpc.RandomID(), false)
	cancel()
	if hits.Load() != 0 || res.Responders != 0 {
		t.Fatalf("query sent while IP busy: hits=%d responders=%d", hits.Load(), res.Responders)
	}

	n.IPLimiter().Release(addr.Addr())
	res = dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if hits.Load() != 1 || res.Responders != 1 {
		t.Fatalf("after release: hits=%d responders=%d", hits.Load(), res.Responders)
	}
	// The lookup released its slot, so the IP is free again.
	if !n.IPLimiter().TryAcquire(addr.Addr(), time.Now()) {
		t.Fatal("lookup leaked its IP slot")
	}
}

func TestLookupSkipsPrivateAddressesByDefault(t *testing.T) {
	addr, hits := getPeersCounter(t)
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) { c.AllowPrivate = false })
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, time.Now())
	res := dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if hits.Load() != 0 || res.Responders != 0 {
		t.Fatalf("loopback node queried: hits=%d", hits.Load())
	}
	if _, err := n.Query(context.Background(), addr, "ping", map[string]any{}, nil); !errors.Is(err, dht.ErrFiltered) {
		t.Fatalf("query to loopback: err=%v, want ErrFiltered", err)
	}
}

func TestLookupUsesSeedProvider(t *testing.T) {
	addr, hits := getPeersCounter(t)
	seed := krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) {
		c.Seeds = func(krpc.ID, int) []krpc.NodeInfo { return []krpc.NodeInfo{seed} }
	})
	res := dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if hits.Load() != 1 || res.Responders != 1 {
		t.Fatalf("seed not used: hits=%d", hits.Load())
	}
}

func TestSwarmCountsAreClamped(t *testing.T) {
	var r dht.LookupResult
	for i := range r.Seeds {
		r.Seeds[i] = 0xff
		r.Leech[i] = 0xff
	}
	if s, l := r.Seeders(), r.Leechers(); s < 0 || s > 10000 || l < 0 || l > 10000 {
		t.Fatalf("seeders=%d leechers=%d, want within [0, 10000]", s, l)
	}
}

// silentNode is a UDP socket on loopback that never answers: a dead node.
func silentNode(t *testing.T) netip.AddrPort {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ap := conn.LocalAddr().(*net.UDPAddr).AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

// peerHolder answers get_peers with one peer and no further nodes.
func peerHolder(t *testing.T, peer netip.AddrPort) netip.AddrPort {
	t.Helper()
	return dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		enc, _ := krpc.EncodePeer(peer)
		return map[string]any{"token": "tok", "values": []any{enc}, "nodes": ""}
	})
}

// near returns an ID that shares all but the last byte with target, so it is
// closer to target than any ID differing in an earlier byte.
func near(target krpc.ID, b byte) krpc.ID {
	id := target
	id[19] ^= b
	return id
}

func TestLookupSurvivesDeadClosestCandidates(t *testing.T) {
	ih := krpc.RandomID()
	peer := netip.MustParseAddrPort("10.1.2.3:51413")
	var dead []krpc.NodeInfo
	for i := 1; i <= 8; i++ {
		dead = append(dead, krpc.NodeInfo{ID: near(ih, byte(i)), Addr: silentNode(t)})
	}
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) {
		c.Seeds = func(krpc.ID, int) []krpc.NodeInfo { return dead }
	})
	far := ih
	far[0] ^= 0x80
	n.Table().Add(krpc.NodeInfo{ID: far, Addr: peerHolder(t, peer)}, time.Now())

	res := dht.Lookup(context.Background(), n, ih, false)
	if res.Responders != 1 || len(res.Peers) != 1 || res.Peers[0] != peer {
		t.Fatalf("responders=%d peers=%v, want the live node's peer", res.Responders, res.Peers)
	}
}

func TestLookupWaitsOutABusyStartingNode(t *testing.T) {
	peer := netip.MustParseAddrPort("10.1.2.3:51413")
	addr := peerHolder(t, peer)
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) { c.PerIPPerMinute = 10 })
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, time.Now())

	// Another lookup holds the only starting node's slot for a while: that
	// must not use up the lookup's budget.
	if !n.IPLimiter().TryAcquire(addr.Addr(), time.Now()) {
		t.Fatal("could not take the IP slot")
	}
	time.AfterFunc(1500*time.Millisecond, func() { n.IPLimiter().Release(addr.Addr()) })
	res := dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if res.Responders != 1 || len(res.Peers) != 1 {
		t.Fatalf("responders=%d peers=%v, want the busy node queried once free", res.Responders, res.Peers)
	}
}

func TestLookupQueriesFartherNodesWhileClosestAreLimited(t *testing.T) {
	ih := krpc.RandomID()
	peer := netip.MustParseAddrPort("10.1.2.3:51413")
	var busy []krpc.NodeInfo
	for i := 1; i <= 8; i++ {
		busy = append(busy, krpc.NodeInfo{ID: near(ih, byte(i)), Addr: silentNode(t)})
	}
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) {
		c.PerIPPerMinute = 10
		c.Seeds = func(krpc.ID, int) []krpc.NodeInfo { return busy }
	})
	// The 8 closest share one IP, which is busy for longer than the test runs.
	if !n.IPLimiter().TryAcquire(busy[0].Addr.Addr(), time.Now()) {
		t.Fatal("could not take the IP slot")
	}
	defer n.IPLimiter().Release(busy[0].Addr.Addr())
	far := ih
	far[0] ^= 0x80
	other := dhttest.ResponderAt(t, netip.MustParseAddr("127.0.0.2"), krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		enc, _ := krpc.EncodePeer(peer)
		return map[string]any{"token": "tok", "values": []any{enc}, "nodes": ""}
	})
	n.Table().Add(krpc.NodeInfo{ID: far, Addr: other}, time.Now())

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res := dht.Lookup(ctx, n, ih, false)
	if res.Responders != 1 || len(res.Peers) != 1 {
		t.Fatalf("responders=%d peers=%v, want the free farther node queried", res.Responders, res.Peers)
	}
}

func TestLookupCountsZeroResponderLookups(t *testing.T) {
	n := newNode(t, nil, dht.Hooks{})
	dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if got := n.LookupsEmpty(); got != 1 {
		t.Fatalf("LookupsEmpty = %d after an empty lookup, want 1", got)
	}
	addr, _ := getPeersCounter(t)
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, time.Now())
	dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if got := n.LookupsEmpty(); got != 1 {
		t.Fatalf("LookupsEmpty = %d after a lookup with a responder, want 1", got)
	}
}

func TestLookupCapsCollectedPeers(t *testing.T) {
	var vals []any
	for i := 0; i < 1000; i++ {
		enc, _ := krpc.EncodePeer(netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}), 6881))
		vals = append(vals, enc)
	}
	flood := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		return map[string]any{"token": "tok", "values": vals, "nodes": ""}
	})
	n := newNode(t, nil, dht.Hooks{})
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: flood}, time.Now())
	res := dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	if res.Responders != 1 || len(res.Peers) != 200 {
		t.Fatalf("responders=%d peers=%d, want 200 (capped)", res.Responders, len(res.Peers))
	}
}

// A finished lookup is remembered as ring slices only, so the site can replay
// it without any ID or address.
func TestLookupRecordsAnonymisedTrace(t *testing.T) {
	ih := krpc.RandomID()
	nearID := krpc.RandomID()
	near := dhttest.Responder(t, nearID, func(q *krpc.Msg) map[string]any {
		return map[string]any{"token": "tok", "nodes": ""}
	})
	farID := krpc.RandomID()
	far := dhttest.Responder(t, farID, func(q *krpc.Msg) map[string]any {
		return map[string]any{"token": "tok", "nodes": krpc.EncodeNodes([]krpc.NodeInfo{{ID: nearID, Addr: near}})}
	})
	n := newNode(t, nil, dht.Hooks{})
	if got := n.RecentLookups(5); len(got) != 0 {
		t.Fatalf("a fresh node has %d traces", len(got))
	}
	n.Table().Add(krpc.NodeInfo{ID: farID, Addr: far}, time.Now())
	dht.Lookup(context.Background(), n, ih, false)
	got := n.RecentLookups(5)
	if len(got) != 1 {
		t.Fatalf("traces = %d, want 1", len(got))
	}
	tr := got[0]
	if tr.Target != krpc.RingSlice(ih) {
		t.Fatalf("target slice %d, want %d", tr.Target, krpc.RingSlice(ih))
	}
	if len(tr.Hops) != 2 || tr.Hops[0].Slice != krpc.RingSlice(farID) || tr.Hops[1].Slice != krpc.RingSlice(nearID) || !tr.Hops[0].OK || !tr.Hops[1].OK {
		t.Fatalf("hops = %+v", tr.Hops)
	}
	// A lookup nobody answers leaves no trace.
	empty := newNode(t, nil, dht.Hooks{})
	dht.Lookup(context.Background(), empty, ih, false)
	if len(empty.RecentLookups(5)) != 0 {
		t.Fatal("an unanswered lookup was recorded")
	}
	// Only the newest traceKeep are kept, newest first.
	for i := 0; i < 20; i++ {
		dht.Lookup(context.Background(), n, krpc.RandomID(), false)
	}
	if got := n.RecentLookups(100); len(got) != 16 || got[0].At.Before(got[len(got)-1].At) {
		t.Fatalf("kept %d traces", len(got))
	}
}
