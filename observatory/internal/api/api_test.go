package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

type liveStub struct{}

func (liveStub) LiveJSON() []byte     { return []byte(`{"type":"state","at":1}`) }
func (liveStub) LiveLiteJSON() []byte { return []byte(`{"type":"state","lite":true,"at":1}`) }

var staticFS = fstest.MapFS{
	"index.html":         {Data: []byte("<html>home</html>")},
	"assets/app-abc1.js": {Data: []byte("console.log(1)")},
}

func setup(t *testing.T) (*httptest.Server, *store.Store, *Hub) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hub := NewHub(2)
	srv := httptest.NewServer(New(Config{SearchPerMinute: 3}, st, liveStub{}, hub, staticFS).Handler())
	t.Cleanup(srv.Close)
	return srv, st, hub
}

func get(t *testing.T, url string) (*http.Response, string) {
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func TestEndpointsAndCaching(t *testing.T) {
	srv, st, _ := setup(t)
	ctx := context.Background()
	now := time.Now()
	normal := store.Torrent{Infohash: krpc.RandomID(), Name: "Ubuntu Desktop", Size: 10, FileCount: 1, Category: "software",
		FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "ubuntu.iso", Size: 10}}}
	adult := store.Torrent{Infohash: krpc.RandomID(), Name: "Secret Explicit Title", Size: 10, FileCount: 1, Category: "adult",
		FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "secret.mp4", Size: 10}}}
	st.Insert(ctx, normal)
	st.Insert(ctx, adult)
	st.WriteMetrics(ctx, now.Truncate(time.Minute), map[string]float64{"responses": 7})
	st.WriteSnapshot(ctx, now, []byte(`{"at":5}`))

	cases := []struct {
		path, cache, contains string
	}{
		{"/api/live", "public, max-age=2", `"type":"state"`},
		{"/api/live?lite=1", "public, max-age=2", `"lite":true`},
		{"/api/series?metric=responses&range=1h", "public, max-age=60", `"v":7`},
		{"/api/distributions", "public, max-age=60", `"at":5`},
		{"/api/torrents/recent?limit=5", "public, max-age=10", "Ubuntu Desktop"},
		{"/api/torrent/" + normal.Infohash.String(), "public, max-age=60", "ubuntu.iso"},
		{"/api/search?q=ubuntu", "public, max-age=30", "Ubuntu Desktop"},
		{"/healthz", "no-store", "ok"},
		{"/", "no-cache", "home"},
		{"/some/client/route", "no-cache", "home"},
		{"/assets/app-abc1.js", "public, max-age=31536000, immutable", "console.log"},
	}
	for _, c := range cases {
		resp, body := get(t, srv.URL+c.path)
		if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != c.cache || !strings.Contains(body, c.contains) {
			t.Errorf("%s: status=%d cache=%q body=%.120s", c.path, resp.StatusCode, resp.Header.Get("Cache-Control"), body)
		}
	}
	for _, p := range []string{"/api/torrents/recent", "/api/torrent/" + adult.Infohash.String(), "/api/search?q=secret"} {
		_, body := get(t, srv.URL+p)
		if strings.Contains(body, "Secret Explicit") || strings.Contains(body, "secret.mp4") {
			t.Errorf("%s leaked an adult title: %.200s", p, body)
		}
	}
}

func TestBadParameters(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{
		"/api/series?metric=nope", "/api/series?metric=responses&range=7d", "/api/series",
		"/api/torrent/xyz", "/api/torrent/" + strings.Repeat("a", 39),
		"/api/torrents/recent?limit=-1", "/api/torrents/recent?limit=abc", "/api/torrents/recent?category=%27",
		"/api/search", "/api/search?q=" + strings.Repeat("a", 300), "/api/distributions?at=yesterday",
	} {
		resp, body := get(t, srv.URL+p)
		if resp.StatusCode != 400 {
			t.Errorf("%s: status %d body %.100s, want 400", p, resp.StatusCode, body)
		}
	}
	resp, _ := get(t, srv.URL+"/api/torrent/"+krpc.RandomID().String())
	if resp.StatusCode != 404 {
		t.Errorf("unknown torrent: %d, want 404", resp.StatusCode)
	}
}

