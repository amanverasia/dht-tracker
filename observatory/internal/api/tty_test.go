package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/agg"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

func TestTerminalEndpointsAndCurlAutoDetect(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	hub := NewHub(10)
	a := agg.New(agg.DefaultConfig(), events.NewBus(32), geoStub{}, st, hub, nil)
	now := time.Now()
	for i := 0; i < 6; i++ {
		a.Apply(events.Event{
			Kind: events.ResponseReceived, At: now,
			NodeID: krpc.RandomID(), Addr: netip.MustParseAddrPort("203.0.113.10:6881"),
			Client: "LT\x02\x00", Latency: 35 * time.Millisecond, BEP51: true,
		})
	}
	normalIH := krpc.RandomID()
	adultIH := krpc.RandomID()
	if _, err := st.Insert(ctx, store.Torrent{
		Infohash: normalIH, Name: "Ubuntu Server ISO", Size: 2_000_000_000, FileCount: 1,
		Category: "software", Seeders: 42, Leechers: 5, ScrapedAt: now,
		FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "ubuntu.iso", Size: 2_000_000_000}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Insert(ctx, store.Torrent{
		Infohash: adultIH, Name: "Secret Adult Film", Size: 1_000_000, FileCount: 1,
		Category: "adult", FirstSeen: now, LastSeen: now, Source: "sample",
		Files: []metadata.File{{Path: "adult.mp4", Size: 1_000_000}},
	}); err != nil {
		t.Fatal(err)
	}
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: normalIH, Name: "Ubuntu Server ISO", Size: 2_000_000_000, Files: 1, Category: "software", Seeders: 42, Scraped: true})
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: adultIH, Name: "Secret Adult Film", Size: 1_000_000, Files: 1, Category: "adult"})
	a.Refresh(ctx, now)
	a.Snapshot(ctx, now)
	a.Tick(now)

	h := New(Config{SearchPerMinute: 100}, st, a, hub, staticFS).Handler()

	// Root with curl UA auto-detects terminal view instead of HTML.
	curlReq := httptest.NewRequest(http.MethodGet, "/", nil)
	curlReq.Header.Set("User-Agent", "curl/8.7.1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, curlReq)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ESTUDELY DHT OBSERVATORY") || strings.Contains(w.Body.String(), "<!doctype html>") {
		t.Fatalf("curl / = %d: %.200s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "Secret Adult Film") {
		t.Fatalf("curl / leaked adult title")
	}

	// Browser UA still gets HTML on /.
	browserReq := httptest.NewRequest(http.MethodGet, "/", nil)
	browserReq.Header.Set("User-Agent", "Mozilla/5.0")
	browserReq.Header.Set("Accept", "text/html")
	bw := httptest.NewRecorder()
	h.ServeHTTP(bw, browserReq)
	if bw.Code != http.StatusOK || !strings.Contains(strings.ToLower(bw.Body.String()), "<html") {
		t.Fatalf("browser / = %d: %.200s", bw.Code, bw.Body.String())
	}

	// Curl country shorthand /NL works.
	shReq := httptest.NewRequest(http.MethodGet, "/NL?plain=1", nil)
	shReq.Header.Set("User-Agent", "curl/8.7.1")
	sw := httptest.NewRecorder()
	h.ServeHTTP(sw, shReq)
	if sw.Code != http.StatusOK || !strings.Contains(sw.Body.String(), "Netherlands (NL)") {
		t.Fatalf("curl /NL = %d: %s", sw.Code, sw.Body.String())
	}

	// Test core terminal endpoints.
	checks := map[string]string{
		"/help?plain=1":                "ESTUDELY DHT OBSERVATORY — TERMINAL EDITION",
		"/oneline?plain=1":             "DHT ",
		"/metrics.txt":                 "dht_nodes_alive 6",
		"/ring?plain=1":                "KEYSPACE RING",
		"/map?plain=1":                 "SOLAR TERMINATOR",
		"/country/NL?plain=1":          "Netherlands (NL)",
		"/as/AS1136?plain=1":           "AS1136 · KPN B.V.",
		"/compare/NL/NL?plain=1":       "COUNTRY DUEL",
		"/hash/hello+world?plain=1":    "KEYSPACE SPECIMEN",
		"/key/" + normalIH.String():    "Ubuntu Server ISO",
		"/top?plain=1":                 "Ubuntu Server ISO",
		"/recent?cat=software&plain=1": "Ubuntu Server ISO",
		"/search/ubuntu?plain=1":       "Ubuntu Server ISO",
		"/live?once=1&plain=1":         "ESTUDELY DHT OBSERVATORY · LIVE",
		"/seismo?once=1&plain=1":       "DHT SEISMOGRAPH TAPE",
		"/wire?once=1&plain=1":         "KRPC ANONYMISED WIRE TELETYPE",
	}
	for path, want := range checks {
		rw, body := doGet(h, path)
		if rw.Code != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("GET %s = %d, want %q, got:\n%.250s", path, rw.Code, want, body)
		}
		if strings.Contains(string(body), "Secret Adult Film") {
			t.Errorf("GET %s leaked adult title", path)
		}
	}

	// /oneline?format=json emits valid JSON.
	rw, jb := doGet(h, "/oneline?format=json")
	var one map[string]any
	if rw.Code != http.StatusOK || json.Unmarshal(jb, &one) != nil || one["topCountry"] != "NL" {
		t.Fatalf("/oneline?format=json = %d %s", rw.Code, jb)
	}

	// /recent rejects adult category cleanly.
	rw, _ = doGet(h, "/recent?cat=adult")
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("/recent?cat=adult = %d, want 400", rw.Code)
	}
}

