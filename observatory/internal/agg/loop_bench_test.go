package agg

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// bigAggregator holds n nodes spread over a realistic number of geo and
// client entries, half of them alive at now.
func bigAggregator(tb testing.TB, n int, now time.Time) *Aggregator {
	tb.Helper()
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	r := rand.New(rand.NewPCG(3, 4))
	geos := make([]uint32, 20_000)
	for i := range geos {
		geos[i] = a.internGeo(geo.Info{CountryISO: fmt.Sprintf("C%d", i%200), Country: "c", City: fmt.Sprintf("city%d", i),
			ASN: uint32(i % 5000), ASOrg: "org"})
	}
	clients := make([]uint16, 300)
	for i := range clients {
		clients[i] = a.internClient(fmt.Sprintf("client %d", i))
	}
	t := now.Unix()
	for i := 0; i < n; i++ {
		var id krpc.ID
		for j := range id {
			id[j] = byte(r.UintN(256))
		}
		at := time.Unix(t-int64(r.IntN(2*int(a.cfg.AliveWindow/time.Second))), 0)
		nd := a.touch(id, addr, "", at)
		nd.first = at.Unix() - int64(r.IntN(48*3600))
		nd.geo, nd.client = geos[r.IntN(len(geos))], clients[r.IntN(len(clients))]
		if r.IntN(4) == 0 {
			nd.setBEP51()
		}
	}
	return a
}

func BenchmarkCountAlive1M(b *testing.B) {
	now := time.Unix(1_800_000_000, 0)
	a := bigAggregator(b, 1_000_000, now)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.countAlive(now)
	}
}

func BenchmarkNetworkSnapshot1M(b *testing.B) {
	now := time.Unix(1_800_000_000, 0)
	a := bigAggregator(b, 1_000_000, now)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.networkSnapshot(now)
	}
}

func BenchmarkFlushMinute1M(b *testing.B) {
	now := time.Unix(1_800_000_000, 0)
	a := bigAggregator(b, 1_000_000, now)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.FlushMinute(context.Background(), now)
	}
}

// The event loop also sends the 1 Hz deltas, so no periodic scan of the node
// table may hold it for long (#44). Timing is skipped under -race and -short.
func TestLoopScansStayFastAt1M(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("timing test")
	}
	now := time.Unix(1_800_000_000, 0)
	a := bigAggregator(t, 1_000_000, now)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	for name, fn := range map[string]func(){
		"countAlive":      func() { a.countAlive(now) },
		"networkSnapshot": func() { a.networkSnapshot(now) },
		"FlushMinute":     func() { a.FlushMinute(context.Background(), now) },
	} {
		best := time.Hour
		for i := 0; i < 3; i++ {
			start := time.Now()
			fn()
			best = min(best, time.Since(start))
		}
		if best > 50*time.Millisecond {
			t.Errorf("%s took %v at 1M nodes, want under 50ms", name, best)
		}
	}
}

// The first snapshot after a start reads the store off the event loop, like
// the five-minute ones, so ticks continue while it runs.
func TestFirstSnapshotDoesNotBlockLoop(t *testing.T) {
	st := openStore(t)
	cfg := DefaultConfig()
	cfg.FirstSnapshot = 10 * time.Millisecond
	a := New(cfg, events.NewBus(8), nil, st, nil, nil)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	a.storeSnap = func(context.Context, wire.Snapshot, time.Time) {
		once.Do(func() { close(started) })
		<-release
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	defer close(release)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first snapshot never ran")
	}
	before := a.LastTick()
	deadline := time.Now().Add(3 * time.Second)
	for !a.LastTick().After(before) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !a.LastTick().After(before) {
		t.Fatal("event loop stopped ticking while the first snapshot ran")
	}
}

// Eviction moves the last node into each freed slot; every remaining node
// must still be found through the index.
func TestEvictNodesKeepsIndexConsistent(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	now := time.Unix(1_800_000_000, 0)
	var keep, drop []krpc.ID
	for i := 0; i < 1000; i++ {
		id := krpc.RandomID()
		if i%3 == 0 {
			a.touch(id, addr, "", now.Add(-a.cfg.NodeTTL-time.Minute))
			drop = append(drop, id)
		} else {
			a.touch(id, addr, "", now)
			keep = append(keep, id)
		}
	}
	a.evictNodes(now.Add(-a.cfg.NodeTTL).Unix())
	if len(a.nodes) != len(keep) || len(a.nodeIdx) != len(keep) {
		t.Fatalf("nodes = %d idx = %d, want %d", len(a.nodes), len(a.nodeIdx), len(keep))
	}
	for _, id := range keep {
		i, ok := a.nodeIdx[keyOf(id)]
		if !ok || a.nodes[i].key != keyOf(id) {
			t.Fatal("kept node lost from the index")
		}
	}
	for _, id := range drop {
		if _, ok := a.nodeIdx[keyOf(id)]; ok {
			t.Fatal("evicted node still indexed")
		}
	}
}
