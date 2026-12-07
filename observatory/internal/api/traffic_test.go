package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/amanverasia/dht-tracker/observatory/internal/traffic"
)

func TestTrafficGroups(t *testing.T) {
	for path, want := range map[string]string{
		"/": groupPage, "/ws": groupWS, "/live": groupStream, "/api/live": groupLivePoll,
		"/api/search": groupSearch, "/search/ubuntu": groupSearch, "/api/countries": groupAPI,
		"/feeds/recent.xml": groupFeeds, "/og.png": groupCards, "/metrics.txt": groupMetrics,
		"/healthz": groupHealth, "/admin/reports": groupAdmin, "/top": groupTerminal,
		"/country/DE": groupTerminal, "/assets/index-abc.js": groupStatic, "/favicon.svg": groupStatic,
		"/wp-login.php/x": groupOther,
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("User-Agent", "Mozilla/5.0")
		if got, _ := trafficGroup(r); got != want {
			t.Errorf("%s = %s, want %s", path, got, want)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("User-Agent", "curl/8.7.1")
	if got, _ := trafficGroup(r); got != groupTerminal {
		t.Errorf("curl / = %s, want terminal", got)
	}
}

func TestVisitorCountryTrustsOnlyTunnel(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("CF-IPCountry", "in")
	r.RemoteAddr = "198.51.100.1:5000"
	if got := visitorCountry(r); got != "" {
		t.Fatalf("country trusted from a non-loopback peer: %q", got)
	}
	r.RemoteAddr = "127.0.0.1:5000"
	if got := visitorCountry(r); got != "IN" {
		t.Fatalf("country = %q, want IN", got)
	}
	for _, bad := range []string{"XX", "I", "IND", "<b", ""} {
		r.Header.Set("CF-IPCountry", bad)
		if got := visitorCountry(r); got != "" {
			t.Errorf("CF-IPCountry %q -> %q", bad, got)
		}
	}
}

func TestTrafficEndToEnd(t *testing.T) {
	st := openStore(t)
	ta := newTestAccess(t)
	s := ta.server(t, Config{SearchPerMinute: 100, APIPerMinute: 3}, st, liveStub{}, NewHub(2))
	logDir := filepath.Join(t.TempDir(), "access")
	lc := traffic.DefaultLogConfig(logDir)
	rec := s.EnableTraffic(st, &lc)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); rec.Run(ctx) }()
	h := s.Handler()

	do := func(method, target, ip string, token string, form url.Values) *httptest.ResponseRecorder {
		var body *strings.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		} else {
			body = strings.NewReader("")
		}
		r := httptest.NewRequest(method, "https://dht-tracker.esdy.cc"+target, body)
		r.RemoteAddr = "127.0.0.1:5555" // the tunnel connector
		r.Header.Set("CF-Connecting-IP", ip)
		r.Header.Set("CF-IPCountry", "IN")
		r.Header.Set("User-Agent", "Mozilla/5.0 Chrome/140")
		if token != "" {
			r.Header.Set(accessHeader, token)
		}
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", "https://dht-tracker.esdy.cc")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	do(http.MethodGet, "/", "203.0.113.50", "", nil)
	do(http.MethodGet, "/api/search?q=very-secret-term", "203.0.113.50", "", nil)
	do(http.MethodPost, "/api/report?infohash=0123456789abcdef0123456789abcdef01234567&reason=abuse", "203.0.113.51", "", nil)
	limited := 0
	for i := 0; i < 6; i++ { // APIPerMinute is 3: some are refused before routing
		if do(http.MethodGet, "/api/countries", "203.0.113.52", "", nil).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("expected rate-limited requests")
	}
	// The public series API must not serve traffic keys.
	if w := do(http.MethodGet, "/api/series?metric=c:req&range=1h", "203.0.113.53", "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("/api/series served a traffic key: %d", w.Code)
	}

	token := ta.token(nil)
	rec.Flush(context.Background())
	page := do(http.MethodGet, "/admin/traffic", "203.0.113.60", token, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("/admin/traffic = %d %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{"Traffic</h2>", "unique visitors today", "search", "IN"} {
		if !strings.Contains(body, want) {
			t.Errorf("/admin/traffic missing %q", want)
		}
	}
	if strings.Contains(body, "203.0.113.") {
		t.Fatal("/admin/traffic shows a visitor address")
	}
	if strings.Contains(body, "very-secret-term") {
		t.Fatal("/admin/traffic shows a search term")
	}
	// Without an Access token: refused, no data.
	if w := do(http.MethodGet, "/admin/traffic", "203.0.113.61", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("anonymous /admin/traffic = %d", w.Code)
	}

	cancel()
	<-stopped
	raw, err := os.ReadFile(filepath.Join(logDir, time.Now().UTC().Format(time.DateOnly)+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(raw)
	for _, leak := range []string{"very-secret-term", "0123456789abcdef", "reason=", "q=", "x"} {
		if strings.Contains(log, leak) {
			t.Fatalf("access log contains %q:\n%s", leak, log)
		}
	}
	for _, want := range []string{`"ip":"203.0.113.50"`, `"route":"GET /api/search"`, `"route":"POST /api/report"`,
		`"route":"-"`, `"status":429`, `"cc":"IN"`, `"route":"GET /admin/traffic"`} {
		if !strings.Contains(log, want) {
			t.Errorf("access log missing %s", want)
		}
	}
	// Each line is attributed to the tunnel's CF-Connecting-IP, never the loopback peer.
	if strings.Contains(log, `"ip":"127.0.0.1"`) {
		t.Fatal("access log recorded the tunnel peer instead of the visitor")
	}
}

// The live WebSocket still upgrades and streams with the recorder installed.
func TestTrafficKeepsWebSocketWorking(t *testing.T) {
	st := openStore(t)
	s := New(Config{}, st, liveStub{}, NewHub(4), staticFS)
	rec := s.EnableTraffic(st, nil)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatalf("dial /ws through traffic middleware: %v", err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatalf("first frame: %v", err)
	}
	if n := s.trafficGauges()["ws"]; n != 1 {
		t.Fatalf("ws gauge = %v, want 1", n)
	}
	c.CloseNow()
	rec.Flush(context.Background())
	rows, err := st.ReadTraffic(context.Background(), "traffic_minutes", 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.Key == "c:req:ws:1xx" && r.Value == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("ws upgrade not counted: %+v", rows)
	}
}
