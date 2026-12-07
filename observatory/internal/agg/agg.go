// Package agg turns the crawler's event stream into live frames, minute
// metrics and distribution snapshots. One goroutine owns all state.
package agg

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep42"
	"github.com/amanverasia/dht-tracker/observatory/internal/clientid"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

type Config struct {
	AliveWindow     time.Duration
	NodeTTL         time.Duration
	NodeMax         int
	GraphWindow     time.Duration
	GraphMax        int
	GraphStateMax   int
	GraphAddsPerSec int
	ChordsPerSec    int
	TicksPerSec     int
	FeedSize        int
	SparkLen        int
	FirstSnapshot   time.Duration // delay before the first snapshot after a start
	// NodesFile, when set, is where the node table is saved on stop and
	// restored from on start, so a restart keeps the 48-hour node figures.
	NodesFile string
	OwnID     krpc.ID
	HasOwnID  bool
}

func DefaultConfig() Config {
	return Config{
		AliveWindow: 15 * time.Minute, NodeTTL: 48 * time.Hour, NodeMax: 5_000_000,
		GraphWindow: 10 * time.Minute, GraphMax: 50_000, GraphStateMax: 3_000, GraphAddsPerSec: 200,
		ChordsPerSec: 40, TicksPerSec: 30, FeedSize: 50, SparkLen: 120, FirstSnapshot: time.Minute,
	}
}

type Geo interface{ Lookup(netip.Addr) geo.Info }
type Sink interface{ Broadcast(frame []byte) }

// nodeKey is a one-way hash of a node ID. BEP 42 IDs carry bits derived from
// the node's IP, so the node table (which is saved to disk) never holds the ID
// itself; the rest of the ID is random, so the hash cannot be reversed.
type nodeKey uint64

func keyOf(id krpc.ID) nodeKey {
	h := sha256.Sum256(id[:])
	return nodeKey(binary.BigEndian.Uint64(h[:8]))
}

// nodeState holds no address: the address is used once for the geo lookup.
// It is 32 bytes (the table can hold millions): sb packs the node's ring
// slice (low 10 bits, sliceUnknown until seen again after a restart) with the
// BEP 51 flag (top bit). The slice is kept in memory only, never persisted.
type nodeState struct {
	key         nodeKey
	first, last int64
	geo         uint32
	client      uint16
	sb          uint16
}

const (
	sliceMask    = 0x3ff
	sliceUnknown = sliceMask
	bep51Bit     = 1 << 15
	bep42Bit     = 1 << 14
)

func (n *nodeState) slice() int     { return int(n.sb & sliceMask) }
func (n *nodeState) hasBEP51() bool { return n.sb&bep51Bit != 0 }
func (n *nodeState) setBEP51()      { n.sb |= bep51Bit }
func (n *nodeState) hasBEP42() bool { return n.sb&bep42Bit != 0 }
func (n *nodeState) setBEP42()      { n.sb |= bep42Bit }
func (n *nodeState) setSlice(s int) { n.sb = n.sb&^sliceMask | uint16(s)&sliceMask }

type rttSum struct {
	sum float64
	n   int64
}

type Aggregator struct {
	lastTick atomic.Int64 // unix nanoseconds of the last one-second tick in Run

	cfg    Config
	bus    *events.Bus
	geo    Geo
	st     *store.Store
	sink   Sink
	vitals func(time.Time) map[string]float64
	rng    *rand.Rand

	// The node table is a dense slice, so the periodic scans walk contiguous
	// memory, with nodeIdx mapping each key to its position.
	nodes      []nodeState
	nodeIdx    map[nodeKey]int32
	geoIdx     map[geo.Info]uint32
	geoTab     []geo.Info
	geoHosting []bool
	clientIdx  map[string]uint16
	clientTab  []string
	newNodes   int
	alive      int
	bep51Alive int
	bep42Alive int

	ring         ring
	graph        *graph
	feed         []wire.FeedItem
	feedNew      []wire.FeedItem
	feedRevision uint64

	sent, resp, disc       int64 // this second
	rate60                 [60][2]int64
	rate60i                int
	hour                   [60]wire.Funnel
	hourI                  int
	sparkQ, sparkD, sparkR []wire.Point

	counters   map[string]float64
	latencies  []float64
	latN       int
	fetchMs    []float64
	fetchN     int
	lat5m      []float64
	lat5N      int
	latPref    [13][]float64
	latPrefN   [13]int
	latCountry map[string]rttSum
	refCountry map[[2]string]int64
	refHosting map[[2]string]int64
	refTotal   int64
	refSince   int64
	window     store.WindowStats
	busDropped uint64
	lastState  int64

	live      atomic.Pointer[[]byte]
	liveLite  atomic.Pointer[[]byte]
	keyspace  atomic.Pointer[[]byte]
	asns      atomic.Pointer[[]byte]
	countries atomic.Pointer[[]byte]
	ecosystem atomic.Pointer[[]byte]
	referrals atomic.Pointer[[]byte]

	wireMu        sync.RWMutex
	wireBuf       []wire.WireFrame
	wireSeq       uint64
	wireSec       int64
	wireSecN      int
	wireSubs      map[chan wire.WireFrame]struct{}
	wireClosed    bool
	wireCountries map[string]bool

	// Store reads run off the event loop; results come back on windowC.
	windowC    chan store.WindowStats
	windowBusy atomic.Bool
	snapBusy   atomic.Bool
	storeSnap  func(context.Context, wire.Snapshot, time.Time) // storeSnapshot; tests replace it
}

