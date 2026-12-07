package dht_test

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func newNode(t *testing.T, bus *events.Bus, hooks dht.Hooks) *dht.Node {
	t.Helper()
	return newNodeWith(t, bus, hooks, nil)
}

// newNodeWith builds a loopback node; tweak may adjust the config.
func newNodeWith(t *testing.T, bus *events.Bus, hooks dht.Hooks, tweak func(*dht.Config)) *dht.Node {
	t.Helper()
	if bus == nil {
		bus = events.NewBus(1024)
	}
	cfg := dht.Config{Addr: "127.0.0.1:0", ID: krpc.RandomID(), Version: "DV\x00\x01", Timeout: 300 * time.Millisecond, AllowPrivate: true}
	if tweak != nil {
		tweak(&cfg)
	}
	n, err := dht.Listen(cfg, bus, hooks)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go n.Run(ctx)
	t.Cleanup(cancel)
	return n
}

func TestPingRoundTripAndEvents(t *testing.T) {
	bus := events.NewBus(64)
	a := newNode(t, bus, dht.Hooks{})
	var seen atomic.Int32
	b := newNode(t, nil, dht.Hooks{OnNode: func(krpc.NodeInfo) { seen.Add(1) }})
	resp, err := a.Query(context.Background(), b.LocalAddr(), "ping", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.From.ID != b.ID() {
		t.Fatal("wrong responder id")
	}
	if a.Table().Len() != 1 || b.Table().Len() != 1 || seen.Load() != 1 {
		t.Fatalf("tables a=%d b=%d onNode=%d", a.Table().Len(), b.Table().Len(), seen.Load())
	}
	kinds := map[events.Kind]int{}
	for len(bus.C()) > 0 {
		kinds[(<-bus.C()).Kind]++
	}
	if kinds[events.QuerySent] != 1 || kinds[events.ResponseReceived] != 1 {
		t.Fatalf("events = %v", kinds)
	}
}

func TestFindNode(t *testing.T) {
	a := newNode(t, nil, dht.Hooks{})
	b := newNode(t, nil, dht.Hooks{})
	known := krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:6881")}
	b.Table().Add(known, time.Now())
	resp, err := a.Query(context.Background(), b.LocalAddr(), "find_node", map[string]any{"target": known.ID.Raw()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := krpc.Str(resp.R, "nodes")
	nodes, err := krpc.DecodeNodes(s)
	if err != nil || len(nodes) != 1 || nodes[0] != known {
		t.Fatalf("nodes = %v err = %v", nodes, err)
	}
}

func TestGetPeersAnnounceAndTokens(t *testing.T) {
	type hit struct {
		ih  krpc.ID
		src string
	}
	hits := make(chan hit, 4)
	peer := netip.MustParseAddrPort("9.9.9.9:1000")
	b := newNode(t, nil, dht.Hooks{
		OnInfohash: func(ih krpc.ID, src string, _ krpc.NodeInfo) { hits <- hit{ih, src} },
		PeersFor:   func(krpc.ID) []netip.AddrPort { return []netip.AddrPort{peer} },
	})
	a := newNode(t, nil, dht.Hooks{})
	ih := krpc.RandomID()
	ctx := context.Background()
	resp, err := a.Query(ctx, b.LocalAddr(), "get_peers", map[string]any{"info_hash": ih.Raw()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tok, ok := krpc.Str(resp.R, "token")
	if !ok || tok == "" {
		t.Fatal("no token")
	}
	vals, _ := krpc.List(resp.R, "values")
	if got := krpc.DecodePeers(vals); len(got) != 1 || got[0] != peer {
		t.Fatalf("values = %v", got)
	}
	if h := <-hits; h.ih != ih || h.src != "get_peers" {
		t.Fatalf("hit = %+v", h)
	}
	if _, err := a.Query(ctx, b.LocalAddr(), "announce_peer", map[string]any{"info_hash": ih.Raw(), "port": int64(1), "token": tok}, nil); err != nil {
		t.Fatal(err)
	}
	if h := <-hits; h.src != "announce" {
		t.Fatalf("hit = %+v", h)
	}
	_, err = a.Query(ctx, b.LocalAddr(), "announce_peer", map[string]any{"info_hash": ih.Raw(), "port": int64(1), "token": "forged"}, nil)
	var ke *krpc.Error
	if !errors.As(err, &ke) || ke.Code != krpc.ErrProtocol {
		t.Fatalf("forged token: err = %v", err)
	}
}

func TestSampleInfohashes(t *testing.T) {
	ids := []krpc.ID{krpc.RandomID(), krpc.RandomID(), krpc.RandomID()}
	b := newNode(t, nil, dht.Hooks{Samples: func(max int) ([]krpc.ID, int) { return ids, 42 }})
	a := newNode(t, nil, dht.Hooks{})
	resp, err := a.Query(context.Background(), b.LocalAddr(), "sample_infohashes", map[string]any{"target": krpc.RandomID().Raw()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := krpc.Str(resp.R, "samples")
	num, _ := krpc.Int(resp.R, "num")
	if len(s) != 60 || num != 42 || s[:20] != ids[0].Raw() {
		t.Fatalf("samples len=%d num=%d", len(s), num)
	}
	if _, ok := krpc.Int(resp.R, "interval"); !ok {
		t.Fatal("no interval")
	}
}

func TestUnknownMethod(t *testing.T) {
	a := newNode(t, nil, dht.Hooks{})
	b := newNode(t, nil, dht.Hooks{})
	_, err := a.Query(context.Background(), b.LocalAddr(), "vote", map[string]any{}, nil)
	var ke *krpc.Error
	if !errors.As(err, &ke) || ke.Code != krpc.ErrMethodUnknown {
		t.Fatalf("err = %v", err)
	}
}

func silentSocket(t *testing.T) *net.UDPConn {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func addrOf(c *net.UDPConn) netip.AddrPort {
	ap := c.LocalAddr().(*net.UDPAddr).AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func TestTimeout(t *testing.T) {
	bus := events.NewBus(64)
	a := newNode(t, bus, dht.Hooks{})
	start := time.Now()
	_, err := a.Query(context.Background(), addrOf(silentSocket(t)), "ping", map[string]any{}, nil)
	if !errors.Is(err, dht.ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout took too long")
	}
	<-bus.C() // query_sent
	if (<-bus.C()).Kind != events.QueryTimeout {
		t.Fatal("no timeout event")
	}
}

func TestSpoofedReplyIsIgnored(t *testing.T) {
	a := newNode(t, nil, dht.Hooks{})
	target := silentSocket(t)
	spoofer := silentSocket(t)
	go func() {
		buf := make([]byte, 2048)
		n, _, err := target.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		q, err := krpc.Parse(buf[:n])
		if err != nil {
			return
		}
		reply := &krpc.Msg{T: q.T, Y: "r", R: map[string]any{"id": krpc.RandomID().Raw()}}
		b, _ := reply.Encode()
		spoofer.WriteToUDPAddrPort(b, a.LocalAddr())
	}()
	_, err := a.Query(context.Background(), addrOf(target), "ping", map[string]any{}, nil)
	if !errors.Is(err, dht.ErrTimeout) {
		t.Fatalf("spoofed reply accepted: err = %v", err)
	}
}

func TestGarbageDoesNotStopNode(t *testing.T) {
	b := newNode(t, nil, dht.Hooks{})
	a := newNode(t, nil, dht.Hooks{})
	junk := silentSocket(t)
	for i := 0; i < 200; i++ {
		buf := make([]byte, 1+i*7%1400)
		rand.Read(buf)
		junk.WriteToUDPAddrPort(buf, b.LocalAddr())
	}
	junk.WriteToUDPAddrPort([]byte("d1:ad2:id3:abce1:q4:ping1:t2:aa1:y1:qe"), b.LocalAddr()) // bad id length
	if _, err := a.Query(context.Background(), b.LocalAddr(), "ping", map[string]any{}, nil); err != nil {
		t.Fatalf("node stopped answering: %v", err)
	}
}

func TestRepeatedTimeoutsDropNodeFromTable(t *testing.T) {
	a := newNode(t, nil, dht.Hooks{})
	dead := addrOf(silentSocket(t))
	a.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: dead}, time.Now())
	for i := 0; i < 3; i++ {
		if a.Table().Len() != 1 {
			t.Fatalf("node removed after %d timeouts", i)
		}
		if _, err := a.Query(context.Background(), dead, "ping", map[string]any{}, nil); !errors.Is(err, dht.ErrTimeout) {
			t.Fatalf("err = %v", err)
		}
	}
	if a.Table().Len() != 0 {
		t.Fatal("dead node still in the table after 3 timeouts")
	}
}

func TestQueryRepliesWithoutIDAreCounted(t *testing.T) {
	a := newNode(t, nil, dht.Hooks{})
	c := silentSocket(t)
	go func() {
		buf := make([]byte, 2048)
		sz, from, err := c.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		q, _ := krpc.Parse(buf[:sz])
		b, _ := (&krpc.Msg{T: q.T, Y: "r", R: map[string]any{"x": "y"}}).Encode()
		c.WriteToUDPAddrPort(b, from)
	}()
	if _, err := a.Query(context.Background(), addrOf(c), "ping", map[string]any{}, nil); !errors.Is(err, krpc.ErrMalformed) {
		t.Fatalf("err = %v", err)
	}
	if a.MalformedReplies() != 1 {
		t.Fatalf("MalformedReplies = %d", a.MalformedReplies())
	}
}

func TestTransactionIDsAreRandom(t *testing.T) {
	a := newNode(t, nil, dht.Hooks{})
	c := silentSocket(t)
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		go a.Query(context.Background(), addrOf(c), "ping", map[string]any{}, nil)
	}
	buf := make([]byte, 2048)
	for i := 0; i < 20; i++ {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		sz, _, err := c.ReadFromUDPAddrPort(buf)
		if err != nil {
			t.Fatal(err)
		}
		q, err := krpc.Parse(buf[:sz])
		if err != nil || len(q.T) != 4 {
			t.Fatalf("bad query %v %v", q, err)
		}
		if seen[q.T] {
			t.Fatal("duplicate transaction id in flight")
		}
		seen[q.T] = true
	}
	// A counter would make consecutive ids differ by one in the last byte.
	seq := 0
	var prev uint32
	for tx := range seen {
		v := uint32(tx[0])<<24 | uint32(tx[1])<<16 | uint32(tx[2])<<8 | uint32(tx[3])
		if v-prev == 1 {
			seq++
		}
		prev = v
	}
	if seq > 2 {
		t.Fatal("transaction ids look sequential")
	}
}
