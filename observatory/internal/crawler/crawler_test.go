package crawler_test

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/crawler"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht/dhttest"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func newNode(t *testing.T) *dht.Node {
	t.Helper()
	return newNodeWith(t, func(*dht.Config) {})
}

func newNodeWith(t *testing.T, tweak func(*dht.Config)) *dht.Node {
	t.Helper()
	cfg := dht.Config{Addr: "127.0.0.1:0", ID: krpc.RandomID(), Timeout: 200 * time.Millisecond, AllowPrivate: true}
	tweak(&cfg)
	n, err := dht.Listen(cfg, events.NewBus(4096), dht.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go n.Run(ctx)
	t.Cleanup(cancel)
	return n
}

func testConfig() crawler.Config {
	cfg := crawler.DefaultConfig()
	cfg.Bootstrap = nil
	cfg.Workers = 4
	return cfg
}

func run(t *testing.T, c *crawler.Crawler) {
	ctx, cancel := context.WithCancel(context.Background())
	go c.Run(ctx)
	t.Cleanup(cancel)
}

func TestHarvestsSamplesAndFollowsNodes(t *testing.T) {
	ihRoot, ihLeaf := krpc.RandomID(), krpc.RandomID()
	leafID := krpc.RandomID()
	leaf := dhttest.Responder(t, leafID, func(q *krpc.Msg) map[string]any {
		if q.Q != "sample_infohashes" {
			return nil
		}
		return map[string]any{"samples": ihLeaf.Raw(), "num": int64(1), "interval": int64(0), "nodes": ""}
	})
	leafNodes := krpc.EncodeNodes([]krpc.NodeInfo{{ID: leafID, Addr: leaf}})
	root := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		switch q.Q {
		case "find_node":
			return map[string]any{"nodes": leafNodes}
		case "sample_infohashes":
			return map[string]any{"samples": ihRoot.Raw(), "num": int64(1), "interval": int64(0), "nodes": leafNodes}
		}
		return nil
	})

	got := make(chan krpc.ID, 16)
	cfg := testConfig()
	cfg.Bootstrap = []string{root.String()}
	c := crawler.New(cfg, newNode(t), func(ih krpc.ID, src string, _ krpc.ID) {
		if src == "sample" {
			got <- ih
		}
	})
	run(t, c)

	want := map[krpc.ID]bool{ihRoot: false, ihLeaf: false}
	deadline := time.After(5 * time.Second)
	for !want[ihRoot] || !want[ihLeaf] {
		select {
		case ih := <-got:
			want[ih] = true
		case <-deadline:
			t.Fatalf("harvested %v", want)
		}
	}
	if c.FrontierLen() < 2 {
		t.Fatalf("frontier = %d, want >= 2", c.FrontierLen())
	}
}

func TestFallsBackToFindNode(t *testing.T) {
	var findNodes atomic.Int32
	id := krpc.RandomID()
	addr := dhttest.Responder(t, id, func(q *krpc.Msg) map[string]any {
		if q.Q == "find_node" {
			findNodes.Add(1)
			return map[string]any{"nodes": ""}
		}
		return nil // error 204 for sample_infohashes
	})
	c := crawler.New(testConfig(), newNode(t), func(krpc.ID, string, krpc.ID) {})
	c.Learn(krpc.NodeInfo{ID: id, Addr: addr}, nil)
	run(t, c)
	deadline := time.Now().Add(3 * time.Second)
	for findNodes.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("never fell back to find_node")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDropsNodesAfterTwoTimeouts(t *testing.T) {
	dead, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer dead.Close()
	ap := dead.LocalAddr().(*net.UDPAddr).AddrPort()
	cfg := testConfig()
	cfg.Cooldown = 10 * time.Millisecond
	node := newNodeWith(t, func(c *dht.Config) { c.Timeout = 50 * time.Millisecond })
	c := crawler.New(cfg, node, func(krpc.ID, string, krpc.ID) {})
	c.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())}, nil)
	run(t, c)
	deadline := time.Now().Add(3 * time.Second)
	for c.FrontierLen() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("frontier = %d, want 0", c.FrontierLen())
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPerIPLimit(t *testing.T) {
	var queries atomic.Int32
	handler := func(q *krpc.Msg) map[string]any {
		queries.Add(1)
		return map[string]any{"samples": "", "num": int64(0), "interval": int64(0), "nodes": ""}
	}
	a := dhttest.Responder(t, krpc.RandomID(), handler)
	b := dhttest.Responder(t, krpc.RandomID(), handler) // same IP, different port
	node := newNodeWith(t, func(c *dht.Config) { c.PerIPPerMinute = 1 })
	c := crawler.New(testConfig(), node, func(krpc.ID, string, krpc.ID) {})
	c.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: a}, nil)
	c.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: b}, nil)
	run(t, c)
	// Wait for the event under test: the crawler asking the limiter for the
	// second port and being refused. With PerIPPerMinute = 1 the refused node
	// cannot be queried again inside this test, so no sleep is needed.
	deadline := time.Now().Add(3 * time.Second)
	for queries.Load() == 0 || c.IPDeferred() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("queries = %d, deferrals = %d; want 1 query and a deferral", queries.Load(), c.IPDeferred())
		}
		time.Sleep(time.Millisecond)
	}
	if q := queries.Load(); q != 1 {
		t.Fatalf("queries to one IP = %d, want 1", q)
	}
}

