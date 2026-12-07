package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// Words of a masked title find nothing, whether the title is adult or the
// hash is on the denylist; an ordinary title is still found.
func TestSearchHidesMaskedTitles(t *testing.T) {
	st := openStore(t)
	ctx, now := context.Background(), time.Now()
	mk := func(name, cat string) krpc.ID {
		tr := store.Torrent{Infohash: krpc.RandomID(), Name: name, Size: 1, FileCount: 1, Category: cat,
			FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: name + ".mp4", Size: 1}}}
		if _, err := st.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
		return tr.Infohash
	}
	mk("Zebrafoo explicit", "adult")
	denied := mk("Quokkabar leaked", "video")
	mk("Pangolin ordinary", "video")
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{denied: denylist.Mask}))
	t.Cleanup(func() { denylist.Use(nil) })
	srv := httptest.NewServer(New(Config{SearchPerMinute: 100}, st, liveStub{}, NewHub(1), staticFS).Handler())
	t.Cleanup(srv.Close)
	for q, want := range map[string]bool{"zebrafoo": false, "explicit": false, "quokkabar": false, "leaked": false, "pangolin": true} {
		_, body := get(t, srv.URL+"/api/search?q="+q)
		if got := strings.Contains(body, "Pangolin"); got != want {
			t.Errorf("search %q: found ordinary=%v want %v; body %.200s", q, got, want, body)
		}
		if strings.Contains(body, "Zebrafoo") || strings.Contains(body, "Quokkabar") {
			t.Errorf("search %q leaked a masked title: %.200s", q, body)
		}
	}
}

func adminHandlerFor(t *testing.T) http.Handler {
	return newTestAccess(t).server(t, Config{}, nil, nil, nil).Handler()
}

func TestAdminRedirectsWithoutSlash(t *testing.T) {
	h := adminHandlerFor(t)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://dht-tracker.esdy.cc/admin", nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/" {
		t.Fatalf("/admin: %d -> %q", w.Code, w.Header().Get("Location"))
	}
}

func TestHealthzReportsReadiness(t *testing.T) {
	st := openStore(t)
	var ready bool
	var swept time.Time
	srv := httptest.NewServer(New(Config{Ready: func() bool { return ready }, SweptAt: func() time.Time { return swept }},
		st, liveStub{}, NewHub(1), staticFS).Handler())
	t.Cleanup(srv.Close)
	decode := func(path string) (int, healthz) {
		t.Helper()
		resp, body := get(t, srv.URL+path)
		var h healthz
		if err := json.Unmarshal([]byte(body), &h); err != nil {
			t.Fatalf("%s: %v: %q", path, err, body)
		}
		return resp.StatusCode, h
	}
	if code, h := decode("/healthz"); code != 200 || !h.OK || h.Ready || h.SweepAgeSeconds != nil {
		t.Fatalf("while sweeping: %d %+v", code, h)
	}
	if code, h := decode("/healthz?ready=1"); code != 503 || h.Ready {
		t.Fatalf("?ready=1 while sweeping: %d %+v", code, h)
	}
	ready, swept = true, time.Now().Add(-90*time.Second)
	code, h := decode("/healthz?ready=1")
	if code != 200 || !h.Ready || h.SweepAgeSeconds == nil || *h.SweepAgeSeconds < 89 {
		t.Fatalf("ready: %d %+v", code, h)
	}
}

func TestVisitorKeyTrustsCFHeaderOnlyFromLoopback(t *testing.T) {
	key := func(remote string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("CF-Connecting-IP", "198.51.100.1")
		return visitorKey(r)
	}
	if got := key("127.0.0.1:4000"); got != "198.51.100.1" {
		t.Fatalf("loopback peer: %q", got)
	}
	if got := key("[::1]:4000"); got != "198.51.100.1" {
		t.Fatalf("IPv6 loopback peer: %q", got)
	}
	if got := key("203.0.113.9:4000"); got != "203.0.113.9" {
		t.Fatalf("direct peer must not choose its own key: %q", got)
	}
}

