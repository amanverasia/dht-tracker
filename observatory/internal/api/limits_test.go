package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

func newTestServer(t *testing.T, hubMax int) (*httptest.Server, *Hub) {
	st, err := store.Open(filepath.Join(t.TempDir(), "limits.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hub := NewHub(hubMax)
	srv := httptest.NewServer(New(Config{SearchPerMinute: 3}, st, liveStub{}, hub, staticFS).Handler())
	t.Cleanup(srv.Close)
	return srv, hub
}

func dialAs(ctx context.Context, wsURL, ip string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	h.Set("CF-Connecting-IP", ip)
	return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: h})
}

func TestVisitorKeyCollapsesIPv6To64(t *testing.T) {
	key := func(ip string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "127.0.0.1:1"
		r.Header.Set("CF-Connecting-IP", ip)
		return visitorKey(r)
	}
	if key("2001:db8:1:2::1") != key("2001:db8:1:2:ffff:ffff:ffff:ffff") {
		t.Fatal("two addresses in one /64 got different keys")
	}
	if key("2001:db8:1:2::1") == key("2001:db8:1:3::1") {
		t.Fatal("different /64s share a key")
	}
	if key("203.0.113.1") == key("203.0.113.2") {
		t.Fatal("distinct IPv4 addresses share a key")
	}
}

// One visitor (an IP, or an IPv6 /64) may hold at most wsPerVisitor sockets,
// so it cannot fill the global cap and lock everyone else out.
func TestWebSocketPerVisitorCap(t *testing.T) {
	srv, _ := newTestServer(t, 100)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	for i := 0; i < wsPerVisitor; i++ {
		c, _, err := dialAs(ctx, wsURL, fmt.Sprintf("2001:db8:5:6::%x", i+1))
		if err != nil {
			t.Fatalf("connection %d: %v", i+1, err)
		}
		defer c.CloseNow()
		if _, _, err := c.Read(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, resp, err := dialAs(ctx, wsURL, "2001:db8:5:6::ff"); err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("connection over the per-visitor cap from the same /64: err=%v", err)
	}
	c, _, err := dialAs(ctx, wsURL, "198.51.100.7")
	if err != nil {
		t.Fatalf("another visitor was refused: %v", err)
	}
	c.CloseNow()
}

func TestWebSocketReconnectRateLimited(t *testing.T) {
	srv, hub := newTestServer(t, 100)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	limited := false
	for i := 0; i < 30 && !limited; i++ {
		c, resp, err := dialAs(ctx, wsURL, "203.0.113.50")
		if err != nil {
			if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
				limited = true
				break
			}
			t.Fatal(err)
		}
		c.Read(ctx)
		c.Close(websocket.StatusNormalClosure, "")
		// Wait until the server has released the slot, so only the connect
		// rate, never the concurrent-socket cap, can refuse the next dial.
		for hub.visitorCount("203.0.113.50") != 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !limited {
		t.Fatal("30 rapid reconnects from one IP were never rate-limited")
	}
}

func getAs(t *testing.T, url, ip string) *http.Response {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("CF-Connecting-IP", ip)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// Every /api/* route is rate-limited per visitor, so varying the query
// string to miss the edge cache cannot hammer the origin (#40).
func TestAPIRateLimitAllRoutes(t *testing.T) {
	srv, _ := newTestServer(t, 10)
	for _, route := range []string{"/api/distributions?at=%d", "/api/torrents/recent?limit=%d", "/api/series/batch?metric=responses&range=1h&limit=%d"} {
		limited := false // rejected requests count too
		ip := "203.0.113." + strconv.Itoa(len(route))
		for i := 1; i <= 300 && !limited; i++ {
			resp := getAs(t, srv.URL+fmt.Sprintf(route, i), ip)
			if resp.StatusCode == http.StatusTooManyRequests {
				limited = true
				if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Retry-After") == "" {
					t.Errorf("%s: 429 without no-store and Retry-After", route)
				}
			}
		}
		if !limited {
			t.Errorf("%s: 300 unique requests never got 429", route)
		}
	}
	// /healthz is not an API route.
	for i := 0; i < 200; i++ {
		if resp := getAs(t, srv.URL+"/healthz", "203.0.113.200"); resp.StatusCode != 200 {
			t.Fatalf("/healthz limited: %d", resp.StatusCode)
		}
	}
}

func TestAPIRateLimitSharesIPv6Slash64(t *testing.T) {
	srv, _ := newTestServer(t, 10)
	limited := false
	for i := 1; i <= 300 && !limited; i++ {
		ip := fmt.Sprintf("2001:db8:aa:bb::%x", i) // a fresh address within one /64 every time
		limited = getAs(t, srv.URL+"/api/torrents/top", ip).StatusCode == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("rotating addresses within one /64 escaped the limit")
	}
}

func TestUnknownQueryParametersRejected(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{
		"/api/live?x=1", "/api/series?metric=responses&cb=1", "/api/series/batch?metric=responses&foo=",
		"/api/distributions?at=1&junk=2", "/api/torrents/recent?limt=5", "/api/torrents/top?category=video",
		"/api/torrent/" + strings.Repeat("a", 40) + "?x=1", "/api/search?q=a&page=2",
	} {
		resp, body := get(t, srv.URL+p)
		if resp.StatusCode != 400 {
			t.Errorf("%s: status %d body %.80s, want 400", p, resp.StatusCode, body)
		}
	}
	for _, p := range []string{"/api/live?lite=1", "/api/series?metric=responses&range=1h", "/api/torrents/recent?limit=5&category=video",
		"/api/torrents/top?limit=3", "/api/search?q=a&limit=5&category=video", "/api/distributions?at=1"} {
		if resp, body := get(t, srv.URL+p); resp.StatusCode != 200 {
			t.Errorf("%s: status %d body %.80s, want 200", p, resp.StatusCode, body)
		}
	}
}

func TestClampAt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for in, want := range map[int64]int64{
		1:                               now.Add(-48 * time.Hour).Unix(),
		99_999_999_999_999:              now.Unix(),
		now.Unix() - 3600:               now.Unix() - 3600,
		now.Add(-49 * time.Hour).Unix(): now.Add(-48 * time.Hour).Unix(),
	} {
		if got := clampAt(in, now).Unix(); got != want {
			t.Errorf("clampAt(%d) = %d, want %d", in, got, want)
		}
	}
}