func New(cfg Config, bus *events.Bus, g Geo, st *store.Store, sink Sink, vitals func(time.Time) map[string]float64) *Aggregator {
	a := &Aggregator{
		cfg: cfg, bus: bus, geo: g, st: st, sink: sink, vitals: vitals,
		rng:           rand.New(rand.NewPCG(1, 2)),
		nodeIdx:       map[nodeKey]int32{},
		geoIdx:        map[geo.Info]uint32{{}: 0},
		geoTab:        []geo.Info{{}},
		geoHosting:    []bool{false},
		clientIdx:     map[string]uint16{"unknown": 0},
		clientTab:     []string{"unknown"},
		graph:         newGraph(),
		counters:      map[string]float64{},
		latCountry:    map[string]rttSum{},
		refCountry:    map[[2]string]int64{},
		refHosting:    map[[2]string]int64{},
		wireSubs:      map[chan wire.WireFrame]struct{}{},
		wireCountries: map[string]bool{},
		windowC:       make(chan store.WindowStats, 1),
	}
	a.storeSnap = a.storeSnapshot
	empty := wire.Frame{Type: "state", Ring: wire.Ring{Slices: make([]int, Slices), Chords: [][2]int{}, Ticks: []int{}},
		Graph: wire.Graph{Nodes: []wire.GraphNode{}, Edges: [][2]string{}}, Feed: []wire.FeedItem{},
		Spark: wire.Spark{Queries: []wire.Point{}, Discovered: []wire.Point{}, ResponseRate: []wire.Point{}}}
	a.storeState(empty)
	return a
}

// storeState caches a full state frame and its lite variant, which drops the
// graph (by far the largest part) for viewers polling /api/live.
func (a *Aggregator) storeState(state wire.Frame) {
	if b, err := json.Marshal(state); err == nil {
		a.live.Store(&b)
	}
	state.Lite = true
	state.Graph = wire.Graph{Nodes: []wire.GraphNode{}, Edges: [][2]string{}}
	if b, err := json.Marshal(state); err == nil {
		a.liveLite.Store(&b)
	}
}

// LiveJSON returns the most recent full state frame. Safe for any goroutine.
func (a *Aggregator) LiveJSON() []byte { return *a.live.Load() }

// LiveLiteJSON returns the most recent state frame without the graph. Safe for
// any goroutine.
func (a *Aggregator) LiveLiteJSON() []byte { return *a.liveLite.Load() }

// LastTick is when Run last ran its one-second tick, or the zero time if it
// has not yet. /healthz uses it to notice a stalled aggregator.
func (a *Aggregator) LastTick() time.Time {
	if n := a.lastTick.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func (a *Aggregator) Run(ctx context.Context) error {
	sec := time.NewTicker(time.Second)
	ten := time.NewTicker(10 * time.Second)
	minute := time.NewTicker(time.Minute)
	five := time.NewTicker(5 * time.Minute)
	// First snapshot soon after a start so the site has distributions.
	firstAfter := a.cfg.FirstSnapshot
	if firstAfter <= 0 {
		firstAfter = time.Minute
	}
	first := time.NewTimer(firstAfter)
	defer first.Stop()
	defer sec.Stop()
	defer ten.Stop()
	defer minute.Stop()
	defer five.Stop()
	a.loadNodesFile()
	a.SeedFeed(ctx)
	a.Refresh(ctx, time.Now())
	for {
		select {
		case <-ctx.Done():
			a.CloseWire()
			// Write the partial minute so a restart does not lose it.
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			a.FlushMinute(fctx, time.Now())
			cancel()
			a.saveNodesFile()
			return nil
		case e := <-a.bus.C():
			a.Apply(e)
		case now := <-sec.C:
			a.Tick(now)
			a.lastTick.Store(now.UnixNano())
		case now := <-ten.C:
			a.countAlive(now)
			a.refreshWindowAsync(ctx)
		case w := <-a.windowC:
			a.window = w
		case now := <-minute.C:
			a.FlushMinute(ctx, now)
		case now := <-first.C:
			a.snapshotAsync(ctx, now)
		case now := <-five.C:
			a.snapshotAsync(ctx, now)
		}
	}
}

// refreshWindowAsync reloads window totals from the store on another
// goroutine; the result is applied by Run. At most one load is in flight.
func (a *Aggregator) refreshWindowAsync(ctx context.Context) {
	if a.st == nil || !a.windowBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.windowBusy.Store(false)
		if w, err := a.st.Window(ctx); err == nil {
			select {
			case a.windowC <- w:
			case <-ctx.Done():
			}
		}
	}()
}