func TestSearchRateLimit(t *testing.T) {
	srv, _, _ := setup(t)
	codes := map[int]int{}
	for i := 0; i < 20; i++ {
		req, _ := http.NewRequest("GET", srv.URL+"/api/search?q=x", nil)
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		codes[resp.StatusCode]++
	}
	if codes[429] == 0 {
		t.Fatalf("no 429 after 20 searches: %v", codes)
	}
}

func TestWebSocketStateThenDeltasAndCap(t *testing.T) {
	srv, _, hub := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	c1, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.CloseNow()
	_, msg, err := c1.Read(ctx)
	if err != nil || !strings.Contains(string(msg), `"type":"state"`) {
		t.Fatalf("first message = %s err = %v", msg, err)
	}
	for hub.Count() != 1 {
		time.Sleep(10 * time.Millisecond)
	}
	hub.Broadcast([]byte(`{"type":"delta","at":2}`))
	_, msg, err = c1.Read(ctx)
	if err != nil || !strings.Contains(string(msg), `"delta"`) {
		t.Fatalf("delta = %s err = %v", msg, err)
	}
	c2, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.CloseNow()
	if _, resp, err := websocket.Dial(ctx, wsURL, nil); err == nil || resp == nil || resp.StatusCode != 503 {
		t.Fatalf("third viewer over cap 2: err=%v", err)
	}
}