func TestLiveFrameMergePreservesRollingSparkAndFeed(t *testing.T) {
	base := wire.Frame{
		Type: "state",
		At:   100,
		KPI:  wire.KPI{NodesAlive: 1000, QueriesPerSec: 400, ResponseRate: 0.5},
		Spark: wire.Spark{
			Queries:      []wire.Point{{T: 95, V: 100}, {T: 96, V: 200}, {T: 97, V: 300}, {T: 98, V: 400}, {T: 99, V: 500}},
			Discovered:   []wire.Point{{T: 95, V: 10}, {T: 96, V: 20}, {T: 97, V: 30}, {T: 98, V: 40}, {T: 99, V: 50}},
			ResponseRate: []wire.Point{{T: 95, V: 0.4}, {T: 96, V: 0.45}, {T: 97, V: 0.5}, {T: 98, V: 0.55}, {T: 99, V: 0.6}},
		},
		Ring: wire.Ring{Slices: make([]int, 360)},
		Feed: []wire.FeedItem{
			{Infohash: "aaa", Name: "Torrent A", Category: "video", At: 99},
			{Infohash: "bbb", Name: "Torrent B", Category: "audio", At: 98},
			{Infohash: "ccc", Name: "Torrent C", Category: "software", At: 97},
		},
		FeedRevision: 1,
	}

	// 1. A 1-point delta with no new torrents keeps the sparkline history and all 3 torrents.
	d1 := wire.Frame{
		Type:         "delta",
		At:           101,
		KPI:          wire.KPI{NodesAlive: 1005, QueriesPerSec: 420, ResponseRate: 0.52},
		Spark:        wire.Spark{Queries: []wire.Point{{T: 100, V: 420}}, Discovered: []wire.Point{{T: 100, V: 60}}},
		FeedRevision: 1,
	}
	m1 := mergeLiveFrame(base, d1)
	if len(m1.Spark.Queries) != 6 || len(m1.Spark.Discovered) != 6 {
		t.Fatalf("after empty delta: q=%d d=%d, want 6/6", len(m1.Spark.Queries), len(m1.Spark.Discovered))
	}
	if len(m1.Feed) != 3 || m1.Feed[0].Infohash != "aaa" {
		t.Fatalf("after empty delta: feed = %+v", m1.Feed)
	}

	// 2. A delta with D then E prepends E then D ahead of A, B, C and deduplicates B.
	d2 := wire.Frame{
		Type: "delta",
		At:   102,
		Spark: wire.Spark{
			Queries:    []wire.Point{{T: 101, V: 430}},
			Discovered: []wire.Point{{T: 101, V: 70}},
		},
		Feed: []wire.FeedItem{
			{Infohash: "bbb", Name: "Torrent B", Category: "audio", At: 102},
			{Infohash: "ddd", Name: "Torrent D", Category: "games", At: 102},
			{Infohash: "eee", Name: "Torrent E", Category: "books", At: 102},
			{Infohash: "xxx", Name: "Secret Adult Film", Category: "adult", At: 102},
			{Infohash: "yyy", Name: "Masked Item", Category: "video", Masked: true, At: 102},
		},
		FeedRevision: 1,
	}
	m2 := mergeLiveFrame(m1, d2)
	if len(m2.Spark.Queries) != 7 {
		t.Fatalf("after d2: spark queries len = %d, want 7", len(m2.Spark.Queries))
	}
	wantOrder := []string{"yyy", "xxx", "eee", "ddd", "bbb", "aaa", "ccc"}
	if len(m2.Feed) != len(wantOrder) {
		t.Fatalf("after d2: feed len = %d (%+v), want %d", len(m2.Feed), m2.Feed, len(wantOrder))
	}
	for i, ih := range wantOrder {
		if m2.Feed[i].Infohash != ih {
			t.Fatalf("after d2: feed[%d] = %s, want %s", i, m2.Feed[i].Infohash, ih)
		}
	}

	fresh := map[string]bool{"eee": true, "ddd": true}
	plainStyle := ansiStyle{}
	colorStyle := paletteFor(httptest.NewRequest(http.MethodGet, "/live", nil))
	plainOut := renderLiveScreen(m2, wire.Keyspace{}, -1, fresh, false, true, plainStyle)
	for _, want := range []string{"Torrent E", "Torrent D", "Torrent B", "Torrent A", "Torrent C", "▸ books    Torrent E"} {
		if !strings.Contains(plainOut, want) {
			t.Errorf("rendered screen missing %q:\n%s", want, plainOut)
		}
	}
	for _, forbidden := range []string{"Secret Adult Film", "Masked Item"} {
		if strings.Contains(plainOut, forbidden) {
			t.Errorf("rendered screen leaked forbidden title %q", forbidden)
		}
	}

	// Non-empty 24-point sparkline stays visible rather than dropping to 1 char.
	for i := 0; i < 24; i++ {
		m2 = mergeLiveFrame(m2, wire.Frame{
			Type: "delta", At: int64(104 + i),
			Spark: wire.Spark{Queries: []wire.Point{{T: int64(104 + i), V: float64(300 + i*10)}}, Discovered: []wire.Point{{T: int64(104 + i), V: float64(20 + i)}}},
		})
	}
	if len(m2.Spark.Queries) < 24 {
		t.Fatalf("expected rolling sparkline history >= 24, got %d", len(m2.Spark.Queries))
	}

	ansiFirst := renderLiveScreen(m2, wire.Keyspace{}, -1, nil, true, false, colorStyle)
	ansiNext := renderLiveScreen(m2, wire.Keyspace{}, -1, fresh, false, false, colorStyle)
	if !strings.HasPrefix(ansiFirst, "\x1b[H\x1b[2J") {
		t.Errorf("first ANSI frame should clear screen first")
	}
	if !strings.HasPrefix(ansiNext, "\x1b[H") || strings.HasPrefix(ansiNext, "\x1b[H\x1b[2J") {
		t.Errorf("subsequent ANSI frame should home without full screen clear")
	}
	if !strings.Contains(ansiNext, "\x1b[K\n") || !strings.HasSuffix(ansiNext, "\x1b[J") {
		t.Errorf("subsequent ANSI frame should erase line tails and bottom")
	}

	// 3. A newer FeedRevision replaces the feed cleanly.
	d3 := wire.Frame{
		Type:         "delta",
		At:           130,
		Feed:         []wire.FeedItem{{Infohash: "fff", Name: "Torrent F", Category: "video", At: 130}},
		FeedRevision: 2,
	}
	m3 := mergeLiveFrame(m2, d3)
	if m3.FeedRevision != 2 || len(m3.Feed) != 1 || m3.Feed[0].Infohash != "fff" {
		t.Fatalf("revision bump failed: rev=%d feed=%+v", m3.FeedRevision, m3.Feed)
	}

	// 4. seedLiveFeed backfills recent non-adult items from the store when feed is empty.
	st := openStore(t)
	ctx := context.Background()
	now := time.Now()
	_, _ = st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: "Debian Live ISO", Size: 1024, FileCount: 1, Category: "software", FirstSeen: now, LastSeen: now, Source: "sample"})
	_, _ = st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: "Hidden Adult Item", Size: 1024, FileCount: 1, Category: "adult", FirstSeen: now, LastSeen: now, Source: "sample"})
	seeded := seedLiveFeed(ctx, st, nil, liveFeedVisible)
	if len(seeded) != 1 || seeded[0].Name != "Debian Live ISO" {
		t.Fatalf("seedLiveFeed = %+v, want only Debian Live ISO", seeded)
	}
}