func TestReportGlobalBudget(t *testing.T) {
	st := openStore(t)
	ctx, now := context.Background(), time.Now()
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "Reported", Size: 1, FileCount: 1, Category: "video", FirstSeen: now, LastSeen: now, Source: "sample"}
	if _, err := st.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	s := New(Config{}, st, liveStub{}, NewHub(1), staticFS)
	s.reportBudget = rate.NewLimiter(rate.Every(time.Hour), 2)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	post := func(ip, reason string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/report?infohash="+tr.Infohash.String()+"&reason="+reason, nil)
		req.Header.Set("CF-Connecting-IP", ip)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	reasons := []string{"other", "abuse", "adult"}
	for i, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		want := http.StatusNoContent
		if i == 2 {
			want = http.StatusTooManyRequests
		}
		if got := post(ip, reasons[i]); got != want {
			t.Fatalf("report %d from distinct visitors: %d, want %d", i, got, want)
		}
	}
	// A repeat of an already-recorded report is accepted but not stored, so
	// it neither spends the (now empty) global budget nor bumps the count.
	if got := post("198.51.100.9", "other"); got != http.StatusNoContent {
		t.Fatalf("duplicate report: %d, want 204", got)
	}
}

func TestSearchConcurrencyCapAndTimeout(t *testing.T) {
	st := openStore(t)
	s := New(Config{SearchPerMinute: 100}, st, liveStub{}, NewHub(1), staticFS)
	s.searchTimeout = 100 * time.Millisecond
	for i := 0; i < cap(s.searchSem); i++ {
		s.searchSem <- struct{}{}
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	start := time.Now()
	resp, _ := get(t, srv.URL+"/api/search?q=anything")
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("full search slots: %d", resp.StatusCode)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("waiting for a slot ignored the timeout")
	}
	<-s.searchSem
	if resp, _ := get(t, srv.URL+"/api/search?q=anything"); resp.StatusCode != 200 {
		t.Fatalf("free slot: %d", resp.StatusCode)
	}
}

func TestDistributionsRedirectsToSnapshotTime(t *testing.T) {
	srv, st, _ := setup(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).Truncate(time.Minute)
	st.WriteSnapshot(ctx, base, []byte(`{"at":1}`))
	st.WriteSnapshot(ctx, base.Add(5*time.Minute), []byte(`{"at":2}`))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(q string) *http.Response {
		resp, err := client.Get(srv.URL + "/api/distributions" + q)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	canonical := "?at=" + url.QueryEscape(itoa(base.Add(5*time.Minute).Unix()))
	resp := do("?at=" + itoa(base.Add(7*time.Minute).Unix()))
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/api/distributions"+canonical {
		t.Fatalf("off-grid at: %d -> %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp.Header.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("redirect cache = %q", resp.Header.Get("Cache-Control"))
	}
	if resp := do(canonical); resp.StatusCode != 200 {
		t.Fatalf("canonical at: %d", resp.StatusCode)
	}
	if resp := do(""); resp.StatusCode != 200 {
		t.Fatalf("no at: %d", resp.StatusCode)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// http.Server's WriteTimeout must not cut a WebSocket: net/http clears the
// connection deadlines when the handler hijacks it.
func TestWebSocketSurvivesServerWriteTimeout(t *testing.T) {
	st := openStore(t)
	hub := NewHub(4)
	s := New(Config{}, st, liveStub{}, hub, staticFS)
	ts := httptest.NewUnstartedServer(nil)
	ts.Config = s.httpServer()
	ts.Config.WriteTimeout, ts.Config.ReadTimeout = 150*time.Millisecond, 150*time.Millisecond
	ts.Start()
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	hub.Broadcast([]byte(`{"type":"delta"}`))
	if _, b, err := conn.Read(ctx); err != nil || !strings.Contains(string(b), "delta") {
		t.Fatalf("socket died after the write timeout: %v %q", err, b)
	}
}
