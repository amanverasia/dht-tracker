package traffic

import (
	"bufio"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

func TestHLLAccuracy(t *testing.T) {
	h := newHLL(uniqueSketchP)
	const n = 100_000
	for i := 0; i < n; i++ {
		h.add(splitmix(uint64(i))) // spread bits as maphash would
	}
	for i := 0; i < n; i++ { // duplicates change nothing
		h.add(splitmix(uint64(i)))
	}
	if est := h.estimate(); math.Abs(est-n)/n > 0.03 {
		t.Fatalf("estimate %v for %d distinct", est, n)
	}
	small := newHLL(countrySketchP)
	for i := 0; i < 40; i++ {
		small.add(splitmix(uint64(i)))
	}
	if est := small.estimate(); math.Abs(est-40) > 2 {
		t.Fatalf("small estimate %v for 40", est)
	}
}

func splitmix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

type memStore struct {
	mu   sync.Mutex
	rows map[store.TrafficTable]map[string]map[string]float64
}

func (m *memStore) WriteTraffic(_ context.Context, t store.TrafficTable, b any, vals map[string]float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = map[store.TrafficTable]map[string]map[string]float64{}
	}
	if m.rows[t] == nil {
		m.rows[t] = map[string]map[string]float64{}
	}
	key := strings.TrimSpace(strings.Trim(jsonOf(b), `"`))
	if m.rows[t][key] == nil {
		m.rows[t][key] = map[string]float64{}
	}
	for k, v := range vals {
		switch k[:2] {
		case "u:":
			m.rows[t][key][k] = v
		case "g:":
			m.rows[t][key][k] = max(m.rows[t][key][k], v)
		default:
			m.rows[t][key][k] += v
		}
	}
	return nil
}
func (m *memStore) ReadTraffic(context.Context, store.TrafficTable, any) ([]store.TrafficRow, error) {
	return nil, nil
}
func (m *memStore) PruneTraffic(context.Context, time.Time) error { return nil }

func (m *memStore) sum(t store.TrafficTable, key string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s float64
	for _, vals := range m.rows[t] {
		s += vals[key]
	}
	return s
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func testRecorder(t *testing.T, st Store, logDir string) *Recorder {
	t.Helper()
	cfg := Config{
		Store:     st,
		PageGroup: "page",
		Group: func(r *http.Request) (string, bool) {
			switch {
			case r.URL.Path == "/ws":
				return "ws", true
			case r.URL.Path == "/":
				return "page", false
			case strings.HasPrefix(r.URL.Path, "/api/"):
				return "api", false
			}
			return "other", false
		},
		ClientIP: func(r *http.Request) string { return r.Header.Get("X-Test-IP") },
		Country:  func(r *http.Request) string { return r.Header.Get("X-Test-CC") },
		IsCLI:    func(r *http.Request) bool { return strings.HasPrefix(r.UserAgent(), "curl/") },
		Gauges:   func() map[string]float64 { return map[string]float64{"ws": 3} },
	}
	if logDir != "" {
		lc := DefaultLogConfig(logDir)
		cfg.Log = &lc
	}
	return New(cfg)
}

func TestMiddlewareAggregatesAndUniques(t *testing.T) {
	st := &memStore{}
	rec := testRecorder(t, st, "")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("page")) })
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "slow down", http.StatusTooManyRequests) })
	h := rec.Middleware(mux)
	do := func(path, ip, ua, cc, ref string) {
		r := httptest.NewRequest(http.MethodGet, "https://dht-tracker.esdy.cc"+path, nil)
		r.Header.Set("X-Test-IP", ip)
		r.Header.Set("User-Agent", ua)
		r.Header.Set("X-Test-CC", cc)
		if ref != "" {
			r.Header.Set("Referer", ref)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	const chrome = "Mozilla/5.0 Chrome/140"
	for i := 0; i < 3; i++ { // one visitor, three loads
		do("/", "198.51.100.1", chrome, "IN", "https://t.co/abc")
	}
	do("/", "198.51.100.2", chrome, "US", "https://www.google.com/search?q=secret")
	do("/", "198.51.100.3", chrome, "IN", "https://dht-tracker.esdy.cc/#stats") // own site: not a referrer
	do("/", "198.51.100.4", "curl/8.7", "IN", "")                       // CLI: not a page view
	do("/", "198.51.100.5", "Twitterbot/1.0", "", "")                   // bot: not a page view
	do("/api/search?q=secret", "198.51.100.1", chrome, "IN", "")
	rec.sampleGauges()
	rec.Flush(context.Background())

	type want struct {
		t store.TrafficTable
		v float64
	}
	checks := map[string]want{
		"c:req":            {store.TrafficMinutes, 8},
		"c:page":           {store.TrafficDaily, 5},
		"c:req:api:429":    {store.TrafficMinutes, 1},
		"c:429":            {store.TrafficDaily, 1},
		"c:client:cli":     {store.TrafficHours, 1},
		"c:client:bot":     {store.TrafficHours, 1},
		"c:page_cc:IN":     {store.TrafficHours, 4},
		"c:ref:t.co":       {store.TrafficHours, 3},
		"c:ref:google.com": {store.TrafficHours, 1},
		"u:all":            {store.TrafficDaily, 3},
		"u:cc:IN":          {store.TrafficDaily, 2},
		"g:ws":             {store.TrafficMinutes, 3},
	}
	for key, c := range checks {
		if got := st.sum(c.t, key); got != c.v {
			t.Errorf("%s = %v, want %v", key, got, c.v)
		}
	}
	if got := st.sum(store.TrafficHours, "c:ref:dht-tracker.esdy.cc"); got != 0 {
		t.Errorf("own host counted as referrer")
	}
	// Nothing stored mentions a path, query or address.
	for _, tbl := range st.rows {
		for _, vals := range tbl {
			for k := range vals {
				if strings.Contains(k, "secret") || strings.Contains(k, "198.51.100") || strings.Contains(k, "/") {
					t.Fatalf("aggregate key leaks request data: %q", k)
				}
			}
		}
	}
}

func TestReferrerHostsCapped(t *testing.T) {
	st := &memStore{}
	rec := testRecorder(t, st, "")
	h := rec.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for i := 0; i < maxRefHostsPerHour+20; i++ {
		r := httptest.NewRequest(http.MethodGet, "https://dht-tracker.esdy.cc/", nil)
		r.Header.Set("User-Agent", "Mozilla/5.0")
		r.Header.Set("Referer", "https://site"+jsonOf(i)+".example/")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	rec.Flush(context.Background())
	if got := st.sum(store.TrafficHours, "c:ref:other"); got != 20 {
		t.Fatalf("overflow referrers = %v, want 20", got)
	}
}

func TestWebSocketThroughMiddleware(t *testing.T) {
	st := &memStore{}
	rec := testRecorder(t, st, "")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.Write(r.Context(), websocket.MessageText, []byte("hi"))
		time.Sleep(50 * time.Millisecond)
	})
	srv := httptest.NewServer(rec.Middleware(mux))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatalf("dial through middleware: %v", err)
	}
	if _, msg, err := c.Read(ctx); err != nil || string(msg) != "hi" {
		t.Fatalf("read = %q, %v", msg, err)
	}
	c.CloseNow()
	time.Sleep(100 * time.Millisecond)
	rec.Flush(context.Background())
	if got := st.sum(store.TrafficMinutes, "c:req:ws:1xx"); got != 1 {
		t.Fatalf("ws upgrades recorded = %v, want 1", got)
	}
	for _, tbl := range st.rows {
		for _, vals := range tbl {
			for k := range vals {
				if strings.HasPrefix(k, "h:ws:") {
					t.Fatal("long-lived request entered the latency histogram")
				}
			}
		}
	}
}

