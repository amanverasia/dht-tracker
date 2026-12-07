package agg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep42"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

type fakeGeo struct{}

func (fakeGeo) Lookup(netip.Addr) geo.Info {
	return geo.Info{CountryISO: "DE", Country: "Germany", City: "Falkenstein", Lat: 50.47, Lon: 12.37, ASN: 24940, ASOrg: "Hetzner Online GmbH"}
}

type sink struct {
	mu     sync.Mutex
	frames [][]byte
}

func (s *sink) Broadcast(b []byte) { s.mu.Lock(); s.frames = append(s.frames, b); s.mu.Unlock() }

func (s *sink) last(t *testing.T) wire.Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	var f wire.Frame
	if err := json.Unmarshal(s.frames[len(s.frames)-1], &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func idWithPrefix(b0, b1 byte) krpc.ID {
	id := krpc.RandomID()
	id[0], id[1] = b0, b1
	return id
}

var addr = netip.MustParseAddrPort("5.9.1.2:6881")

func TestSlice(t *testing.T) {
	if Slice(idWithPrefix(0, 0)) != 0 || Slice(idWithPrefix(0xff, 0xff)) != 359 || Slice(idWithPrefix(0x80, 0)) != 180 {
		t.Fatal("slice mapping wrong")
	}
}

func TestTickBuildsDeltaAndState(t *testing.T) {
	s := &sink{}
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, s, nil)
	now := time.Unix(1_800_000_000, 0)
	ref, n1, n2 := idWithPrefix(0x00, 0), idWithPrefix(0x40, 0), idWithPrefix(0x80, 0)
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: ref, Addr: addr, Client: "LT\x02\x00", Method: "sample_infohashes", BEP51: true, Latency: 80 * time.Millisecond})
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: n1, Addr: addr, Referrer: ref, HasReferrer: true, Method: "sample_infohashes"})
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: n2, Addr: addr, Referrer: ref, HasReferrer: true, Method: "find_node"})
	a.Apply(events.Event{Kind: events.QuerySent, At: now, Method: "sample_infohashes"})
	a.Apply(events.Event{Kind: events.InfohashDiscovered, At: now, Infohash: idWithPrefix(0xc0, 0), Source: "sample"})
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: krpc.RandomID(), Name: "Some Movie", Size: 5, Files: 1, Category: "video"})
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: krpc.RandomID(), Name: "explicit title", Size: 5, Files: 1, Category: "adult"})
	a.Tick(now)

	d := s.last(t)
	if d.Type != "delta" || len(d.Ring.Slices) != Slices || len(d.Ring.Chords) != 2 || len(d.Ring.Ticks) != 1 || d.Ring.Ticks[0] != 270 {
		t.Fatalf("ring = %+v", d.Ring)
	}
	if d.Ring.Slices[0] != 255 {
		t.Fatalf("busiest slice should be 255, got %d", d.Ring.Slices[0])
	}
	if len(d.Graph.Nodes) != 3 || len(d.Graph.Edges) != 2 {
		t.Fatalf("graph = %+v", d.Graph)
	}
	if g := d.Graph.Nodes[0]; g.Country != "DE" || g.ASOrg != "Hetzner Online GmbH" || g.Client != "libtorrent" || len(g.ID) != 8 {
		t.Fatalf("graph node = %+v", g)
	}
	if len(d.Feed) != 2 || d.Feed[1].Name != wire.MaskedName || !d.Feed[1].Masked {
		t.Fatalf("feed = %+v", d.Feed)
	}
	if d.KPI.NodesSeen != 3 || d.KPI.QueriesPerSec != 1 || d.KPI.Funnel.Fetched != 2 || d.KPI.Funnel.Discovered != 1 {
		t.Fatalf("kpi = %+v", d.KPI)
	}

	var st wire.Frame
	if err := json.Unmarshal(a.LiveJSON(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Type != "state" || len(st.Graph.Nodes) != 3 || len(st.Feed) != 2 || st.Feed[0].Name != wire.MaskedName {
		t.Fatalf("state = %+v", st)
	}
}

// A torrent added to the denylist after it reached the feed is masked (or,
// when blocked, dropped) from the next frame on, without a restart.
func TestFeedAppliesDenylistLater(t *testing.T) {
	s := &sink{}
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, s, nil)
	now := time.Unix(1_800_000_000, 0)
	masked, blocked, plain := krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	for _, ih := range []krpc.ID{plain, blocked, masked} {
		a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: ih, Name: "Leaked title", Size: 5, Files: 1, Category: "video"})
	}
	a.Tick(now)
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{masked: denylist.Mask, blocked: denylist.Block}))
	t.Cleanup(func() { denylist.Use(nil) })
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: blocked, Name: "Leaked title", Size: 5, Files: 1, Category: "video"})
	a.Tick(now.Add(3 * time.Second))
	if d := s.last(t); !(d.FeedRevision == 1 && len(d.Feed) == 2 && d.Feed[0].Infohash == masked.String() && d.Feed[0].Masked && d.Feed[1].Infohash == plain.String()) {
		t.Fatalf("connected viewers did not receive the corrected feed: %+v", d)
	}
	var st wire.Frame
	if err := json.Unmarshal(a.LiveJSON(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Feed) != 2 || st.Feed[0].Infohash != masked.String() || st.Feed[0].Name != wire.MaskedName ||
		!st.Feed[0].Masked || st.Feed[1].Name != "Leaked title" {
		t.Fatalf("state feed = %+v", st.Feed)
	}
}