// SeedFeed fills the live feed with the most recent stored torrents, masked,
// so the state frame is not empty after a restart.
func (a *Aggregator) SeedFeed(ctx context.Context) {
	if a.st == nil {
		return
	}
	ts, err := a.st.Recent(ctx, "", a.cfg.FeedSize)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("seed feed failed", "err", err)
		}
		return
	}
	feed := make([]wire.FeedItem, 0, len(ts))
	for _, t := range ts {
		name, masked := wire.MaskFor(t.Infohash.String(), t.Category, metadata.Truncate(t.Name, FeedNameRunes))
		feed = append(feed, wire.FeedItem{Infohash: t.Infohash.String(), Name: name, Size: t.Size, Files: t.FileCount,
			Category: t.Category, Seeders: t.Seeders, Leechers: t.Leechers, Scraped: !t.ScrapedAt.IsZero(), At: t.FirstSeen.Unix(), Masked: masked})
	}
	a.feed = feed
}

// denyFeed applies the operator's denylist to feed items built before an
// entry was added: blocked items are dropped and masked ones hidden. It
// never returns nil.
func denyFeed(items []wire.FeedItem) []wire.FeedItem {
	out := make([]wire.FeedItem, 0, len(items))
	for _, it := range items {
		switch denylist.LookupHex(it.Infohash) {
		case denylist.Block:
			continue
		case denylist.Mask:
			it.Name, it.Masked = wire.MaskedName, true
		}
		out = append(out, it)
	}
	return out
}

// FeedNameRunes caps names in the live feed, which goes to every viewer in
// every state frame.
const FeedNameRunes = 200

var knownMethods = map[string]bool{"ping": true, "find_node": true, "get_peers": true, "announce_peer": true, "sample_infohashes": true}

// method buckets remote-chosen method names so they cannot mint metric keys.
func method(m string) string {
	if knownMethods[m] {
		return m
	}
	return "other"
}