func TestStreamingFlushPassesThrough(t *testing.T) {
	rec := testRecorder(t, &memStore{}, "")
	h := rec.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("a\n"))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush through wrapper: %v", err)
		}
	}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, _ := bufio.NewReader(resp.Body).ReadString('\n')
	if line != "a\n" {
		t.Fatalf("body = %q", line)
	}
}

func TestAccessLogFieldsModesAndCaps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "access")
	rec := testRecorder(t, &memStore{}, dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rec.Run(ctx) }()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/torrent/{infohash}", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) })
	mux.HandleFunc("POST /api/report", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := rec.Middleware(mux)
	for _, target := range []struct{ method, url string }{
		{http.MethodGet, "/api/torrent/0123456789abcdef0123456789abcdef01234567?x=secret-query"},
		{http.MethodPost, "/api/report?infohash=fedcba9876543210fedcba9876543210fedcba98&reason=abuse"},
	} {
		r := httptest.NewRequest(target.method, "https://dht-tracker.esdy.cc"+target.url, nil)
		r.Header.Set("X-Test-IP", "203.0.113.7")
		r.Header.Set("User-Agent", "Mozilla/5.0 \x1b[31mred")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v, %v", st.Mode().Perm(), err)
	}
	name := filepath.Join(dir, time.Now().UTC().Format(time.DateOnly)+".jsonl")
	fst, err := os.Stat(name)
	if err != nil || fst.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, %v", fst, err)
	}
	raw, _ := os.ReadFile(name)
	body := string(raw)
	for _, leak := range []string{"0123456789abcdef", "fedcba98", "secret-query", "reason=", "\x1b"} {
		if strings.Contains(body, leak) {
			t.Fatalf("access log contains %q:\n%s", leak, body)
		}
	}
	for _, want := range []string{`"ip":"203.0.113.7"`, `"route":"GET /api/torrent/{infohash}"`, `"route":"POST /api/report"`, `"status":204`} {
		if !strings.Contains(body, want) {
			t.Fatalf("access log missing %s:\n%s", want, body)
		}
	}
}

func TestAccessLogByteCapAndPrune(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "2000-01-01.jsonl")
	os.WriteFile(old, []byte("{}\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0o600)
	l := newAccessLog(LogConfig{Dir: dir, RetainDays: 7, MaxDayBytes: 300, MaxDirBytes: 1 << 20})
	l.prune(time.Now())
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old day file not pruned")
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal("unrelated file removed")
	}
	e := Entry{Time: time.Now().UTC().Format(time.RFC3339), IP: "192.0.2.1", Method: "GET", Route: "GET /", Group: "page", Status: 200}
	for i := 0; i < 10; i++ {
		l.write(e)
	}
	l.close()
	if l.dropped.Load() == 0 {
		t.Fatal("day cap did not drop lines")
	}
	fi, _ := os.Stat(filepath.Join(dir, time.Now().UTC().Format(time.DateOnly)+".jsonl"))
	if fi.Size() > 300 {
		t.Fatalf("day file %d bytes exceeds cap", fi.Size())
	}
}