func TestLiveLiteJSONDropsGraph(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, &sink{}, nil)
	now := time.Unix(1_800_000_000, 0)
	ref := krpc.RandomID()
	for i := 0; i < 3; i++ {
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Addr: addr, Referrer: ref, HasReferrer: true})
	}
	a.Tick(now)
	if !strings.Contains(string(a.LiveLiteJSON()), `"lite":true`) {
		t.Fatalf("lite frame lacks lite flag: %s", a.LiveLiteJSON())
	}
	var lite, full wire.Frame
	if err := json.Unmarshal(a.LiveLiteJSON(), &lite); err != nil || lite.Type != "state" || !lite.Lite ||
		len(lite.Graph.Nodes) != 0 || lite.Graph.Edges == nil || len(lite.Ring.Slices) != Slices {
		t.Fatalf("lite = %+v err = %v", lite, err)
	}
	if err := json.Unmarshal(a.LiveJSON(), &full); err != nil || full.Lite || len(full.Graph.Nodes) == 0 {
		t.Fatalf("full = %+v err = %v", full, err)
	}
	if strings.Contains(string(a.LiveJSON()), `"lite"`) {
		t.Fatal("full frame carries a lite field")
	}
}

func TestGraphCapsAndExpiry(t *testing.T) {
	s := &sink{}
	cfg := DefaultConfig()
	cfg.GraphAddsPerSec = 2
	a := New(cfg, nil, nil, nil, s, nil)
	now := time.Unix(1_800_000_000, 0)
	ref := krpc.RandomID()
	for i := 0; i < 5; i++ {
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Referrer: ref, HasReferrer: true})
	}
	a.Tick(now)
	if n := len(s.last(t).Graph.Nodes); n != 2 {
		t.Fatalf("added %d nodes, want 2 (per-second cap)", n)
	}
	a.Tick(now.Add(11 * time.Minute))
	if e := len(s.last(t).Graph.Expired); e != 2 {
		t.Fatalf("expired %d, want 2", e)
	}
}

func TestEmptyLiveJSONIsValidState(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	var f wire.Frame
	if err := json.Unmarshal(a.LiveJSON(), &f); err != nil || f.Type != "state" || len(f.Ring.Slices) != Slices {
		t.Fatalf("empty state = %+v err = %v", f, err)
	}
}