func TestLearnIgnoresDuplicatesAndPortZero(t *testing.T) {
	c := crawler.New(testConfig(), newNode(t), func(krpc.ID, string, krpc.ID) {})
	n := krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:6881")}
	c.Learn(n, nil)
	c.Learn(n, nil)
	c.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:0")}, nil)
	if c.FrontierLen() != 1 {
		t.Fatalf("frontier = %d, want 1", c.FrontierLen())
	}
}

func TestOnlyMethodUnknownDisablesBEP51(t *testing.T) {
	var samples, findNodes atomic.Int32
	id := krpc.RandomID()
	addr := dhttest.ResponderCode(t, id, func(q *krpc.Msg) (map[string]any, int64) {
		switch q.Q {
		case "find_node":
			findNodes.Add(1)
			return map[string]any{"nodes": ""}, 0
		case "sample_infohashes":
			samples.Add(1)
		}
		return nil, krpc.ErrServer // 202: a transient failure, not "no BEP 51"
	})
	cfg := testConfig()
	cfg.Cooldown = 10 * time.Millisecond
	c := crawler.New(cfg, newNode(t), func(krpc.ID, string, krpc.ID) {})
	c.Learn(krpc.NodeInfo{ID: id, Addr: addr}, nil)
	run(t, c)
	// Two failed sample_infohashes drop the node, after which nothing more
	// can be sent to it: waiting for the empty frontier replaces a sleep.
	deadline := time.Now().Add(3 * time.Second)
	for samples.Load() < 2 || c.FrontierLen() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("sample_infohashes retries = %d, frontier = %d; want 2 and 0", samples.Load(), c.FrontierLen())
		}
		time.Sleep(time.Millisecond)
	}
	if findNodes.Load() != 0 {
		t.Fatal("error 202 was treated as missing BEP 51")
	}
}

func TestLearnRejectsPrivateUnlessAllowed(t *testing.T) {
	strict := crawler.New(testConfig(), newNodeWith(t, func(c *dht.Config) { c.AllowPrivate = false }), func(krpc.ID, string, krpc.ID) {})
	for _, a := range []string{"10.0.0.1:6881", "127.0.0.1:6881", "192.168.1.5:6881", "100.64.1.1:6881", "224.0.0.1:6881"} {
		strict.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort(a)}, nil)
	}
	strict.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:6881")}, nil)
	if strict.FrontierLen() != 1 {
		t.Fatalf("frontier = %d, want only the public node", strict.FrontierLen())
	}
	lax := crawler.New(testConfig(), newNode(t), func(krpc.ID, string, krpc.ID) {})
	lax.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("10.0.0.1:6881")}, nil)
	if lax.FrontierLen() != 1 {
		t.Fatal("AllowPrivate node rejected a private address")
	}
}

