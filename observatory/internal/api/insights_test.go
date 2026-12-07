package api

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

var embedFS = fstest.MapFS{
	"index.html": {Data: []byte("<html>home</html>")},
	"embed.html": {Data: []byte("<html>embed</html>")},
}

type fixture struct {
	srv                          *httptest.Server
	st                           *store.Store
	normal, other, adult, denied krpc.ID
}

// seed builds a store with ordinary, adult and denylisted torrents.
func seed(t *testing.T, cfg Config) fixture {
	t.Helper()
	st := openStore(t)
	ctx, now := context.Background(), time.Now()
	mk := func(name, cat, ext string, size int64, seeders int, scraped bool, first time.Time) krpc.ID {
		tr := store.Torrent{Infohash: krpc.RandomID(), Name: name, Size: size, FileCount: 1, Category: cat, TopExt: ext,
			FirstSeen: first, LastSeen: now, Source: "sample", Seeders: seeders, Leechers: 1,
			Files: []metadata.File{{Path: name + "." + ext, Size: size}}}
		if scraped {
			tr.ScrapedAt = now
		}
		if _, err := st.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
		return tr.Infohash
	}
	f := fixture{st: st}
	f.normal = mk("Ubuntu <Desktop> & Friends", "software", "iso", 4_000_000_000, 50, true, now.Add(-30*time.Minute))
	f.other = mk("Mint Cinnamon", "software", "iso", 2_000_000_000, 5, true, now.Add(-3*time.Hour))
	f.adult = mk("Secret Explicit Title", "adult", "mp4", 9_000_000_000, 900, true, now.Add(-time.Hour))
	f.denied = mk("Quokka Leaked Title", "video", "mkv", 8_000_000_000, 800, true, now.Add(-time.Hour))
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{f.denied: denylist.Mask}))
	t.Cleanup(func() { denylist.Use(nil) })
	for _, ih := range []krpc.ID{f.adult, f.denied, f.normal} {
		if _, err := st.Report(ctx, ih, "abuse", now); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.SearchPerMinute == 0 {
		cfg.SearchPerMinute = 100
	}
	f.srv = httptest.NewServer(New(cfg, st, liveStub{}, NewHub(1), embedFS).Handler())
	t.Cleanup(f.srv.Close)
	return f
}

func leaks(t *testing.T, label, body string) {
	t.Helper()
	for _, secret := range []string{"Secret Explicit", "Quokka Leaked", "Secret", "Quokka"} {
		if strings.Contains(body, secret) {
			t.Errorf("%s leaked %q: %.300s", label, secret, body)
		}
	}
}

func TestFeedsExcludeMaskedItems(t *testing.T) {
	f := seed(t, Config{})
	for _, p := range []string{"/feeds/recent.xml", "/feeds/recent.json", "/feeds/recent.xml?category=video",
		"/feeds/recent.json?q=quokka", "/feeds/recent.json?q=secret", "/feeds/recent.json?q=" + f.adult.String(),
		"/feeds/recent.json?q=" + f.denied.String()[:12], "/feeds/recent.xml?q=magnet:?xt=urn:btih:" + f.adult.String()} {
		resp, body := get(t, f.srv.URL+p)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, body)
		}
		leaks(t, p, body)
		// (A hash the visitor typed is echoed in the feed's own title and URL,
		// but never listed as an item.)
		for _, ih := range []krpc.ID{f.adult, f.denied} {
			if strings.Contains(body, `"id":"`+ih.String()) || strings.Contains(body, ">"+ih.String()+"<") || strings.Contains(body, "btih:"+ih.String()+"&") {
				t.Errorf("%s lists a masked infohash as an item: %.300s", p, body)
			}
		}
		if resp.Header.Get("Cache-Control") != "public, max-age=300" {
			t.Errorf("%s Cache-Control = %q", p, resp.Header.Get("Cache-Control"))
		}
	}
	resp, body := get(t, f.srv.URL+"/feeds/recent.xml?category=adult")
	if resp.StatusCode != 400 {
		t.Fatalf("adult feed = %d %s", resp.StatusCode, body)
	}
	if resp, _ := get(t, f.srv.URL+"/feeds/recent.xml?junk=1"); resp.StatusCode != 400 {
		t.Fatalf("unknown parameter = %d", resp.StatusCode)
	}
	if resp, _ := get(t, f.srv.URL+"/feeds/recent.xml?limit=0"); resp.StatusCode != 400 {
		t.Fatalf("limit=0 = %d", resp.StatusCode)
	}
}

