package agg

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

func openStore(t *testing.T) *store.Store {
	s, err := store.Open(filepath.Join(t.TempDir(), "agg.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestUnknownMethodBucketedAsOther(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	a.Apply(events.Event{Kind: events.QueryReceived, At: time.Now(), NodeID: krpc.RandomID(), Method: "evil\nkey"})
	a.Apply(events.Event{Kind: events.TorrentFailed, At: time.Now(), Reason: "weird"})
	if a.counters["queries_received.other"] != 1 || a.counters["metadata_failed.other"] != 1 {
		t.Fatalf("counters = %v", a.counters)
	}
	for k := range a.counters {
		if !KnownMetric(k) {
			t.Errorf("counter %q is not a known metric", k)
		}
	}
}

func TestKnownMetric(t *testing.T) {
	for k, want := range map[string]bool{
		"responses": true, "queries_sent": true, "queries_sent.get_peers": true, "metadata_failed.timeout": true,
		"latency_p99": true, "cpu_pct": true, "frontier": true, "lookups_empty": true, "queries_limited": true, "frontier_evicted": true, "frontier_refused": true, "pipeline_wait_p50": true, "pipeline_stale": true, "pipeline_touch_dropped": true, "pipeline_sightings": true, "pipeline_known": true, "pipeline_failed": true,
		"queries_sent.evil": false, "nope": false, "": false, "responses.x": false, "'; DROP TABLE": false,
	} {
		if KnownMetric(k) != want {
			t.Errorf("KnownMetric(%q) = %v", k, !want)
		}
	}
}

func TestFlushMinuteWritesMetrics(t *testing.T) {
	st := openStore(t)
	a := New(DefaultConfig(), events.NewBus(8), nil, st, nil, func(time.Time) map[string]float64 { return map[string]float64{"cpu_pct": 12} })
	now := time.Unix(1_800_000_060, 0)
	for i := 0; i < 4; i++ {
		a.Apply(events.Event{Kind: events.QuerySent, At: now, Method: "sample_infohashes"})
	}
	for i := 0; i < 3; i++ {
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Latency: time.Duration(100*(i+1)) * time.Millisecond})
	}
	a.Apply(events.Event{Kind: events.QueryReceived, At: now, NodeID: krpc.RandomID(), Method: "ping"})
	a.Apply(events.Event{Kind: events.QueryReceived, At: now, NodeID: krpc.RandomID(), Method: "get_peers"})
	a.Apply(events.Event{Kind: events.InfohashDiscovered, At: now, Infohash: krpc.RandomID(), Source: "sample"})
	a.Apply(events.Event{Kind: events.TorrentFailed, At: now, Infohash: krpc.RandomID(), Reason: "timeout"})
	a.Apply(events.Event{Kind: events.TorrentFailed, At: now, Infohash: krpc.RandomID(), Reason: "no_peers"})
	ctx := context.Background()
	a.FlushMinute(ctx, now)
	for key, want := range map[string]float64{"queries_received": 2, "queries_received.ping": 1, "infohashes": 1,
		"metadata_failed": 2, "metadata_failed.timeout": 1, "queries_sent": 4, "responses": 3, "response_rate": 0.75, "latency_p50": 200, "cpu_pct": 12, "nodes_new": 5} {
		pts, err := st.Series(ctx, key, now.Add(-time.Hour))
		if err != nil || len(pts) != 1 || pts[0].Value != want {
			t.Errorf("%s = %+v err = %v, want %v", key, pts, err, want)
		}
	}
	if len(a.counters) != 0 {
		t.Fatal("counters not reset")
	}
}

func TestSnapshotWritesDistributions(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "Ubuntu Desktop ISO", Size: 5 << 30, FileCount: 1, Category: "software",
		FirstSeen: now, LastSeen: now, Source: "sample", TopExt: "iso"}
	st.Insert(ctx, tr)
	a := New(DefaultConfig(), nil, fakeGeo{}, st, nil, nil)
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Addr: addr, Client: "UT\x03\x05", Latency: 120 * time.Millisecond})
	a.Snapshot(ctx, now)
	_, data, err := st.Snapshot(ctx, now)
	if err != nil || data == nil {
		t.Fatalf("no snapshot: %v", err)
	}
	var s wire.Snapshot
	json.Unmarshal(data, &s)
	if len(s.Countries) != 1 || s.Countries[0].Key != "DE" || s.Countries[0].Count != 1 {
		t.Fatalf("countries = %+v", s.Countries)
	}
	if len(s.Cities) != 1 || s.Cities[0].Lat == 0 || s.Hosting[0].Key != "hosting" || s.Clients[0].Key != "µTorrent" {
		t.Fatalf("cities=%+v hosting=%+v clients=%+v", s.Cities, s.Hosting, s.Clients)
	}
	if len(s.ASNs) != 1 || s.ASNs[0].Key != "AS24940" || s.ASNs[0].Label != "Hetzner Online GmbH" {
		t.Fatalf("asns = %+v", s.ASNs)
	}
	if s.Categories[0].Key != "software" || s.Extensions[0].Key != "iso" || len(s.Sizes) != 6 || len(s.Latency) != 6 {
		t.Fatalf("torrent dists = %+v %+v %+v", s.Categories, s.Extensions, s.Sizes)
	}
}