func TestRefreshCountsAlive(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	now := time.Unix(1_800_000_000, 0)
	a.Apply(events.Event{Kind: events.QueryReceived, At: now.Add(-time.Hour), NodeID: krpc.RandomID(), Method: "ping"})
	a.Apply(events.Event{Kind: events.QueryReceived, At: now, NodeID: krpc.RandomID(), Method: "ping"})
	a.Refresh(context.TODO(), now)
	if a.alive != 1 {
		t.Fatalf("alive = %d, want 1", a.alive)
	}
}

func TestGraphEdgesExpireByAgeAndAreCapped(t *testing.T) {
	g := newGraph()
	desc := func(id krpc.ID) wire.GraphNode { return wire.GraphNode{} }
	a, b, c := krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	g.link(a, b, desc, 0, 100, 100)
	g.link(a, c, desc, 360, 100, 100)
	g.link(b, c, desc, 360, 100, 100)
	g.expire(60)
	if len(g.nodes) != 3 || len(g.edges) != 2 {
		t.Fatalf("nodes = %d edges = %d, want 3 and 2 (stale a->b edge gone)", len(g.nodes), len(g.edges))
	}
	if _, ok := g.edges[[2]krpc.ID{a, b}]; ok {
		t.Fatal("stale edge survived")
	}
	if e := len(g.full(10).Edges); e != 2 {
		t.Fatalf("state edges = %d, want 2", e)
	}

	// 10 nodes fully linked could make 90 edges; the cap is 4 per node.
	g = newGraph()
	ids := make([]krpc.ID, 10)
	for i := range ids {
		ids[i] = krpc.RandomID()
	}
	for _, x := range ids {
		for _, y := range ids {
			g.link(x, y, desc, 0, len(ids), 1000)
		}
	}
	if len(g.nodes) != 10 || len(g.edges) != edgesPerNode*len(ids) {
		t.Fatalf("nodes = %d edges = %d, want 10 and %d", len(g.nodes), len(g.edges), edgesPerNode*len(ids))
	}
	// The state frame carries fewer edges per node than the window keeps.
	if e := len(g.full(10).Edges); e != stateEdgesPerNode*10 {
		t.Fatalf("state edges = %d, want %d", e, stateEdgesPerNode*10)
	}
}

func TestInboundSendersFailingBEP42AreNotCounted(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	now := time.Unix(1_800_000_000, 0)
	ip := netip.MustParseAddr("1.2.3.4")
	from := netip.AddrPortFrom(ip, 6881)
	valid, err := bep42.Generate(ip, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	invalid := valid
	invalid[0] ^= 0xff
	if bep42.Valid(ip, invalid) {
		t.Fatal("test ID unexpectedly valid")
	}

	// A query's source address is unverified: a spoofed sender ID must not
	// become a node in the statistics.
	a.Apply(events.Event{Kind: events.QueryReceived, At: now, NodeID: invalid, Addr: from, Method: "get_peers"})
	if len(a.nodes) != 0 || a.newNodes != 0 {
		t.Fatalf("BEP 42-invalid querier counted: nodes=%d new=%d", len(a.nodes), a.newNodes)
	}
	if a.counters["queries_received.get_peers"] != 1 {
		t.Fatal("the query itself should still be counted")
	}
	a.Apply(events.Event{Kind: events.QueryReceived, At: now, NodeID: valid, Addr: from, Method: "ping"})
	if len(a.nodes) != 1 {
		t.Fatalf("BEP 42-valid querier not counted: nodes=%d", len(a.nodes))
	}
	// A node that answered our query proved its address, so it counts even
	// without a BEP 42 ID (many clients do not implement BEP 42).
	other := netip.AddrPortFrom(netip.MustParseAddr("5.6.7.8"), 6881)
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: invalid, Addr: other})
	if len(a.nodes) != 2 {
		t.Fatalf("responder not counted: nodes=%d", len(a.nodes))
	}
}