func (a *Aggregator) Apply(e events.Event) {
	switch e.Kind {
	case events.QuerySent:
		a.sent++
		m := method(e.Method)
		a.counters["queries_sent."+m]++
		if e.NodeID != (krpc.ID{}) {
			a.recordWire("out", m, e.NodeID, e.At, e.Client, 0, e.BEP51, e.HasReferrer, e.Referrer, false)
		}
	case events.ResponseReceived:
		a.resp++
		a.counters["responses"]++
		if e.ErrCode != 0 {
			a.counters["errors"]++
			return
		}
		ms := float64(e.Latency) / float64(time.Millisecond)
		a.latencies = sample(a.latencies, &a.latN, 8192, ms, a.rng)
		a.lat5m = sample(a.lat5m, &a.lat5N, 20000, ms, a.rng)
		n := a.touch(e.NodeID, e.Addr, e.Client, e.At)
		if n != nil {
			if e.BEP51 {
				n.setBEP51()
			}
			ng := a.geoTab[n.geo]
			if ng.CountryISO != "" {
				if cur, ok := a.latCountry[ng.CountryISO]; ok || len(a.latCountry) < 512 {
					cur.sum += ms
					cur.n++
					a.latCountry[ng.CountryISO] = cur
				}
			}
			if a.cfg.HasOwnID {
				bits := min(krpc.CommonPrefixLen(a.cfg.OwnID, e.NodeID), len(a.latPref)-1)
				a.latPref[bits] = sample(a.latPref[bits], &a.latPrefN[bits], 256, ms, a.rng)
			}
			if e.HasReferrer {
				if ri, ok := a.nodeIdx[keyOf(e.Referrer)]; ok {
					rg := a.geoTab[a.nodes[ri].geo]
					rc := hostClassName(rg, a.geoHosting[a.nodes[ri].geo])
					nc := hostClassName(ng, a.geoHosting[n.geo])
					if a.refSince == 0 {
						a.refSince = e.At.Unix()
					}
					a.refTotal++
					a.refHosting[[2]string{rc, nc}]++
					if rg.CountryISO != "" && ng.CountryISO != "" {
						pair := [2]string{rg.CountryISO, ng.CountryISO}
						if _, seen := a.refCountry[pair]; seen || len(a.refCountry) < 4096 {
							a.refCountry[pair]++
						}
					}
				}
			}
		}
		s := Slice(e.NodeID)
		a.ring.hit(s)
		a.recordWire("in", method(e.Method), e.NodeID, e.At, e.Client, int(math.Round(ms)), e.BEP51, e.HasReferrer, e.Referrer, false)
		if e.HasReferrer {
			a.ring.chords = sample(a.ring.chords, &a.ring.chordN, a.cfg.ChordsPerSec, [2]int{Slice(e.Referrer), s}, a.rng)
			a.graph.link(e.Referrer, e.NodeID, a.describe, e.At.Unix(), a.cfg.GraphMax, a.cfg.GraphAddsPerSec)
		}
	case events.QueryTimeout:
		a.counters["timeouts"]++
	case events.QueryReceived:
		m := method(e.Method)
		a.counters["queries_received."+m]++
		// A query's source can be spoofed, so its sender only becomes a node
		// in the statistics when its ID passes BEP 42 for that address.
		// Responders proved their address by answering, so they always count.
		// The same goes for the ring: a forged ID would light any slice.
		validB42 := bep42.Valid(e.Addr.Addr(), e.NodeID)
		if validB42 {
			a.touch(e.NodeID, e.Addr, e.Client, e.At)
			a.ring.hit(Slice(e.NodeID))
		}
		a.recordWire("in", m, e.NodeID, e.At, e.Client, 0, false, false, krpc.ID{}, validB42)
	case events.InfohashDiscovered:
		a.disc++
		a.counters["infohashes."+source(e.Source)]++
		a.hour[a.hourI].Discovered++
		s := Slice(e.Infohash)
		a.ring.hit(s)
		a.ring.ticks = sample(a.ring.ticks, &a.ring.tickN, a.cfg.TicksPerSec, s, a.rng)
	case events.TorrentFetched:
		a.counters["metadata_fetched"]++
		a.hour[a.hourI].Fetched++
		a.fetchMs = sample(a.fetchMs, &a.fetchN, 4096, float64(e.FetchDuration)/float64(time.Millisecond), a.rng)
		name, masked := wire.MaskFor(e.Infohash.String(), e.Category, metadata.Truncate(e.Name, FeedNameRunes))
		item := wire.FeedItem{Infohash: e.Infohash.String(), Name: name, Size: e.Size, Files: e.Files, Category: e.Category,
			Seeders: e.Seeders, Leechers: e.Leechers, Scraped: e.Scraped, At: e.At.Unix(), Masked: masked}
		a.feedNew = append(a.feedNew, item)
		a.feed = append([]wire.FeedItem{item}, a.feed...)
		if len(a.feed) > a.cfg.FeedSize {
			a.feed = a.feed[:a.cfg.FeedSize]
		}
	case events.TorrentFailed:
		a.counters["metadata_failed."+reason(e.Reason)]++
		a.hour[a.hourI].Failed++
	case events.Traffic:
		a.counters["bytes_in"] += float64(e.BytesIn)
		a.counters["bytes_out"] += float64(e.BytesOut)
		a.counters["packets_in"] += float64(e.PacketsIn)
		a.counters["packets_out"] += float64(e.PacketsOut)
	}
}

func source(s string) string {
	switch s {
	case "sample", "get_peers", "announce":
		return s
	}
	return "other"
}

func reason(r string) string {
	switch r {
	case "no_peers", "refused", "timeout", "invalid", "blocked":
		return r
	}
	return "other"
}

