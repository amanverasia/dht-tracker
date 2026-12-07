package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func TestTopExtAndRecent(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	a := torrent("Older", now.Add(-time.Hour))
	a.TopExt = "mkv"
	b := torrent("Newer", now)
	b.Category = "audio"
	s.Insert(ctx, a)
	s.Insert(ctx, b)
	got, err := s.Get(ctx, a.Infohash)
	if err != nil || got.TopExt != "mkv" {
		t.Fatalf("TopExt = %q err = %v", got.TopExt, err)
	}
	all, _ := s.Recent(ctx, "", 10)
	if len(all) != 2 || all[0].Name != "Newer" {
		t.Fatalf("recent = %+v", all)
	}
	audio, _ := s.Recent(ctx, "audio", 10)
	if len(audio) != 1 || audio[0].Name != "Newer" {
		t.Fatalf("recent audio = %+v", audio)
	}
	w, _ := s.Window(ctx)
	if w.Count != 2 || w.Bytes != 6000 {
		t.Fatalf("window = %+v", w)
	}
}

func TestMigrationIsIdempotent(t *testing.T) {
	s := open(t)
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
}

func TestMetricsAndSeries(t *testing.T) {
	s, ctx := open(t), context.Background()
	m0 := time.Unix(1_800_000_000, 0).Truncate(time.Minute)
	s.WriteMetrics(ctx, m0, map[string]float64{"responses": 10, "timeouts": 1})
	s.WriteMetrics(ctx, m0.Add(time.Minute), map[string]float64{"responses": 12})
	s.WriteMetrics(ctx, m0.Add(time.Minute), map[string]float64{"responses": 13}) // replace
	pts, err := s.Series(ctx, "responses", m0)
	if err != nil || len(pts) != 2 || pts[1].Value != 13 || !pts[0].Minute.Equal(m0) {
		t.Fatalf("series = %+v err = %v", pts, err)
	}
	if pts, _ := s.Series(ctx, "responses", m0.Add(time.Minute)); len(pts) != 1 {
		t.Fatal("since not applied")
	}
}

func TestSnapshots(t *testing.T) {
	s, ctx := open(t), context.Background()
	if at, data, err := s.Snapshot(ctx, time.Now()); err != nil || data != nil || !at.IsZero() {
		t.Fatalf("empty: %v %q %v", at, data, err)
	}
	t0 := time.Unix(1_800_000_000, 0)
	s.WriteSnapshot(ctx, t0, []byte(`{"at":1}`))
	s.WriteSnapshot(ctx, t0.Add(5*time.Minute), []byte(`{"at":2}`))
	if _, d, _ := s.Snapshot(ctx, t0.Add(7*time.Minute)); string(d) != `{"at":2}` {
		t.Fatalf("latest-before = %s", d)
	}
	if _, d, _ := s.Snapshot(ctx, t0.Add(time.Minute)); string(d) != `{"at":1}` {
		t.Fatalf("at-or-before = %s", d)
	}
	if _, d, _ := s.Snapshot(ctx, t0.Add(-time.Hour)); string(d) != `{"at":1}` {
		t.Fatalf("before-all falls back to oldest: %s", d)
	}
}

func TestHistsAndNames(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	small := torrent("Small Thing", now)
	small.Size, small.FileCount, small.Seeders, small.Leechers, small.TopExt = 5<<20, 1, 0, 0, "pdf"
	big := torrent("Big Thing", now)
	big.Size, big.FileCount, big.Seeders, big.Leechers, big.TopExt = 20<<30, 50, 30, 5, "mkv"
	adult := torrent("Hidden Title", now)
	adult.Category = "adult"
	adult.Size = 50 << 20 // keep it out of the <10MB bucket asserted below
	for _, x := range []Torrent{small, big, adult} {
		s.Insert(ctx, x)
	}
	h, err := s.Hists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if h.Sizes["<10MB"] != 1 || h.Sizes[">16GB"] != 1 || h.FileCounts["1"] != 1 || h.FileCounts["11-100"] != 1 ||
		h.Swarms["0"] != 1 || h.Swarms["11-100"] != 1 || h.Categories["adult"] != 1 || h.Extensions["mkv"] != 1 {
		b, _ := json.Marshal(h)
		t.Fatalf("hists = %s", b)
	}
	names, _ := s.Names(ctx, now.Add(-time.Hour))
	for _, n := range names {
		if n.Name == "Hidden Title" {
			t.Fatal("adult name returned by Names")
		}
	}
	if len(names) != 2 {
		t.Fatalf("names = %+v", names)
	}
}