func TestFeedNamesAreCapped(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	a.Apply(events.Event{Kind: events.TorrentFetched, At: time.Now(), Infohash: krpc.RandomID(),
		Name: strings.Repeat("ü", 5000), Category: "other"})
	if len(a.feedNew) != 1 {
		t.Fatal("no feed item")
	}
	if n := utf8.RuneCountInString(a.feedNew[0].Name); n > FeedNameRunes {
		t.Fatalf("feed name has %d runes, cap %d", n, FeedNameRunes)
	}
}

// The state frame every new viewer gets must stay small even with a full
// graph, many distinct AS organisations and a full feed of long names (#14).
func TestStateFrameStaysSmall(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	now := time.Unix(1_800_000_000, 0)
	n := 0
	desc := func(id krpc.ID) wire.GraphNode {
		n++
		return wire.GraphNode{Angle: Slice(id), Country: "DE",
			ASOrg:  "Example Hosting Provider Network Number " + strconv.Itoa(n%1500),
			Client: "libtorrent 2.0." + strconv.Itoa(n%40)}
	}
	// Exactly the nodes the state frame keeps, each with the most edges a
	// node can have: the densest graph the frame can carry.
	ids := make([]krpc.ID, a.cfg.GraphStateMax)
	for i := range ids {
		ids[i] = krpc.RandomID()
	}
	for i := range ids {
		for j := 1; j <= edgesPerNode; j++ {
			a.graph.link(ids[i], ids[(i+j)%len(ids)], desc, now.Unix(), a.cfg.GraphMax, len(ids)*2)
		}
	}
	for i := 0; i < a.cfg.FeedSize; i++ {
		a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: krpc.RandomID(),
			Name: strings.Repeat("Long Torrent Name ", 20), Size: 5, Files: 1, Category: "video"})
	}
	a.Tick(now)
	size := len(a.LiveJSON())
	if size > 300_000 {
		t.Fatalf("state frame is %d bytes, want at most 300 kB", size)
	}
	t.Logf("worst-case state frame: %d bytes", size)
	var f wire.Frame
	if err := json.Unmarshal(a.LiveJSON(), &f); err != nil || len(f.Graph.Nodes) != a.cfg.GraphStateMax || len(f.Graph.Edges) == 0 {
		t.Fatalf("state graph: %d nodes %d edges err %v", len(f.Graph.Nodes), len(f.Graph.Edges), err)
	}
}

// Published graph IDs must not carry the BEP 42 prefix, which is derived
// from the node's IP address (#37).
func TestGraphIDsCarryNoBEP42Prefix(t *testing.T) {
	s := &sink{}
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, s, nil)
	a.graph.key = [32]byte{7} // fixed, so the check below is deterministic
	now := time.Unix(1_800_000_000, 0)
	ip := netip.MustParseAddr("5.9.1.2")
	var ids []krpc.ID
	for i := 0; i < 20; i++ {
		id, err := bep42.Generate(ip, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// Same first 4 bytes, different rest: must still get distinct IDs.
	twin := ids[0]
	twin[10] ^= 0xff
	ids = append(ids, twin)
	for i := 1; i < len(ids); i++ {
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: ids[i], Addr: addr, Referrer: ids[0], HasReferrer: true})
	}
	a.Tick(now)
	d := s.last(t)
	if len(d.Graph.Nodes) != len(ids) {
		t.Fatalf("graph has %d nodes, want %d", len(d.Graph.Nodes), len(ids))
	}
	seen := map[string]bool{}
	for _, n := range d.Graph.Nodes {
		if len(n.ID) != 8 {
			t.Fatalf("id %q is not 8 hex chars", n.ID)
		}
		seen[n.ID] = true
		for _, id := range ids {
			if strings.HasPrefix(n.ID, hex.EncodeToString(id[:2])) {
				t.Fatalf("published id %s carries the BEP 42 prefix of %x", n.ID, id[:4])
			}
		}
	}
	if len(seen) != len(ids) {
		t.Fatalf("%d distinct public ids for %d nodes", len(seen), len(ids))
	}
	for _, e := range d.Graph.Edges {
		if !seen[e[0]] || !seen[e[1]] {
			t.Fatalf("edge %v names a node not in the graph", e)
		}
	}
}