func (a *Aggregator) touch(id krpc.ID, addr netip.AddrPort, v string, at time.Time) *nodeState {
	t := at.Unix()
	k := keyOf(id)
	var n *nodeState
	if i, ok := a.nodeIdx[k]; ok {
		n = &a.nodes[i]
	} else {
		if len(a.nodes) >= a.cfg.NodeMax {
			return nil
		}
		ns := nodeState{key: k, first: t, sb: uint16(Slice(id))}
		if a.geo != nil && addr.IsValid() {
			ns.geo = a.internGeo(a.geo.Lookup(addr.Addr()))
		}
		n = a.addNode(ns)
		a.newNodes++
	}
	n.last = t
	if addr.IsValid() && bep42.Valid(addr.Addr(), id) {
		n.setBEP42()
	}
	if n.slice() == sliceUnknown {
		n.setSlice(Slice(id)) // restored from disk, which does not keep it
	}
	if n.client == 0 && v != "" {
		n.client = a.internClient(clientid.Decode(v))
	}
	return n
}

// addNode appends n to the node table. The pointer is valid until the table
// next changes.
func (a *Aggregator) addNode(n nodeState) *nodeState {
	a.nodeIdx[n.key] = int32(len(a.nodes))
	a.nodes = append(a.nodes, n)
	return &a.nodes[len(a.nodes)-1]
}

// evictNodes removes nodes last seen before cutoff, moving the last node into
// each freed slot.
func (a *Aggregator) evictNodes(cutoff int64) {
	for i := 0; i < len(a.nodes); {
		if a.nodes[i].last >= cutoff {
			i++
			continue
		}
		delete(a.nodeIdx, a.nodes[i].key)
		last := len(a.nodes) - 1
		if i != last {
			a.nodes[i] = a.nodes[last]
			a.nodeIdx[a.nodes[i].key] = int32(i)
		}
		a.nodes = a.nodes[:last]
	}
}

func (a *Aggregator) internGeo(g geo.Info) uint32 {
	if i, ok := a.geoIdx[g]; ok {
		return i
	}
	i := uint32(len(a.geoTab))
	a.geoTab = append(a.geoTab, g)
	a.geoHosting = append(a.geoHosting, geo.IsHosting(g.ASOrg))
	a.geoIdx[g] = i
	return i
}

func (a *Aggregator) internClient(c string) uint16 {
	if i, ok := a.clientIdx[c]; ok {
		return i
	}
	if len(a.clientTab) >= 65535 {
		return 0
	}
	i := uint16(len(a.clientTab))
	a.clientTab = append(a.clientTab, c)
	a.clientIdx[c] = i
	return i
}

func (a *Aggregator) describe(id krpc.ID) wire.GraphNode {
	// The graph sets ID itself (see graph.pubID).
	out := wire.GraphNode{Angle: Slice(id), Client: "unknown"}
	if i, ok := a.nodeIdx[keyOf(id)]; ok {
		n := &a.nodes[i]
		g := a.geoTab[n.geo]
		out.Country, out.ASOrg, out.Client, out.Hosting = g.CountryISO, g.ASOrg, a.clientTab[n.client], a.geoHosting[n.geo]
	}
	return out
}

func hostClassName(g geo.Info, isHosting bool) string {
	switch {
	case g.ASN == 0:
		return "unknown"
	case isHosting:
		return "hosting"
	default:
		return "residential"
	}
}

func appendCap(s []wire.Point, p wire.Point, n int) []wire.Point {
	s = append(s, p)
	if len(s) > n {
		s = s[len(s)-n:]
	}
	return s
}