func TestBroadcastDropsSlowClient(t *testing.T) {
	h := NewHub(10)
	slow := &client{send: make(chan []byte, 1)}
	h.mu.Lock()
	h.clients[slow] = struct{}{}
	h.mu.Unlock()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			h.Broadcast([]byte("x"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Broadcast blocked on a slow client")
	}
	if h.Count() != 0 {
		t.Fatal("slow client not dropped")
	}
}

func TestSeriesJSONShape(t *testing.T) {
	srv, st, _ := setup(t)
	st.WriteMetrics(context.Background(), time.Now().Truncate(time.Minute), map[string]float64{"cpu_pct": 3.5})
	_, body := get(t, srv.URL+"/api/series?metric=cpu_pct")
	var s struct {
		Metric string `json:"metric"`
		Points []struct {
			T int64   `json:"t"`
			V float64 `json:"v"`
		} `json:"points"`
	}
	if err := json.Unmarshal([]byte(body), &s); err != nil || s.Metric != "cpu_pct" || len(s.Points) != 1 || s.Points[0].V != 3.5 {
		t.Fatalf("series = %s err = %v", body, err)
	}
}

// A visitor key may stay in memory at most a minute after its last request.
func TestVisitorKeysHeldAtMostAMinute(t *testing.T) {
	v := newVisitors(30)
	t0 := time.Unix(1_800_000_000, 0)
	v.allow("k", t0)
	// Worst case: the last sweep that keeps the key runs just before the idle
	// limit, and the next one runs a full sweep interval later.
	v.sweep(t0.Add(visitorIdle - time.Millisecond))
	if v.len() != 1 {
		t.Fatal("key dropped too early")
	}
	last := t0.Add(visitorIdle - time.Millisecond + visitorSweep)
	if last.Sub(t0) > time.Minute {
		t.Fatalf("worst-case retention %v exceeds a minute", last.Sub(t0))
	}
	v.sweep(last)
	if v.len() != 0 {
		t.Fatal("key kept past a minute")
	}
}

func TestTopAndBatch(t *testing.T) {
	srv, st, _ := setup(t)
	ctx := context.Background()
	now := time.Now()
	st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: "Popular Distro", Size: 1, FileCount: 1, Category: "software",
		FirstSeen: now, LastSeen: now, Source: "sample", Seeders: 900})
	st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: "Hidden Hot Title", Size: 1, FileCount: 1, Category: "adult",
		FirstSeen: now, LastSeen: now, Source: "sample", Seeders: 999})
	st.WriteMetrics(ctx, now.Truncate(time.Minute), map[string]float64{"responses": 4, "timeouts": 1})

	resp, body := get(t, srv.URL+"/api/torrents/top?limit=5")
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "public, max-age=60" ||
		!strings.Contains(body, "Popular Distro") || strings.Contains(body, "Hidden Hot Title") {
		t.Fatalf("top: %d %s", resp.StatusCode, body)
	}
	resp, body = get(t, srv.URL+"/api/series/batch?metric=responses&metric=timeouts&range=1h")
	var got []struct {
		Metric string                `json:"metric"`
		Points []struct{ V float64 } `json:"points"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got) != 2 || got[0].Metric != "responses" ||
		got[1].Points[0].V != 1 || resp.Header.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("batch: %s err=%v", body, err)
	}
	for _, p := range []string{"/api/series/batch", "/api/series/batch?metric=nope", "/api/series/batch?metric=responses&range=9d",
		"/api/series/batch?" + strings.Repeat("metric=responses&", 17), "/api/torrents/top?limit=0"} {
		if resp, _ := get(t, srv.URL+p); resp.StatusCode != 400 {
			t.Errorf("%s: %d, want 400", p, resp.StatusCode)
		}
	}
}

func TestStaticNotBuilt(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "nb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer(New(Config{}, st, liveStub{}, NewHub(1), fstest.MapFS{".gitkeep": {}}).Handler())
	defer srv.Close()
	resp, body := get(t, srv.URL+"/")
	if resp.StatusCode != 200 || !strings.Contains(body, "frontend not built") || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("not-built page: %d %q", resp.StatusCode, body)
	}
}

// The category filter must apply before LIMIT: many better-ranked rows in
// other categories must not crowd out the matching ones (#10).
func TestSearchCategoryFilterAppliesBeforeLimit(t *testing.T) {
	srv, st, _ := setup(t)
	ctx := context.Background()
	now := time.Now()
	add := func(name, cat string) {
		st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: name, Size: 10, FileCount: 1, Category: cat,
			FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "a.bin", Size: 10}}})
	}
	for i := 0; i < 30; i++ {
		add("alpha alpha alpha", "video") // ranks above the book rows
	}
	for i := 0; i < 3; i++ {
		add("alpha guide to everything long title", "books")
	}
	resp, body := get(t, srv.URL+"/api/search?q=alpha&limit=10&category=books")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d book results, want 3: %s", len(got), body)
	}
	for _, r := range got {
		if r["category"] != "books" {
			t.Fatalf("non-book result %v", r)
		}
	}
}

func TestHealthzReportsStall(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var stalled error
	srv := httptest.NewServer(New(Config{Health: func(time.Time) error { return stalled }}, st, liveStub{}, NewHub(1), staticFS).Handler())
	t.Cleanup(srv.Close)
	if resp, body := get(t, srv.URL+"/healthz"); resp.StatusCode != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("healthy: %d %q", resp.StatusCode, body)
	}
	stalled = errors.New("aggregator stalled")
	resp, body := get(t, srv.URL+"/healthz")
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "aggregator") {
		t.Fatalf("stalled: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("healthz must not be cached")
	}
}

// Until the startup safety sweep has finished, nothing read from the store
// may be served (rows stored under older rules could show unmasked
// titles), but /healthz and the static UI must answer at once (#19).
func TestNotReadyGatesStoreReads(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	st.Insert(context.Background(), store.Torrent{Infohash: krpc.RandomID(), Name: "Unswept Row", Size: 1, FileCount: 1,
		Category: "video", FirstSeen: now, LastSeen: now, Source: "sample"})
	var ready atomic.Bool
	srv := httptest.NewServer(New(Config{Ready: ready.Load}, st, liveStub{}, NewHub(1), staticFS).Handler())
	t.Cleanup(srv.Close)
	for _, p := range []string{"/api/torrents/recent", "/api/torrents/top", "/api/search?q=unswept", "/api/live", "/api/distributions", "/ws"} {
		resp, body := get(t, srv.URL+p)
		if resp.StatusCode != http.StatusServiceUnavailable || strings.Contains(body, "Unswept") {
			t.Errorf("%s before ready: %d %q", p, resp.StatusCode, body)
		}
		if resp.Header.Get("Retry-After") == "" || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: missing Retry-After or no-store", p)
		}
	}
	for _, p := range []string{"/healthz", "/"} {
		if resp, _ := get(t, srv.URL+p); resp.StatusCode != 200 {
			t.Errorf("%s before ready: %d", p, resp.StatusCode)
		}
	}
	ready.Store(true)
	if resp, body := get(t, srv.URL+"/api/torrents/recent"); resp.StatusCode != 200 || !strings.Contains(body, "Unswept") {
		t.Fatalf("after ready: %d %q", resp.StatusCode, body)
	}
}

// The full frame (with the graph) only goes out over the WebSocket; polling
// /api/live always gets the small lite frame (#14).
func TestLiveEndpointServesLiteFrame(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{"/api/live", "/api/live?lite=1"} {
		resp, body := get(t, srv.URL+p)
		if resp.StatusCode != 200 || !strings.Contains(body, `"lite":true`) {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
}

// Unknown API paths and missing files are 404s, not the SPA page (#42).
func TestNotFoundIsNotTheSPA(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{"/api/nope", "/api/", "/api/torrents", "/api/live/extra", "/ws/x"} {
		resp, body := get(t, srv.URL+p)
		var v map[string]string
		if resp.StatusCode != 404 || resp.Header.Get("Cache-Control") != "no-store" ||
			!strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") || json.Unmarshal([]byte(body), &v) != nil || v["error"] == "" {
			t.Errorf("%s: status=%d cache=%q type=%q body=%.80s, want a 404 JSON error", p, resp.StatusCode,
				resp.Header.Get("Cache-Control"), resp.Header.Get("Content-Type"), body)
		}
	}
	resp, err := http.Post(srv.URL+"/api/live", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == 200 || strings.Contains(string(b), "home") {
		t.Errorf("POST /api/live: %d %.80s", resp.StatusCode, b)
	}
	for _, p := range []string{"/assets/missing.js", "/favicon.ico", "/robots.txt", "/x/y.css"} {
		resp, body := get(t, srv.URL+p)
		if resp.StatusCode != 404 || strings.Contains(body, "home") || resp.Header.Get("Cache-Control") == "public, max-age=31536000, immutable" {
			t.Errorf("%s: status=%d cache=%q body=%.80s, want a plain 404", p, resp.StatusCode, resp.Header.Get("Cache-Control"), body)
		}
	}
	for _, p := range []string{"/", "/some/client/route", "/index.html"} {
		if resp, body := get(t, srv.URL+p); resp.StatusCode != 200 || !strings.Contains(body, "home") {
			t.Errorf("%s: status=%d body=%.80s, want index.html", p, resp.StatusCode, body)
		}
	}
}

func post(t *testing.T, url string, header map[string]string) int {
	req, _ := http.NewRequest(http.MethodPost, url, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" && resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("report answer Cache-Control = %q", cc)
	}
	return resp.StatusCode
}

// A visitor can report a stored torrent by infohash with a fixed reason;
// reports are rate limited and same-origin only.
func TestReport(t *testing.T) {
	srv, st, _ := setup(t)
	ctx := context.Background()
	now := time.Now()
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "Leaked Title", Size: 10, FileCount: 1, Category: "video",
		FirstSeen: now, LastSeen: now, Source: "sample"}
	st.Insert(ctx, tr)
	url := srv.URL + "/api/report?infohash=" + tr.Infohash.String()
	same := map[string]string{"Sec-Fetch-Site": "same-origin"}
	if code := post(t, url+"&reason=abuse", same); code != http.StatusNoContent {
		t.Fatalf("report = %d", code)
	}
	var n int
	st.DB().QueryRow(`SELECT count FROM reports WHERE infohash = ? AND reason = 'abuse'`, tr.Infohash[:]).Scan(&n)
	if n != 1 {
		t.Fatalf("stored count = %d", n)
	}
	for _, c := range []struct {
		url    string
		header map[string]string
		want   int
	}{
		{url + "&reason=spam", same, http.StatusBadRequest},
		{srv.URL + "/api/report?infohash=zz&reason=abuse", same, http.StatusBadRequest},
		{srv.URL + "/api/report?infohash=" + krpc.RandomID().String() + "&reason=abuse", same, http.StatusNotFound},
		{url + "&reason=abuse", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
	} {
		if code := post(t, c.url, c.header); code != c.want {
			t.Errorf("POST %s = %d, want %d", c.url, code, c.want)
		}
	}
	if resp, _ := get(t, url+"&reason=abuse"); resp.StatusCode < 400 {
		t.Errorf("GET report = %d, want an error", resp.StatusCode)
	}
	limited := false
	for i := 0; i < reportsPerMinute+1; i++ {
		if post(t, url+"&reason=adult", nil) == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Fatal("reports are not rate limited")
	}
}
