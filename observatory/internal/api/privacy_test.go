package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/amanverasia/dht-tracker/observatory/internal/agg"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

type geoStub struct{}

func (geoStub) Lookup(netip.Addr) geo.Info {
	return geo.Info{CountryISO: "NL", Country: "Netherlands", City: "Amsterdam", Lat: 52.37, Lon: 4.9, ASN: 1136, ASOrg: "KPN B.V."}
}

var (
	ipv4 = regexp.MustCompile(`\b(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}\b`)
	// Two or more colon-separated hex groups, as in 2001:db8::1 or fe80::1:2.
	ipv6 = regexp.MustCompile(`(?i)\b[0-9a-f]{1,4}:[0-9a-f]{0,4}:[0-9a-f]{0,4}`)
)

func TestNoIPAddressesOrAdultTitlesLeak(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hub := NewHub(10)
	a := agg.New(agg.DefaultConfig(), events.NewBus(16), geoStub{}, st, hub, nil)
	now := time.Now()

	secretIPs := []string{"93.184.216.34", "198.51.100.7", "84.17.42.1", "2001:db8:85a3::8a2e:370:7334", "2a01:4f8:c0c:1234::1"}
	ref := krpc.RandomID()
	for i, ip := range secretIPs {
		addr := netip.MustParseAddr(ip)
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Addr: netip.AddrPortFrom(addr, 6881),
			Referrer: ref, HasReferrer: i > 0, Client: "LT\x02\x00", Latency: 50 * time.Millisecond})
		a.Apply(events.Event{Kind: events.QueryReceived, At: now, NodeID: krpc.RandomID(), Addr: netip.AddrPortFrom(addr, 51413), Method: "get_peers"})
	}
	adultIH := krpc.RandomID()
	st.Insert(ctx, store.Torrent{Infohash: adultIH, Name: "Forbidden Adult Title", Size: 1, FileCount: 1, Category: "adult",
		FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "forbidden.mp4", Size: 1}}})
	normalIH := krpc.RandomID()
	st.Insert(ctx, store.Torrent{Infohash: normalIH, Name: "Linux Mint Cinnamon", Size: 1, FileCount: 1, Category: "software",
		FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "mint.iso", Size: 1}}})
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: adultIH, Name: "Forbidden Adult Title", Category: "adult", Size: 1, Files: 1})
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: normalIH, Name: "Linux Mint Cinnamon", Category: "software", Size: 1, Files: 1})
	a.Refresh(ctx, now)
	a.FlushMinute(ctx, now)
	a.Snapshot(ctx, now)
	// Build a populated state frame (graph with geo, masked feed) before
	// /api/live and the WebSocket state frame are captured.
	a.Tick(now)

	srv := httptest.NewServer(New(Config{}, st, a, hub, staticFS).Handler())
	defer srv.Close()

	// labels[i] names the surface; only bodies[i] (the response) is scanned, so a
	// query string such as q=forbidden cannot trip the check by itself.
	var labels, bodies []string
	for _, p := range []string{
		"/api/live", "/api/series?metric=responses", "/api/series?metric=queries_received.get_peers", "/api/distributions",
		"/api/torrents/recent", "/api/torrent/" + adultIH.String(), "/api/torrent/" + normalIH.String(),
		"/api/search?q=forbidden", "/api/search?q=mint", "/api/search?ext=mp4", "/",
		"/api/insights", "/api/leaderboards?window=48h", "/api/snapshots", "/api/history", "/api/asns",
		"/api/countries", "/api/ecosystem", "/api/referrals", "/api/archive?days=30", "/api/keyspace",
		"/api/lookups", "/api/node", "/api/wire", "/badge.svg", "/og.png", "/og.svg", "/feeds/recent.xml", "/feeds/recent.json", "/feeds/recent.json?q=mint",
		"/txt?plain=1", "/help?plain=1", "/oneline?plain=1", "/oneline?format=json", "/metrics.txt",
		"/ring?plain=1", "/map?plain=1", "/country/NL?plain=1", "/as/AS1136?plain=1", "/compare/NL/NL?plain=1",
		"/hash/mint?plain=1", "/key/" + normalIH.String() + "?plain=1",
		"/top?plain=1", "/recent?plain=1", "/search/mint?plain=1", "/search/forbidden?plain=1",
		"/live?once=1&plain=1", "/seismo?once=1&plain=1", "/wire?once=1&plain=1",
	} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		labels, bodies = append(labels, p), append(bodies, string(b))
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(wctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_, state, err := c.Read(wctx)
	if err != nil {
		t.Fatal(err)
	}
	labels, bodies = append(labels, "ws state"), append(bodies, string(state))
	for hub.Count() != 1 {
		time.Sleep(10 * time.Millisecond)
	}
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: krpc.RandomID(), Addr: netip.MustParseAddrPort("93.184.216.34:1"), Referrer: ref, HasReferrer: true})
	a.Apply(events.Event{Kind: events.TorrentFetched, At: now, Infohash: adultIH, Name: "Forbidden Adult Title", Category: "adult"})
	a.Tick(now.Add(time.Second))
	_, delta, err := c.Read(wctx)
	if err != nil {
		t.Fatal(err)
	}
	labels, bodies = append(labels, "ws delta"), append(bodies, string(delta))

	if !strings.Contains(strings.Join(bodies, "\n"), "Linux Mint Cinnamon") {
		t.Fatal("sanity: normal torrent missing from responses")
	}
	for i, l := range labels {
		if l != "/api/live" && l != "ws state" {
			continue
		}
		var f wire.Frame
		if err := json.Unmarshal([]byte(bodies[i]), &f); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		// /api/live serves the lite frame, which has no graph by design.
		hasNL := l == "/api/live"
		for _, n := range f.Graph.Nodes {
			hasNL = hasNL || n.Country == "NL"
		}
		if !hasNL || len(f.Feed) != 2 || !f.Feed[1].Masked && !f.Feed[0].Masked {
			t.Fatalf("sanity: %s state frame not populated: %.300s", l, bodies[i])
		}
	}
	for i, b := range bodies {
		for _, ip := range secretIPs {
			if strings.Contains(b, ip) {
				t.Errorf("IP %s leaked in %s => %.300s", ip, labels[i], b)
			}
		}
		if m := ipv4.FindString(b); m != "" && labels[i] != "/og.png" {
			t.Errorf("IPv4-looking %q in %s => %.300s", m, labels[i], b)
		}
		// Feeds carry clock times (10:00:00), which look like IPv6 groups; PNG bytes are zlib-compressed.
		if m := ipv6.FindString(b); m != "" && !strings.HasPrefix(labels[i], "/feeds/") && labels[i] != "/og.png" {
			t.Errorf("IPv6-looking %q in %s => %.300s", m, labels[i], b)
		}
		for _, secret := range []string{"Forbidden Adult Title", "forbidden.mp4", "Forbidden", "forbidden"} {
			if strings.Contains(b, secret) {
				t.Errorf("adult title leaked (%q) in %s => %.300s", secret, labels[i], b)
			}
		}
	}
}