// Tick closes one second: broadcasts a delta frame and, every 2 s, caches a
// full state frame for LiveJSON.
func (a *Aggregator) Tick(now time.Time) {
	t := now.Unix()
	a.rate60[a.rate60i] = [2]int64{a.sent, a.resp}
	a.rate60i = (a.rate60i + 1) % len(a.rate60)
	var s60, r60 int64
	for _, x := range a.rate60 {
		s60 += x[0]
		r60 += x[1]
	}
	rate := 0.0
	if s60 > 0 {
		rate = float64(r60) / float64(s60)
	}
	secRate := 0.0
	if a.sent > 0 {
		secRate = float64(a.resp) / float64(a.sent)
	}
	pq, pd, pr := wire.Point{T: t, V: float64(a.sent)}, wire.Point{T: t, V: float64(a.disc)}, wire.Point{T: t, V: secRate}
	a.sparkQ = appendCap(a.sparkQ, pq, a.cfg.SparkLen)
	a.sparkD = appendCap(a.sparkD, pd, a.cfg.SparkLen)
	a.sparkR = appendCap(a.sparkR, pr, a.cfg.SparkLen)

	kpi := a.kpi(rate)
	ring := a.ring.frame()
	gone := a.graph.expire(t - int64(a.cfg.GraphWindow/time.Second))
	previousFeed := a.feed
	a.feed = denyFeed(a.feed)
	protectionChanged := !slices.Equal(previousFeed, a.feed)
	feedNew := denyFeed(a.feedNew)
	if protectionChanged {
		a.feedRevision++
		// Connected viewers already have these rows. Send the corrected list,
		// including an empty list when every item was blocked.
		feedNew = append([]wire.FeedItem{}, a.feed...)
	}
	delta := wire.Frame{Type: "delta", At: t, KPI: kpi,
		Spark: wire.Spark{Queries: []wire.Point{pq}, Discovered: []wire.Point{pd}, ResponseRate: []wire.Point{pr}},
		Ring:  ring, Graph: a.graph.delta(gone), Feed: feedNew, FeedRevision: a.feedRevision}
	if a.sink != nil {
		if b, err := json.Marshal(delta); err == nil {
			a.sink.Broadcast(b)
		}
	}
	if t-a.lastState >= 2 || protectionChanged {
		feed := append([]wire.FeedItem{}, a.feed...)
		state := wire.Frame{Type: "state", At: t, KPI: kpi,
			Spark: wire.Spark{Queries: append([]wire.Point{}, a.sparkQ...), Discovered: append([]wire.Point{}, a.sparkD...),
				ResponseRate: append([]wire.Point{}, a.sparkR...)},
			Ring:  wire.Ring{Slices: ring.Slices, Chords: [][2]int{}, Ticks: []int{}},
			Graph: a.graph.full(a.cfg.GraphStateMax), Feed: feed, FeedRevision: a.feedRevision}
		a.storeState(state)
		a.lastState = t
	}
	a.sent, a.resp, a.disc = 0, 0, 0
	a.feedNew = nil
}

func (a *Aggregator) kpi(rate float64) wire.KPI {
	var f wire.Funnel
	for _, h := range a.hour {
		f.Discovered += h.Discovered
		f.Fetched += h.Fetched
		f.Failed += h.Failed
	}
	return wire.KPI{NodesAlive: a.alive, NodesSeen: len(a.nodes), TorrentsInWindow: a.window.Count,
		BytesIndexed: a.window.Bytes, QueriesPerSec: float64(a.sent), ResponseRate: rate, Funnel: f}
}

// Refresh recounts alive nodes and reloads window totals from the store,
// synchronously. Run uses countAlive and refreshWindowAsync instead.
func (a *Aggregator) Refresh(ctx context.Context, now time.Time) {
	a.countAlive(now)
	if a.st != nil && ctx != nil {
		if w, err := a.st.Window(ctx); err == nil {
			a.window = w
		}
	}
}

func (a *Aggregator) countAlive(now time.Time) {
	cutoff := now.Add(-a.cfg.AliveWindow).Unix()
	alive, b51, b42, placed := 0, 0, 0, 0
	var perSlice, perSliceHost, perSliceB42 [Slices]int
	perGeo := make([]int, len(a.geoTab))
	for i := range a.nodes {
		if n := &a.nodes[i]; n.last >= cutoff {
			alive++
			perGeo[n.geo]++
			if n.hasBEP51() {
				b51++
			}
			b42OK := n.hasBEP42()
			if b42OK {
				b42++
			}
			if s := n.slice(); s < Slices {
				perSlice[s]++
				placed++
				if n.geo < uint32(len(a.geoHosting)) && a.geoHosting[n.geo] {
					perSliceHost[s]++
				}
				if b42OK {
					perSliceB42[s]++
				}
			}
		}
	}
	coCounts := map[string]int{}
	for gi, c := range perGeo {
		if c == 0 {
			continue
		}
		if iso := a.geoTab[gi].CountryISO; iso != "" && iso != "??" {
			coCounts[iso] += c
		}
	}
	wireCountries := make(map[string]bool, len(coCounts))
	for iso, c := range coCounts {
		if c >= asFloor {
			wireCountries[iso] = true
		}
	}
	a.wireCountries = wireCountries
	a.alive, a.bep51Alive, a.bep42Alive = alive, b51, b42
	mean := float64(placed) / float64(Slices)
	var variance float64
	if mean > 0 {
		for _, c := range perSlice {
			d := float64(c) - mean
			variance += d * d
		}
		variance /= float64(Slices)
	}
	stddev := math.Sqrt(variance)
	var cv float64
	if mean > 0 {
		cv = stddev / mean
	}
	skewScore := int(math.Min(100, math.Round(cv*100)))
	hot := []int{}
	var anomalies []wire.SliceAnomaly
	if stddev > 0 && placed >= 10 {
		thresh := mean + 2.5*stddev
		for i, c := range perSlice {
			if float64(c) > thresh && c > 0 {
				hot = append(hot, i)
				anomalies = append(anomalies, wire.SliceAnomaly{
					Slice:      i,
					Nodes:      c,
					ZScore:     math.Round(((float64(c)-mean)/stddev)*10) / 10,
					HostingPct: math.Round(1000*float64(perSliceHost[i])/float64(c)) / 10,
					BEP42Pct:   math.Round(1000*float64(perSliceB42[i])/float64(c)) / 10,
				})
			}
		}
	}
	sort.Slice(anomalies, func(i, j int) bool {
		if anomalies[i].ZScore != anomalies[j].ZScore {
			return anomalies[i].ZScore > anomalies[j].ZScore
		}
		return anomalies[i].Slice < anomalies[j].Slice
	})
	if len(anomalies) > 8 {
		anomalies = anomalies[:8]
	}
	weather := "Warming up — collecting alive nodes"
	if placed >= 10 {
		if len(anomalies) == 0 {
			weather = "Quiet sky — keyspace uniform"
		} else {
			top := anomalies[0]
			prefixByte := (top.Slice * 256) / Slices
			weather = fmt.Sprintf("Dense cell in slice 0x%02x (+%.1fσ · %.0f%% hosting · %.0f%% BEP 42)", prefixByte, top.ZScore, top.HostingPct, top.BEP42Pct)
		}
	}
	if b, err := json.Marshal(wire.Keyspace{
		At: now.Unix(), Nodes: perSlice[:], Total: placed, Mean: mean, CV: cv, SkewScore: skewScore,
		HotSlices: hot, Anomalies: anomalies, Weather: weather,
	}); err == nil {
		a.keyspace.Store(&b)
	}
}