func TestTrending(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var rows []store.NameRow
	for i := 0; i < 8; i++ { // "blender" surges in the last 6 h
		rows = append(rows, store.NameRow{Name: "Blender 5.1 Linux x64", FirstSeen: now.Add(-time.Hour)})
	}
	for i := 0; i < 40; i++ { // "ubuntu" is steady across 48 h
		rows = append(rows, store.NameRow{Name: "Ubuntu 26.04 Desktop", FirstSeen: now.Add(-time.Duration(i) * time.Hour)})
	}
	got := Trending(rows, now, 6*time.Hour, 10)
	if len(got) == 0 || got[0].Key != "blender" {
		t.Fatalf("trending = %+v", got)
	}
	for _, b := range got {
		if b.Key == "1080p" || b.Key == "x64" || b.Key == "26" || b.Key == "linux" && b.Count < 5 {
			t.Errorf("unexpected token %q", b.Key)
		}
	}
	for i := 0; i < 8; i++ {
		rows = append(rows, store.NameRow{Name: "Some.Show.S01E02.1080p.WEB.h264-EZTVx DDP5.1", FirstSeen: now.Add(-time.Hour)})
	}
	for _, b := range Trending(rows, now, 6*time.Hour, 50) {
		if strings.IndexFunc(b.Key, unicode.IsDigit) >= 0 || b.Key == "eztvx" {
			t.Errorf("release tag %q in trending words", b.Key)
		}
	}
}

func TestSeedFeedFromStoreIsMasked(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	for i, tr := range []store.Torrent{
		{Infohash: krpc.RandomID(), Name: "Some Movie", Size: 7, FileCount: 1, Category: "video", Seeders: 3},
		{Infohash: krpc.RandomID(), Name: "explicit title", Size: 9, FileCount: 2, Category: "adult"},
	} {
		tr.FirstSeen, tr.LastSeen, tr.Source = now.Add(time.Duration(i)*time.Second), now, "sample"
		st.Insert(ctx, tr)
	}
	a := New(DefaultConfig(), nil, nil, st, nil, nil)
	a.SeedFeed(ctx)
	a.Tick(now.Add(time.Minute))
	var f wire.Frame
	if err := json.Unmarshal(a.LiveJSON(), &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Feed) != 2 || f.Feed[0].Name != wire.MaskedName || !f.Feed[0].Masked || f.Feed[1].Name != "Some Movie" ||
		f.Feed[1].Seeders != 3 || f.Feed[1].At != now.Unix() {
		t.Fatalf("seeded feed = %+v", f.Feed)
	}
}

func TestAsyncWindowAndSnapshot(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: "Ubuntu", Size: 11, FileCount: 1, Category: "software",
		FirstSeen: now, LastSeen: now, Source: "sample"})
	a := New(DefaultConfig(), nil, fakeGeo{}, st, nil, nil)
	a.refreshWindowAsync(ctx)
	select {
	case w := <-a.windowC:
		if w.Count != 1 || w.Bytes != 11 {
			t.Fatalf("window = %+v", w)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("async window never arrived")
	}
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Addr: addr})
	a.snapshotAsync(ctx, now)
	deadline := time.Now().Add(5 * time.Second)
	for a.snapBusy.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	_, data, err := st.Snapshot(ctx, now)
	var s wire.Snapshot
	if err != nil || json.Unmarshal(data, &s) != nil || len(s.Countries) != 1 || len(s.Categories) != 1 {
		t.Fatalf("async snapshot = %s err = %v", data, err)
	}
}

// On shutdown the aggregator writes the partial minute, so a restart does
// not lose up to a minute of metrics (#11).
func TestRunFlushesOnStopAndTracksTicks(t *testing.T) {
	st := openStore(t)
	a := New(DefaultConfig(), events.NewBus(8), nil, st, nil, nil)
	if !a.LastTick().IsZero() {
		t.Fatal("LastTick set before any tick")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for a.LastTick().IsZero() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if a.LastTick().IsZero() {
		t.Fatal("LastTick never advanced")
	}
	a.bus.Emit(events.Event{Kind: events.QuerySent, At: time.Now(), Method: "ping"})
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	pts, err := st.Series(context.Background(), "queries_sent", time.Now().Add(-time.Hour))
	if err != nil || len(pts) != 1 || pts[0].Value != 1 {
		t.Fatalf("final flush: %+v err %v", pts, err)
	}
}