func TestFeedModerationCanReplaceWithEmptyList(t *testing.T) {
	s := &sink{}
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, s, nil)
	now := time.Unix(1_800_000_000, 0)
	ih := krpc.RandomID()
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: ih, Name: "Old title", Category: "video"})
	a.Tick(now)
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{ih: denylist.Block}))
	t.Cleanup(func() { denylist.Use(nil) })
	a.Tick(now.Add(time.Second))
	d := s.last(t)
	if d.FeedRevision != 1 || len(d.Feed) != 0 {
		t.Fatalf("empty replacement missing: %+v", d)
	}
	var st wire.Frame
	if err := json.Unmarshal(a.LiveJSON(), &st); err != nil {
		t.Fatal(err)
	}
	if st.FeedRevision != 1 || len(st.Feed) != 0 {
		t.Fatal("cached state was not refreshed on moderation tick")
	}
	a.Tick(now.Add(2 * time.Second))
	if d = s.last(t); d.FeedRevision != 1 {
		t.Fatal("unchanged protection advanced revision")
	}
}

// The published angle carries at most a coarse bucket of the ID: ids whose
// slices fall in one bucket land anywhere in it, and a node's angle is stable.
func TestPublishedAngleIsQuantised(t *testing.T) {
	g := newGraph()
	seen := map[int]bool{}
	for i := 0; i < 2000; i++ {
		id := krpc.RandomID()
		ang := g.pubAngle(id)
		if ang < 0 || ang >= Slices {
			t.Fatalf("angle %d out of [0,%d)", ang, Slices)
		}
		if ang/angleWidth != Slice(id)/angleWidth {
			t.Fatalf("angle %d left the bucket of slice %d", ang, Slice(id))
		}
		if g.pubAngle(id) != ang {
			t.Fatal("angle not stable for one node")
		}
		seen[ang] = true
	}
	// Same slice, different ids: the exact slice must not be recoverable.
	positions := map[int]bool{}
	for i := 0; i < 400; i++ {
		positions[g.pubAngle(idWithPrefix(0x80, 0))] = true // always slice 180
	}
	if len(positions) < 2 {
		t.Fatal("angle is a function of the slice alone")
	}
}

// A forged query source cannot light ring slices; a BEP 42-valid one can.
func TestQueryReceivedRingNeedsBEP42(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	from := netip.MustParseAddrPort("1.2.3.4:6881")
	invalid := idWithPrefix(0x80, 0)
	if bep42.Valid(from.Addr(), invalid) {
		t.Skip("random ID happened to be valid")
	}
	a.Apply(events.Event{Kind: events.QueryReceived, At: time.Now(), NodeID: invalid, Addr: from, Method: "ping"})
	if a.ring.counts[Slice(invalid)] != 0 {
		t.Fatal("invalid querier lit the ring")
	}
	valid, err := bep42.Generate(from.Addr(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a.Apply(events.Event{Kind: events.QueryReceived, At: time.Now(), NodeID: valid, Addr: from, Method: "ping"})
	if a.ring.counts[Slice(valid)] != 1 {
		t.Fatal("valid querier did not light the ring")
	}
}

func TestFeedItemCarriesScraped(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	for _, scraped := range []bool{false, true} {
		a.Apply(events.Event{Kind: events.TorrentFetched, At: time.Now(), Infohash: krpc.RandomID(), Name: "n", Category: "other", Scraped: scraped})
	}
	if len(a.feedNew) != 2 || a.feedNew[0].Scraped || !a.feedNew[1].Scraped {
		t.Fatalf("feed items: %+v", a.feedNew)
	}
}