// KeyspaceJSON is the cached body of /api/keyspace: alive nodes per ring
// slice, refreshed every 10 s. Safe for any goroutine.
func (a *Aggregator) KeyspaceJSON() []byte {
	if b := a.keyspace.Load(); b != nil {
		return *b
	}
	b, _ := json.Marshal(wire.Keyspace{Nodes: make([]int, Slices), HotSlices: []int{}})
	return b
}

// ASNsJSON is the cached body of /api/asns, refreshed with each snapshot.
// Safe for any goroutine.
func (a *Aggregator) ASNsJSON() []byte {
	if b := a.asns.Load(); b != nil {
		return *b
	}
	b, _ := json.Marshal(wire.ASNs{ASNs: []wire.ASInfo{}})
	return b
}

// CountriesJSON returns cached country explorer aggregates.
func (a *Aggregator) CountriesJSON() []byte {
	if b := a.countries.Load(); b != nil {
		return *b
	}
	b, _ := json.Marshal(wire.Countries{Countries: []wire.CountryInfo{}})
	return b
}

// EcosystemJSON returns cached client ecosystem, compliance and latency aggregates.
func (a *Aggregator) EcosystemJSON() []byte {
	if b := a.ecosystem.Load(); b != nil {
		return *b
	}
	b, _ := json.Marshal(wire.Ecosystem{
		Clients: []wire.ClientEco{}, ExoticClients: []wire.Bucket{}, Compliance: []wire.CountryCompliance{},
		HostingLifetimes: wire.HostingLifetimes{
			Hosting: make([]int64, len(lifetimeOrder)), Residential: make([]int64, len(lifetimeOrder)), Unknown: make([]int64, len(lifetimeOrder)),
		},
		PrefixLatency: []wire.PrefixLatency{},
	})
	return b
}

// ReferralsJSON returns cached cross-border and hosting referral aggregates.
func (a *Aggregator) ReferralsJSON() []byte {
	if b := a.referrals.Load(); b != nil {
		return *b
	}
	b, _ := json.Marshal(wire.Referrals{Nodes: []wire.CountryCoord{}, Flows: []wire.CountryFlow{}, Hosting: []wire.HostingFlow{}})
	return b
}

// OwnSlice returns the ring slice for this node's own BEP 42 ID, or -1 if unset.
func (a *Aggregator) OwnSlice() int {
	if !a.cfg.HasOwnID {
		return -1
	}
	return Slice(a.cfg.OwnID)
}

const (
	wireBufCap    = 120
	wireMaxPerSec = 8
)

