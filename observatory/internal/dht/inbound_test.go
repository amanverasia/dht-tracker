package dht_test

import (
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht/dhttest"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

// flood sends count get_peers queries from a fresh socket on ip to the node
// and returns how many replies came back.
func flood(t *testing.T, n *dht.Node, ip string, count int) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(ip)})
	dhttest.SkipIfUnbindable(t, netip.MustParseAddr(ip), err)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	to := net.UDPAddrFromAddrPort(n.LocalAddr())
	for i := 0; i < count; i++ {
		q := &krpc.Msg{T: string(rune('a' + i%26)), Y: "q", Q: "get_peers",
			A: map[string]any{"id": krpc.RandomID().Raw(), "info_hash": krpc.RandomID().Raw()}}
		b, _ := q.Encode()
		if _, err := c.WriteToUDP(b, to); err != nil {
			t.Fatal(err)
		}
	}
	replies := 0
	buf := make([]byte, 2048)
	for {
		c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, _, err := c.ReadFromUDP(buf); err != nil {
			return replies
		}
		replies++
	}
}

func TestInboundFloodFromOneIPIsCapped(t *testing.T) {
	var hashes atomic.Int32
	n := newNodeWith(t, nil, dht.Hooks{OnInfohash: func(krpc.ID, string, krpc.NodeInfo) { hashes.Add(1) }},
		func(c *dht.Config) { c.InboundPerIPPerSecond, c.InboundPerIPBurst = 1, 5 })
	got := flood(t, n, "127.0.0.1", 100)
	if got < 1 || got > 6 {
		t.Fatalf("%d replies to a 100-query flood, want the burst of 5 (+1 refill)", got)
	}
	if h := hashes.Load(); h != int32(got) {
		t.Fatalf("%d infohashes reached the pipeline hook, want %d (only answered queries)", h, got)
	}
	if l := n.InboundLimited(); l < 94 {
		t.Fatalf("InboundLimited = %d, want the dropped queries counted", l)
	}
	// Another source still gets answers.
	if other := flood(t, n, "127.0.0.2", 1); other != 1 {
		t.Fatalf("other IP got %d replies, want 1", other)
	}
}

func TestInboundGlobalCapAppliesAcrossSources(t *testing.T) {
	n := newNodeWith(t, nil, dht.Hooks{}, func(c *dht.Config) { c.InboundPerSecond = 1; c.InboundBurst = 10 })
	got := flood(t, n, "127.0.0.1", 30) + flood(t, n, "127.0.0.2", 30)
	if got < 10 || got > 12 {
		t.Fatalf("%d replies from two flooding sources, want about the global burst of 10", got)
	}
}

func TestInboundUnlimitedByDefault(t *testing.T) {
	n := newNode(t, nil, dht.Hooks{})
	if got := flood(t, n, "127.0.0.1", 50); got != 50 {
		t.Fatalf("%d replies, want 50 with no inbound limits configured", got)
	}
}