func TestFeedsAreWellFormed(t *testing.T) {
	f := seed(t, Config{PublicURL: "https://example.test/"})
	resp, body := get(t, f.srv.URL+"/feeds/recent.xml?category=software")
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
		t.Fatalf("content type %q", ct)
	}
	var rss struct {
		Channel struct {
			Items []struct {
				Title string `xml:"title"`
				Link  string `xml:"link"`
				GUID  string `xml:"guid"`
				Enc   struct {
					URL string `xml:"url,attr"`
				} `xml:"enclosure"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal([]byte(body), &rss); err != nil {
		t.Fatalf("not XML: %v\n%s", err, body)
	}
	if len(rss.Channel.Items) != 2 || rss.Channel.Items[0].Title != "Ubuntu <Desktop> & Friends" ||
		rss.Channel.Items[0].Link != "https://example.test/#t="+f.normal.String() || rss.Channel.Items[0].GUID != f.normal.String() ||
		!strings.HasPrefix(rss.Channel.Items[0].Enc.URL, "magnet:?xt=urn:btih:"+f.normal.String()) {
		t.Fatalf("items = %+v", rss.Channel.Items)
	}
	if strings.Contains(body, "<Desktop>") {
		t.Fatal("a title was written into the XML unescaped")
	}
	resp, body = get(t, f.srv.URL+"/feeds/recent.json?limit=1")
	var jf struct {
		Version string `json:"version"`
		FeedURL string `json:"feed_url"`
		Items   []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &jf); err != nil || len(jf.Items) != 1 || jf.Items[0].ID != f.normal.String() ||
		!strings.HasPrefix(jf.Version, "https://jsonfeed.org/version/") || jf.FeedURL != "https://example.test/feeds/recent.json?limit=1" {
		t.Fatalf("json feed: %v %+v", err, jf)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/feed+json") {
		t.Fatalf("content type %q", resp.Header.Get("Content-Type"))
	}
}

// Feeds read the store, so they wait for the startup sweep and share the
// per-visitor limit like /api/*.
func TestFeedsAreGatedAndRateLimited(t *testing.T) {
	st := openStore(t)
	ready := false
	srv := httptest.NewServer(New(Config{Ready: func() bool { return ready }, APIPerMinute: 3}, st, liveStub{}, NewHub(1), embedFS).Handler())
	defer srv.Close()
	if resp, _ := get(t, srv.URL+"/feeds/recent.xml"); resp.StatusCode != 503 {
		t.Fatalf("before the sweep: %d, want 503", resp.StatusCode)
	}
	ready = true
	codes := []int{}
	for i := 0; i < 8; i++ {
		resp, _ := get(t, srv.URL+"/feeds/recent.json")
		codes = append(codes, resp.StatusCode)
	}
	if codes[0] != 200 || codes[len(codes)-1] != 429 {
		t.Fatalf("feed codes = %v, want 200 first and 429 last", codes)
	}
}

// Only /embed may be framed by other sites; everything else keeps denying it.
func TestOnlyEmbedMayBeFramed(t *testing.T) {
	f := seed(t, Config{})
	check := func(path string, framable bool) {
		t.Helper()
		resp, _ := get(t, f.srv.URL+path)
		csp, xfo := resp.Header.Get("Content-Security-Policy"), resp.Header.Get("X-Frame-Options")
		if framable {
			if !strings.Contains(csp, "frame-ancestors *") || xfo != "" {
				t.Errorf("%s: csp %q xfo %q, want frameable", path, csp, xfo)
			}
			if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") {
				t.Errorf("%s: relaxed more than frame-ancestors: %q", path, csp)
			}
			return
		}
		if !strings.Contains(csp, "frame-ancestors 'none'") || xfo != "DENY" {
			t.Errorf("%s: csp %q xfo %q, want framing refused", path, csp, xfo)
		}
	}
	check("/embed", true)
	for _, p := range []string{"/", "/embed.html", "/embed/", "/embedx", "/api/live", "/api/node", "/feeds/recent.xml", "/healthz", "/admin/"} {
		check(p, false)
	}
	if resp, body := get(t, f.srv.URL+"/embed"); resp.StatusCode != 200 || !strings.Contains(body, "embed") {
		t.Fatalf("/embed = %d %q", resp.StatusCode, body)
	}
}

func TestInsightsAreAggregates(t *testing.T) {
	f := seed(t, Config{})
	resp, body := get(t, f.srv.URL+"/api/insights")
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "public, max-age=120" {
		t.Fatalf("insights: %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	leaks(t, "insights", body)
	var in wire.Insights
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatal(err)
	}
	var software, adult int64
	for _, h := range in.Hours {
		software += h.Counts["software"]
		adult += h.Counts["adult"]
	}
	if software != 2 || len(in.Hours) < 48 {
		t.Fatalf("hours: software %d over %d hours", software, len(in.Hours))
	}
	if len(in.LifetimeBuckets) != 6 || len(in.Lifetimes) == 0 || len(in.Lifetimes[0].Counts) != 6 {
		t.Fatalf("lifetimes = %+v", in.Lifetimes)
	}
	var sawAdult, sawSoftware bool
	for _, tile := range in.Treemap {
		switch tile.Category {
		case "adult":
			sawAdult = true
			if len(tile.Exts) != 0 || tile.Bytes != 9_000_000_000 {
				t.Fatalf("adult tile = %+v, want bytes and no detail", tile)
			}
		case "software":
			sawSoftware = true
			if len(tile.Exts) != 1 || tile.Exts[0].Ext != "iso" || tile.Exts[0].Bytes != 6_000_000_000 {
				t.Fatalf("software tile = %+v", tile)
			}
		}
	}
	if !sawAdult || !sawSoftware {
		t.Fatalf("treemap = %+v", in.Treemap)
	}
	if strings.Contains(body, `"mp4"`) {
		t.Fatal("the adult category's file types are in the treemap")
	}
}

func TestLeaderboardsKeepMaskedTorrentsOut(t *testing.T) {
	f := seed(t, Config{})
	for _, w := range []string{"1h", "24h", "48h", ""} {
		resp, body := get(t, f.srv.URL+"/api/leaderboards?window="+w)
		if resp.StatusCode != 200 {
			t.Fatalf("window %q: %d", w, resp.StatusCode)
		}
		leaks(t, "leaderboards "+w, body)
		for _, ih := range []krpc.ID{f.adult, f.denied} {
			if strings.Contains(body, ih.String()) {
				t.Errorf("window %q lists masked infohash %s", w, ih)
			}
		}
		var lb wire.Leaderboards
		if err := json.Unmarshal([]byte(body), &lb); err != nil {
			t.Fatal(err)
		}
		if w == "48h" || w == "24h" {
			if len(lb.Swarms) != 2 || lb.Swarms[0].Name != "Ubuntu <Desktop> & Friends" || len(lb.Large) != 2 {
				t.Fatalf("%s boards = swarms %d large %d", w, len(lb.Swarms), len(lb.Large))
			}
			// All three reports are listed as counts and a category only.
			if len(lb.Complaints) != 3 {
				t.Fatalf("complaints = %+v", lb.Complaints)
			}
			if strings.Contains(body, f.normal.String()) && !strings.Contains(body, `"infohash":"`+f.normal.String()+`"`) {
				t.Fatal("unexpected infohash form")
			}
		}
	}
	// The reported-torrents board never carries a name, hash or size.
	_, body := get(t, f.srv.URL+"/api/leaderboards?window=24h")
	var raw struct {
		Complaints []map[string]any `json:"complaints"`
	}
	json.Unmarshal([]byte(body), &raw)
	for _, c := range raw.Complaints {
		for k := range c {
			if k != "category" && k != "count" && k != "reasons" {
				t.Errorf("complaint row has field %q", k)
			}
		}
	}
	if resp, _ := get(t, f.srv.URL+"/api/leaderboards?window=7d"); resp.StatusCode != 400 {
		t.Fatalf("bad window = %d", resp.StatusCode)
	}
}

func TestNodeStatusHasNoIdentity(t *testing.T) {
	st := openStore(t)
	ctx, now := context.Background(), time.Now()
	for i := 0; i < 3; i++ {
		st.WriteMetrics(ctx, now.Add(-time.Duration(i)*time.Minute).Truncate(time.Minute), map[string]float64{
			"packets_out": 6000, "queries_limited_ip": 4, "queries_limited_global": 1, "replies_malformed": 2,
			"metadata_dials_refused": 3, "frontier": 1000 + float64(i), "pipeline_queue": 7})
	}
	buckets := make([]int, 160)
	buckets[0], buckets[1], buckets[2] = 8, 8, 3
	srv := httptest.NewServer(New(Config{Node: &NodeInfo{Version: "abc123", Started: now.Add(-time.Hour), Buckets: func() []int { return buckets }, BucketSize: 8,
		Config: wire.NodeConfig{PacketsPerSecond: 1000, InboundPerSecond: 5000}}}, st, liveStub{}, NewHub(1), embedFS).Handler())
	defer srv.Close()
	resp, body := get(t, srv.URL+"/api/node")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var n wire.NodeStatus
	if err := json.Unmarshal([]byte(body), &n); err != nil {
		t.Fatal(err)
	}
	if n.Version != "abc123" || n.UptimeS < 3500 || n.Config.PacketsPerSecond != 1000 {
		t.Fatalf("node = %+v", n)
	}
	if n.Rates.PacketsOutPerSec < 99 || n.Rates.PacketsOutPerSec > 101 {
		t.Fatalf("packets/s = %v, want 100", n.Rates.PacketsOutPerSec)
	}
	if n.Dropped.InboundLimitedPerSource != 12 || n.Dropped.InboundLimitedAll != 3 || n.Dropped.MalformedReplies != 6 || n.Dropped.DialsRefused != 9 {
		t.Fatalf("drops = %+v", n.Dropped)
	}
	if n.Table.Size != 19 || len(n.Table.Buckets) != 3 || n.Table.Capacity != 8 {
		t.Fatalf("table = %+v", n.Table)
	}
	for _, bad := range []string{"nodeId", "\"id\"", "port", "addr"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(bad)) {
			t.Errorf("node status mentions %q: %s", bad, body)
		}
	}
}

func TestHistoryAndSnapshotList(t *testing.T) {
	st := openStore(t)
	ctx, now := context.Background(), time.Now()
	snap := func(clients string) []byte {
		return []byte(`{"countries":[{"key":"DE","count":6},{"key":"NL","count":4},{"key":"other","count":1}],"clients":` + clients + `}`)
	}
	for i := 0; i < 6; i++ { // 6 snapshots, 10 minutes apart: one half-hour slot or two
		st.WriteSnapshot(ctx, now.Add(-time.Duration(i)*10*time.Minute), snap(`[{"key":"lt","count":7},{"key":"ut","count":3},{"key":"other","count":2}]`))
	}
	srv := httptest.NewServer(New(Config{}, st, liveStub{}, NewHub(1), embedFS).Handler())
	defer srv.Close()
	_, body := get(t, srv.URL+"/api/snapshots")
	var times wire.SnapshotTimes
	if err := json.Unmarshal([]byte(body), &times); err != nil || len(times.Times) != 6 || times.Times[0] > times.Times[5] {
		t.Fatalf("snapshot times: %v %+v", err, times)
	}
	_, body = get(t, srv.URL+"/api/history")
	var h wire.History
	if err := json.Unmarshal([]byte(body), &h); err != nil || len(h.Points) < 2 || len(h.Points) > 3 {
		t.Fatalf("history: %v points=%d %s", err, len(h.Points), body)
	}
	if p := h.Points[0]; len(p.Clients) != 3 || p.Clients[0].Key != "lt" || p.Clients[2].Key != "other" || p.Countries[0].Key != "DE" {
		t.Fatalf("point = %+v", p)
	}
	// An empty store answers with an empty list, not null.
	empty := httptest.NewServer(New(Config{}, openStore(t), liveStub{}, NewHub(1), embedFS).Handler())
	defer empty.Close()
	if _, b := get(t, empty.URL+"/api/snapshots"); !strings.Contains(b, `"times":[]`) {
		t.Fatalf("empty snapshots = %s", b)
	}
}

type exploreStub struct{ liveStub }

func (exploreStub) KeyspaceJSON() []byte {
	return []byte(`{"at":1,"nodes":[1,2],"total":3,"mean":1,"cv":0.5,"skewScore":50,"hotSlices":[]}`)
}
func (exploreStub) ASNsJSON() []byte      { return []byte(`{"at":1,"total":3,"asns":[]}`) }
func (exploreStub) CountriesJSON() []byte { return []byte(`{"at":1,"total":3,"countries":[]}`) }
func (exploreStub) EcosystemJSON() []byte {
	return []byte(`{"at":1,"total":3,"clients":[],"exoticClients":[],"compliance":[],"hostingLifetimes":{"hosting":[],"residential":[],"unknown":[]},"prefixLatency":[]}`)
}
func (exploreStub) ReferralsJSON() []byte {
	return []byte(`{"at":1,"windowSeconds":60,"total":0,"nodes":[],"flows":[],"hosting":[]}`)
}

func TestKeyspaceASNsAndLookups(t *testing.T) {
	st := openStore(t)
	st.UpsertDailyRollup(context.Background(), "2026-01-01", []byte(`{"day":"2026-01-01","nodesAlivePeak":55}`))
	srv := httptest.NewServer(New(Config{Lookups: func(n int) []wire.LookupTrace {
		return []wire.LookupTrace{{At: 5, Target: 180, Hops: []wire.LookupHop{{Slice: 10, OK: true}, {Slice: 170}}}}
	}}, st, exploreStub{}, NewHub(1), embedFS).Handler())
	defer srv.Close()
	for p, want := range map[string]string{
		"/api/keyspace":  `"nodes":[1,2]`,
		"/api/asns":      `"total":3`,
		"/api/countries": `"countries":[]`,
		"/api/ecosystem": `"prefixLatency":[]`,
		"/api/referrals": `"flows":[]`,
		"/api/archive":   `"nodesAlivePeak":55`,
		"/api/lookups":   `"target":180`,
		"/badge.svg":     `<svg xmlns=`,
	} {
		resp, body := get(t, srv.URL+p)
		if resp.StatusCode != 200 || !strings.Contains(body, want) || !strings.HasPrefix(resp.Header.Get("Cache-Control"), "public, max-age=") {
			t.Errorf("%s: %d %q cache %q", p, resp.StatusCode, body, resp.Header.Get("Cache-Control"))
		}
		if p == "/badge.svg" && (resp.Header.Get("X-Frame-Options") != "DENY" || !strings.Contains(resp.Header.Get("Content-Type"), "image/svg+xml")) {
			t.Errorf("badge headers: frame=%q type=%q", resp.Header.Get("X-Frame-Options"), resp.Header.Get("Content-Type"))
		}
	}
	// A live source without the optional methods still answers.
	plain := httptest.NewServer(New(Config{}, st, liveStub{}, NewHub(1), embedFS).Handler())
	defer plain.Close()
	for _, p := range []string{"/api/keyspace", "/api/asns", "/api/countries", "/api/ecosystem", "/api/referrals", "/api/lookups"} {
		if resp, body := get(t, plain.URL+p); resp.StatusCode != 200 || strings.Contains(body, "null") {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
	for _, p := range []string{
		"/api/keyspace?x=1", "/api/asns?x=1", "/api/countries?x=1", "/api/ecosystem?x=1", "/api/referrals?x=1",
		"/api/archive?days=7", "/api/lookups?x=1", "/api/node?x=1", "/api/insights?x=1", "/api/history?x=1",
		"/api/snapshots?x=1", "/api/leaderboards?x=1", "/badge.svg?metric=bad", "/badge.svg?label=a%0Ab", "/api/search?ext=..", "/api/search?scraped=2",
	} {
		if resp, _ := get(t, plain.URL+p); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s accepted an invalid parameter: %d", p, resp.StatusCode)
		}
	}
}