func (a *Aggregator) recordWire(dir, m string, id krpc.ID, at time.Time, rawClient string, rttMs int, bep51 bool, hasRef bool, ref krpc.ID, forceB42 bool) {
	sec := at.Unix()
	if sec != a.wireSec {
		a.wireSec = sec
		a.wireSecN = 0
	}
	if a.wireSecN >= wireMaxPerSec {
		return
	}
	a.wireSecN++

	slice := (Slice(id) / angleWidth) * angleWidth
	prefix := fmt.Sprintf("0x%x...", id[0]>>4)
	target := -1
	if hasRef {
		target = (Slice(ref) / angleWidth) * angleWidth
	}
	var country, client string
	bep42OK := forceB42
	if i, ok := a.nodeIdx[keyOf(id)]; ok {
		n := &a.nodes[i]
		if n.geo < uint32(len(a.geoTab)) {
			if iso := a.geoTab[n.geo].CountryISO; iso != "" && iso != "??" && a.wireCountries[iso] {
				country = iso
			}
		}
		if int(n.client) < len(a.clientTab) && a.clientTab[n.client] != "unknown" {
			client = a.clientTab[n.client]
		}
		bep42OK = bep42OK || n.hasBEP42()
		bep51 = bep51 || n.hasBEP51()
	} else if rawClient != "" {
		if decoded := clientid.Decode(rawClient); decoded != "" && decoded != "unknown" {
			client = decoded
		}
	}
	if rttMs > 0 {
		rttMs = max(10, ((rttMs+5)/10)*10)
	}

	bencode := formatWireBencode(dir, m, prefix, rttMs)
	parts := []string{}
	if country != "" {
		parts = append(parts, country)
	}
	if client != "" {
		parts = append(parts, client)
	}
	if bep42OK {
		parts = append(parts, "BEP 42 ok")
	}
	if bep51 {
		parts = append(parts, "BEP 51")
	}
	parts = append(parts, fmt.Sprintf("slice %d (%s)", slice, prefix))
	if rttMs > 0 {
		parts = append(parts, fmt.Sprintf("%dms", rttMs))
	}

	a.wireMu.Lock()
	a.wireSeq++
	frame := wire.WireFrame{
		Seq: a.wireSeq, At: sec, Dir: dir, Method: m, Country: country, Client: client,
		BEP42: bep42OK, BEP51: bep51, Slice: slice, Target: target, Prefix: prefix, RTTMs: rttMs,
		Bencode: bencode, Summary: strings.Join(parts, " · "),
	}
	a.wireBuf = append(a.wireBuf, frame)
	if len(a.wireBuf) > wireBufCap {
		a.wireBuf = a.wireBuf[len(a.wireBuf)-wireBufCap:]
	}
	for ch := range a.wireSubs {
		select {
		case ch <- frame:
		default:
		}
	}
	a.wireMu.Unlock()
}

func formatWireBencode(dir, m, prefix string, rttMs int) string {
	if rttMs > 0 || (dir == "in" && m == "other") {
		return fmt.Sprintf("d 1:r d 2:id 20:<%s> e 1:t 2:.. 1:y 1:r e", prefix)
	}
	if dir == "out" {
		return fmt.Sprintf("d 1:a d 2:id 20:<self> 6:target 20:<%s> e 1:q %d:%s 1:y 1:q e", prefix, len(m), m)
	}
	return fmt.Sprintf("d 1:a d 2:id 20:<%s> e 1:q %d:%s 1:t 2:.. 1:y 1:q e", prefix, len(m), m)
}

// WireFrames returns up to limit recent anonymised KRPC frames, newest first.
func (a *Aggregator) WireFrames(m string, limit int) []wire.WireFrame {
	if limit <= 0 {
		limit = 50
	}
	a.wireMu.RLock()
	defer a.wireMu.RUnlock()
	out := make([]wire.WireFrame, 0, min(limit, len(a.wireBuf)))
	for i := len(a.wireBuf) - 1; i >= 0; i-- {
		f := a.wireBuf[i]
		if m != "" && f.Method != m {
			continue
		}
		out = append(out, f)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// CloseWire closes all active /wire terminal stream subscriptions.
func (a *Aggregator) CloseWire() {
	a.wireMu.Lock()
	a.wireClosed = true
	for ch := range a.wireSubs {
		delete(a.wireSubs, ch)
		close(ch)
	}
	a.wireMu.Unlock()
}

// SubscribeWire registers a non-blocking stream of live anonymised KRPC frames.
func (a *Aggregator) SubscribeWire() (<-chan wire.WireFrame, func()) {
	ch := make(chan wire.WireFrame, 32)
	a.wireMu.Lock()
	if a.wireClosed {
		a.wireMu.Unlock()
		close(ch)
		return ch, func() {}
	}
	a.wireSubs[ch] = struct{}{}
	a.wireMu.Unlock()
	return ch, func() {
		a.wireMu.Lock()
		delete(a.wireSubs, ch)
		a.wireMu.Unlock()
	}
}