// Follow-up to #28: a title the operator masked must not feed trending words.
func TestNamesSkipsDenylistedTorrents(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	masked, kept := torrent("Masked Title", now), torrent("Kept Title", now)
	for _, x := range []Torrent{masked, kept} {
		s.Insert(ctx, x)
	}
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{masked.Infohash: denylist.Mask}))
	t.Cleanup(func() { denylist.Use(nil) })
	names, err := s.Names(ctx, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0].Name != "Kept Title" {
		t.Fatalf("names = %+v, want only the unmasked title", names)
	}
}

func TestTop(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	var ids []krpc.ID
	for _, sw := range [][2]int{{1, 0}, {50, 50}, {10, 0}} {
		tr := torrent("t", now)
		tr.Seeders, tr.Leechers = sw[0], sw[1]
		s.Insert(ctx, tr)
		ids = append(ids, tr.Infohash)
	}
	top, err := s.Top(ctx, 2)
	if err != nil || len(top) != 2 || top[0].Infohash != ids[1] || top[1].Infohash != ids[2] {
		t.Fatalf("top = %+v err = %v", top, err)
	}
}

func TestMeta(t *testing.T) {
	s, ctx := open(t), context.Background()
	if v, ok, err := s.GetMeta(ctx, "k"); err != nil || ok || v != "" {
		t.Fatalf("missing key: %q %v %v", v, ok, err)
	}
	s.SetMeta(ctx, "k", "one")
	s.SetMeta(ctx, "k", "two")
	if v, ok, err := s.GetMeta(ctx, "k"); err != nil || !ok || v != "two" {
		t.Fatalf("got %q %v %v", v, ok, err)
	}
}

// Rows written before swarm estimates were capped read back clamped.
func TestSwarmCountsClampedOnRead(t *testing.T) {
	s, ctx := open(t), context.Background()
	tr := torrent("Old Row", time.Unix(1_800_000_000, 0))
	tr.Seeders, tr.Leechers = math.MaxInt64, -5
	s.Insert(ctx, tr)
	got, err := s.Get(ctx, tr.Infohash)
	if err != nil || got.Seeders > 10000 || got.Leechers != 0 {
		t.Fatalf("seeders=%d leechers=%d err=%v", got.Seeders, got.Leechers, err)
	}
}

func TestLastWriteTracksSuccessfulWrites(t *testing.T) {
	s, ctx := open(t), context.Background()
	if !s.LastWrite().IsZero() {
		t.Fatal("LastWrite set on a fresh store")
	}
	before := time.Now().Add(-time.Second)
	if err := s.WriteMetrics(ctx, time.Unix(1_800_000_000, 0), map[string]float64{"x": 1}); err != nil {
		t.Fatal(err)
	}
	if !s.LastWrite().After(before) {
		t.Fatal("WriteMetrics did not record a write")
	}
}

// Series filters by key; with only the (minute, key) primary key it scanned
// every metric in the time range (#34).
func TestSeriesUsesKeyIndex(t *testing.T) {
	s, ctx := open(t), context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	for m := 0; m < 120; m++ {
		vals := map[string]float64{}
		for k := 0; k < 40; k++ {
			vals[fmt.Sprintf("k%d", k)] = float64(m)
		}
		if err := s.WriteMetrics(ctx, t0.Add(time.Duration(m)*time.Minute), vals); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.DB().QueryContext(ctx, `EXPLAIN QUERY PLAN `+seriesQuery, "k3", t0.Unix())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	got := strings.Join(plan, "; ")
	if !strings.Contains(got, "metrics_key_minute") || !strings.Contains(got, "key=?") {
		t.Fatalf("series plan does not use the key index: %s", got)
	}
	pts, err := s.Series(ctx, "k3", t0.Add(60*time.Minute))
	if err != nil || len(pts) != 60 || pts[0].Value != 60 {
		t.Fatalf("series = %d points, err %v", len(pts), err)
	}
}
