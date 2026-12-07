package api

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/agg"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

func doGet(h http.Handler, path string) (*httptest.ResponseRecorder, []byte) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w, w.Body.Bytes()
}

func TestDynamicOGAndWireEndpoints(t *testing.T) {
	st := openStore(t)
	hub := NewHub(10)
	a := agg.New(agg.DefaultConfig(), events.NewBus(16), geoStub{}, st, hub, nil)
	now := time.Now()
	a.Apply(events.Event{
		Kind: events.ResponseReceived, At: now,
		NodeID: krpc.RandomID(), Addr: netip.MustParseAddrPort("203.0.113.5:6881"),
		Client: "LT\x02\x00", Latency: 42 * time.Millisecond, BEP51: true,
	})
	a.Apply(events.Event{
		Kind: events.QueryReceived, At: now,
		NodeID: krpc.RandomID(), Addr: netip.MustParseAddrPort("203.0.113.6:6881"),
		Method: "find_node", Client: "UT\x03\x05",
	})
	a.Tick(now)

	srv := New(Config{}, st, a, hub, staticFS).Handler()

	// /og.png returns a valid 1200x630 PNG.
	resp, body := doGet(srv, "/og.png")
	if resp.Code != http.StatusOK || resp.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("/og.png = %d %q", resp.Code, resp.Header().Get("Content-Type"))
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width != ogWidth || cfg.Height != ogHeight {
		t.Fatalf("png decode = %+v, err = %v", cfg, err)
	}

	// /og.svg returns a valid SVG summary card.
	resp, svgBody := doGet(srv, "/og.svg")
	if resp.Code != http.StatusOK || !strings.Contains(resp.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("/og.svg = %d %q", resp.Code, resp.Header().Get("Content-Type"))
	}
	if !strings.Contains(string(svgBody), "Estudely DHT Tracker") || !strings.Contains(string(svgBody), "<svg") {
		t.Fatalf("/og.svg body unexpected: %.200s", svgBody)
	}

	// /api/wire lists recent anonymised wire frames and rejects bad filters.
	resp, wireBody := doGet(srv, "/api/wire?method=find_node&limit=10")
	if resp.Code != http.StatusOK {
		t.Fatalf("/api/wire = %d: %s", resp.Code, wireBody)
	}
	var wl wire.WireLog
	if err := json.Unmarshal(wireBody, &wl); err != nil {
		t.Fatal(err)
	}
	if len(wl.Frames) != 1 || wl.Frames[0].Method != "find_node" || !strings.Contains(wl.Frames[0].Bencode, "find_node") {
		t.Fatalf("unexpected wire frames = %+v", wl.Frames)
	}
	resp, _ = doGet(srv, "/api/wire?method=bogus")
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("bad method filter = %d, want 400", resp.Code)
	}

	// Concurrent /og.png and /og.svg requests coalesce and return identical bytes.
	const n = 12
	var wg sync.WaitGroup
	pngBodies := make([][]byte, n)
	svgBodies := make([][]byte, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r1, b1 := doGet(srv, "/og.png")
			if r1.Code != http.StatusOK {
				t.Errorf("concurrent /og.png = %d", r1.Code)
			}
			pngBodies[idx] = b1
			r2, b2 := doGet(srv, "/og.svg")
			if r2.Code != http.StatusOK {
				t.Errorf("concurrent /og.svg = %d", r2.Code)
			}
			svgBodies[idx] = b2
		}(i)
	}
	wg.Wait()
	for i := 1; i < n; i++ {
		if !bytes.Equal(pngBodies[0], pngBodies[i]) {
			t.Fatalf("concurrent /og.png bodies differed at %d", i)
		}
		if !bytes.Equal(svgBodies[0], svgBodies[i]) {
			t.Fatalf("concurrent /og.svg bodies differed at %d", i)
		}
	}
}