func TestSeedsReturnsClosestResponsiveNodes(t *testing.T) {
	ids := []krpc.ID{krpc.RandomID(), krpc.RandomID(), krpc.RandomID()}
	c := crawler.New(testConfig(), newNode(t), func(krpc.ID, string, krpc.ID) {})
	for _, id := range ids {
		addr := dhttest.Responder(t, id, func(q *krpc.Msg) map[string]any {
			return map[string]any{"samples": "", "num": int64(0), "interval": int64(0), "nodes": ""}
		})
		c.Learn(krpc.NodeInfo{ID: id, Addr: addr}, nil)
	}
	if len(c.Seeds(ids[0], 8)) != 0 {
		t.Fatal("seeds before any response")
	}
	run(t, c)
	deadline := time.Now().Add(3 * time.Second)
	for len(c.Seeds(ids[0], 8)) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("seeds = %d, want 3", len(c.Seeds(ids[0], 8)))
		}
		time.Sleep(time.Millisecond)
	}
	got := c.Seeds(ids[0], 2)
	if len(got) != 2 || got[0].ID != ids[0] {
		t.Fatalf("seeds not ordered by distance: %v", got)
	}
	if c.Seeds(ids[0], 0) != nil || c.Seeds(ids[0], -1) != nil {
		t.Fatal("non-positive n returned seeds")
	}
}

// LastQuery feeds /healthz: it must advance while the crawler is working.
func TestLastQueryAdvances(t *testing.T) {
	root := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		return map[string]any{"nodes": ""}
	})
	c := crawler.New(testConfig(), newNode(t), func(krpc.ID, string, krpc.ID) {})
	if !c.LastQuery().IsZero() {
		t.Fatal("LastQuery set before any query")
	}
	c.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: root}, nil)
	run(t, c)
	deadline := time.Now().Add(5 * time.Second)
	for c.LastQuery().IsZero() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if c.LastQuery().IsZero() {
		t.Fatal("LastQuery never advanced")
	}
}

func TestSamplesCappedAndReportedByAddress(t *testing.T) {
	var samples []byte
	for i := 0; i < 400; i++ {
		ih := krpc.RandomID()
		samples = append(samples, ih[:]...)
	}
	root := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		switch q.Q {
		case "find_node":
			return map[string]any{"nodes": ""}
		case "sample_infohashes":
			return map[string]any{"samples": string(samples), "num": int64(400), "interval": int64(3600), "nodes": ""}
		}
		return nil
	})
	var n atomic.Int32
	froms := make(chan krpc.ID, 1024)
	cfg := testConfig()
	cfg.Bootstrap = []string{root.String()}
	run(t, crawler.New(cfg, newNode(t), func(_ krpc.ID, src string, from krpc.ID) {
		if src == "sample" {
			n.Add(1)
			froms <- from
		}
	}))
	deadline := time.Now().Add(5 * time.Second)
	for n.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if got := n.Load(); got != 100 {
		t.Fatalf("%d samples accepted from one reply, want 100", got)
	}
	if want := crawler.ReporterKey(root); <-froms != want {
		t.Fatal("sample reported under a key other than the answering address")
	}
}

func TestReporterKeyGroupsNeighbourhoods(t *testing.T) {
	k := func(s string) krpc.ID { return crawler.ReporterKey(netip.AddrPortFrom(netip.MustParseAddr(s), 6881)) }
	if k("127.0.0.1") == crawler.ReporterKey(netip.MustParseAddrPort("127.0.0.1:6882")) {
		t.Fatal("non-public addresses must be keyed by port too")
	}
	if k("1.2.3.4") != k("1.2.3.200") || k("1.2.3.4") != k("::ffff:1.2.3.9") {
		t.Fatal("same /24 must share a key")
	}
	if k("1.2.3.4") == k("1.2.4.4") {
		t.Fatal("different /24s must differ")
	}
	if k("2a00:1450:1:2::1") != k("2a00:1450:1:2:ffff::9") || k("2a00:1450:1:2::1") == k("2a00:1450:1:3::1") {
		t.Fatal("v6 keys must group by /64")
	}
}
