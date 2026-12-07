package pipeline

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep33"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht/dhttest"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

func newTest(queue int, opts ...func(*Config)) *Pipeline {
	cfg := DefaultConfig()
	cfg.QueueSize = queue
	cfg.FailCacheSize = 100
	for _, o := range opts {
		o(&cfg)
	}
	return New(cfg, nil, nil, nil, events.NewBus(1024))
}

// noGate makes a single "sample" sighting enough to queue a hash.
func noGate(c *Config) { c.MinSightings = 1 }

func TestSightingsGate(t *testing.T) {
	p := newTest(100)
	ih := krpc.RandomID()
	nodeA, nodeB := krpc.RandomID(), krpc.RandomID()
	p.Submit(ih, "sample", nodeA)
	p.Submit(ih, "sample", nodeA) // same node again does not count
	if p.QueueLen() != 0 {
		t.Fatalf("queued after one distinct sighting: %d", p.QueueLen())
	}
	p.Submit(ih, "sample", nodeB)
	if p.QueueLen() != 1 {
		t.Fatalf("queue = %d after two distinct sightings, want 1", p.QueueLen())
	}
	if p.Gated() != 2 {
		t.Fatalf("gated = %d, want 2", p.Gated())
	}
}

func TestSightingsGateConcurrent(t *testing.T) {
	p := newTest(100, func(c *Config) { c.MinSightings = 3 })
	ih := krpc.RandomID()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.Submit(ih, "sample", krpc.RandomID())
		}()
	}
	wg.Wait()
	// The third distinct sighting queues the hash; later ones start a new
	// pending entry or hit the inflight dedup, so exactly one job is queued.
	if p.QueueLen() != 1 {
		t.Fatalf("queue = %d after 8 distinct concurrent sightings, want 1", p.QueueLen())
	}
}

func TestActiveSourcesSkipGate(t *testing.T) {
	p := newTest(100)
	p.Submit(krpc.RandomID(), "get_peers", krpc.RandomID())
	p.Submit(krpc.RandomID(), "announce", krpc.RandomID())
	if p.QueueLen() != 2 {
		t.Fatalf("queue = %d, want 2", p.QueueLen())
	}
}

func TestSubmitNeverBlocksWhenQueueFull(t *testing.T) {
	p := newTest(1, noGate)
	start := time.Now()
	for i := 0; i < 1000; i++ {
		p.Submit(krpc.RandomID(), "sample", krpc.ID{})
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("Submit blocked")
	}
	if p.QueueLen() != 1 || p.Dropped() != 999 {
		t.Fatalf("queue=%d dropped=%d", p.QueueLen(), p.Dropped())
	}
}

func TestSubmitDedupesInflightAndFailed(t *testing.T) {
	p := newTest(10, noGate)
	ih := krpc.RandomID()
	p.Submit(ih, "sample", krpc.ID{})
	p.Submit(ih, "announce", krpc.ID{})
	if p.QueueLen() != 1 {
		t.Fatalf("queue = %d, want 1", p.QueueLen())
	}
	failed := krpc.RandomID()
	p.failed.Add(failed, struct{}{})
	p.Submit(failed, "sample", krpc.ID{})
	if p.QueueLen() != 1 {
		t.Fatal("recently failed hash was queued")
	}
}

func TestSubmitEmitsDiscoveryEvent(t *testing.T) {
	p := newTest(10)
	ih := krpc.RandomID()
	p.Submit(ih, "announce", krpc.ID{})
	e := <-p.bus.C()
	if e.Kind != events.InfohashDiscovered || e.Infohash != ih || e.Source != "announce" {
		t.Fatalf("event = %+v", e)
	}
}

func TestSamplesReturnsRecent(t *testing.T) {
	p := newTest(10)
	if s, n := p.Samples(20); len(s) != 0 || n != 0 {
		t.Fatal("expected empty")
	}
	a, b, c := krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	p.remember(a)
	p.remember(b)
	p.remember(c)
	s, n := p.Samples(2)
	if n != 3 || len(s) != 2 || s[0] != c || s[1] != b {
		t.Fatalf("samples = %v total = %d", s, n)
	}
}

func openStore(t *testing.T) *store.Store {
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestKnownHashesSkipFetchQueue(t *testing.T) {
	p := newTest(10)
	ih := krpc.RandomID()
	p.known.Add(ih, struct{}{})
	for i := 0; i < 5; i++ {
		p.Submit(ih, "sample", krpc.ID{})
	}
	if p.QueueLen() != 0 {
		t.Fatalf("known hash queued: queue = %d", p.QueueLen())
	}
	if len(p.touches) != 1 {
		t.Fatalf("pending touches = %d, want 1", len(p.touches))
	}
}

// After a restart, hashes already stored go straight to the touch batch
// instead of through the fetch queue and a per-job store lookup.
func TestLoadKnownPreloadsStoredHashes(t *testing.T) {
	p := newTest(10, noGate, func(c *Config) { c.KnownSize = 2 })
	p.store = openStore(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	var ids []krpc.ID
	for i := 0; i < 3; i++ {
		at := now.Add(time.Duration(i-3) * time.Minute)
		tr := store.Torrent{Infohash: krpc.RandomID(), Name: "x", Size: 1, FileCount: 1, Category: "other",
			FirstSeen: at, LastSeen: at, Source: "sample", ScrapedAt: at}
		if _, err := p.store.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tr.Infohash)
	}
	if err := p.LoadKnown(ctx); err != nil {
		t.Fatal(err)
	}
	if p.KnownLen() != 2 || !p.known.Contains(ids[1]) || !p.known.Contains(ids[2]) {
		t.Fatalf("known = %d, want the 2 most recently seen", p.KnownLen())
	}
	if recent, n := p.Samples(20); len(recent) != 2 || recent[0] != ids[2] || n != 3 {
		t.Fatalf("samples after preload = %d hashes (newest %v), num %d; want the 2 seeded and num 3", len(recent), recent, n)
	}
	p.Submit(ids[2], "sample", krpc.ID{})
	if p.QueueLen() != 0 || len(p.touches) != 1 {
		t.Fatalf("stored hash queued after preload: queue=%d touches=%d", p.QueueLen(), len(p.touches))
	}
}

func TestTouchBatchIsBounded(t *testing.T) {
	p := newTest(10)
	p.cfg.TouchMax = 2
	for i := 0; i < 5; i++ {
		ih := krpc.RandomID()
		p.known.Add(ih, struct{}{})
		p.Submit(ih, "sample", krpc.ID{})
	}
	if len(p.touches) != 2 || p.TouchDropped() != 3 {
		t.Fatalf("pending=%d dropped=%d", len(p.touches), p.TouchDropped())
	}
}

func TestFlushTouchesBumpsAndForgetsPruned(t *testing.T) {
	p := newTest(10, noGate)
	p.store = openStore(t)
	ctx := context.Background()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	stored := store.Torrent{Infohash: krpc.RandomID(), Name: "x", Size: 1, FileCount: 1, Category: "other",
		FirstSeen: old, LastSeen: old, Source: "sample", ScrapedAt: old}
	if _, err := p.store.Insert(ctx, stored); err != nil {
		t.Fatal(err)
	}
	pruned := krpc.RandomID()
	for _, ih := range []krpc.ID{stored.Infohash, pruned} {
		p.known.Add(ih, struct{}{})
		p.Submit(ih, "sample", krpc.ID{})
	}
	p.flushTouches(ctx)
	got, _ := p.store.Get(ctx, stored.Infohash)
	if !got.LastSeen.After(old) {
		t.Fatal("last_seen not bumped")
	}
	if len(p.touches) != 0 {
		t.Fatal("pending touches not cleared")
	}
	if p.known.Contains(pruned) || !p.known.Contains(stored.Infohash) {
		t.Fatal("known set not reconciled with store")
	}
	p.Submit(pruned, "sample", krpc.ID{})
	if p.QueueLen() != 1 {
		t.Fatal("pruned hash not refetched")
	}
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func pendingTouches(p *Pipeline) int {
	p.touchMu.Lock()
	defer p.touchMu.Unlock()
	return len(p.touches)
}

func TestRunStopsBackgroundLoopsQuietly(t *testing.T) {
	var logs syncBuf
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	cfg := DefaultConfig()
	cfg.Concurrency = 2
	cfg.FailCacheSize = 100
	cfg.RescrapeEvery = time.Millisecond
	cfg.PruneEvery = time.Millisecond
	cfg.TouchEvery = time.Millisecond
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	p := New(cfg, nil, st, nil, events.NewBus(1024))
	ih := krpc.RandomID()
	p.known.Add(ih, struct{}{})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	// Wait until the touch loop has flushed one sighting, so the loops are
	// known to be running before the shutdown under test.
	p.Submit(ih, "sample", krpc.ID{})
	deadline := time.Now().Add(5 * time.Second)
	for pendingTouches(p) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("touch loop never flushed")
		}
		time.Sleep(time.Millisecond)
	}
	p.Submit(ih, "sample", krpc.ID{}) // left pending for the final flush
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	if pendingTouches(p) != 0 {
		t.Fatal("final flush skipped")
	}
	// Run waits for every loop it started before returning, so once done is
	// closed no goroutine may still touch the store: closing it now must not
	// provoke "database is closed" warnings, and there is nothing to wait for.
	st.Close()
	if out := logs.String(); strings.Contains(out, "WARN") {
		t.Fatalf("warnings during shutdown:\n%s", out)
	}
}

func TestWarnIgnoresCancellation(t *testing.T) {
	var logs syncBuf
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	bg := context.Background()
	warn(bg, "x", context.Canceled)
	cancelled, cancel := context.WithCancel(bg)
	cancel()
	warn(cancelled, "x", errors.New("sql: transaction has already been committed or rolled back"))
	if logs.String() != "" {
		t.Fatalf("logged shutdown noise: %s", logs.String())
	}
	warn(bg, "x", context.DeadlineExceeded)
	if !strings.Contains(logs.String(), "WARN") {
		t.Fatal("real error not logged")
	}
}

func TestSafetyDecision(t *testing.T) {
	if got := safetyDecision(krpc.RandomID(), "pthc 001", nil); got != "blocked" {
		t.Fatalf("got %q", got)
	}
	if got := safetyDecision(krpc.RandomID(), "Ubuntu 26.04", nil); got != "" {
		t.Fatalf("got %q", got)
	}
	// An infohash the operator blocked is refused whatever its name.
	ih := krpc.RandomID()
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{ih: denylist.Block}))
	t.Cleanup(func() { denylist.Use(nil) })
	if got := safetyDecision(ih, "Ubuntu 26.04", nil); got != "blocked" {
		t.Fatalf("denylisted infohash: got %q", got)
	}
}

func TestSweepStoreAppliesCurrentSafetyRules(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	mk := func(name, cat string) krpc.ID {
		ih := krpc.RandomID()
		if _, err := st.Insert(ctx, store.Torrent{Infohash: ih, Name: name, Size: 1, FileCount: 1, Category: cat,
			FirstSeen: now, LastSeen: now, Source: "sample", Files: []metadata.File{{Path: "a.mp4", Size: 1}}}); err != nil {
			t.Fatal(err)
		}
		return ih
	}
	// Rows as an older build might have stored them.
	blocked, adult, normal := mk("pthc collection", "video"), mk("hardcore compilation", "video"), mk("Ubuntu 26.04", "software")
	stale := mk("成人"+"教育课程", "adult") // masked by an older, wider rule
	res, skipped, err := SweepStore(ctx, st)
	if err != nil || skipped || res.Deleted != 1 || res.Recategorized != 1 || res.Unmasked != 1 {
		t.Fatalf("res = %+v skipped = %v err = %v", res, skipped, err)
	}
	if got, _ := st.Get(ctx, blocked); got != nil {
		t.Fatal("blocked row survived the sweep")
	}
	if got, _ := st.Get(ctx, adult); got == nil || got.Category != "adult" {
		t.Fatalf("adult row = %+v", got)
	}
	if got, _ := st.Get(ctx, normal); got == nil || got.Category != "software" {
		t.Fatalf("normal row = %+v", got)
	}
	if got, _ := st.Get(ctx, stale); got == nil || got.Category != "video" {
		t.Fatalf("row no longer adult = %+v", got)
	}
}

// The sweep is skipped while the stored rules fingerprint matches, and runs
// again as soon as the rules (and so the fingerprint) change.
func TestSweepStoreSkipsWhenRulesUnchanged(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	st.Insert(ctx, store.Torrent{Infohash: krpc.RandomID(), Name: "Ubuntu 26.04", Size: 1, FileCount: 1, Category: "software",
		FirstSeen: now, LastSeen: now, Source: "sample"})
	if res, skipped, err := SweepStore(ctx, st); err != nil || skipped || res.Checked != 1 {
		t.Fatalf("first sweep: %+v skipped=%v err=%v", res, skipped, err)
	}
	if res, skipped, err := SweepStore(ctx, st); err != nil || !skipped || res.Checked != 0 {
		t.Fatalf("second sweep should skip: %+v skipped=%v err=%v", res, skipped, err)
	}
	if err := st.SetMeta(ctx, safetyRulesKey, "older-rules"); err != nil {
		t.Fatal(err)
	}
	if res, skipped, err := SweepStore(ctx, st); err != nil || skipped || res.Checked != 1 {
		t.Fatalf("sweep after a rules change: %+v skipped=%v err=%v", res, skipped, err)
	}
}

// rescrapeNode is a loopback DHT node whose only contact answers get_peers
// with reply; it stands in for the swarm during a rescrape.
func rescrapeNode(t *testing.T, reply func() map[string]any) *dht.Node {
	t.Helper()
	addr := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		if q.Q != "get_peers" {
			return nil
		}
		return reply()
	})
	n, err := dht.Listen(dht.Config{Addr: "127.0.0.1:0", ID: krpc.RandomID(), Version: "DV\x00\x01",
		Timeout: 300 * time.Millisecond, AllowPrivate: true}, events.NewBus(64), dht.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go n.Run(ctx)
	n.Table().Add(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, time.Now())
	return n
}

func TestRescrapeWithoutFiltersKeepsCountsAndLastSeen(t *testing.T) {
	p := newTest(10)
	p.store = openStore(t)
	p.node = rescrapeNode(t, func() map[string]any { return map[string]any{"token": "tok", "nodes": ""} })
	ctx := context.Background()
	old := time.Now().Add(-47 * time.Hour).Truncate(time.Second)
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "x", Size: 1, FileCount: 1, Category: "other",
		FirstSeen: old, LastSeen: old, Source: "sample", Seeders: 50, Leechers: 9, ScrapedAt: old}
	if _, err := p.store.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	p.rescrape(ctx)
	got, _ := p.store.Get(ctx, tr.Infohash)
	if got.Seeders != 50 || got.Leechers != 9 {
		t.Fatalf("counts overwritten without filters: %d/%d", got.Seeders, got.Leechers)
	}
	if !got.LastSeen.Equal(old) {
		t.Fatalf("last_seen moved by rescrape: %v", got.LastSeen)
	}
}

func TestRescrapeWithFiltersUpdatesCounts(t *testing.T) {
	var seeds bep33.Bloom
	for _, ip := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"} {
		seeds.Insert(netip.MustParseAddr(ip))
	}
	var leech bep33.Bloom
	p := newTest(10)
	p.store = openStore(t)
	p.node = rescrapeNode(t, func() map[string]any {
		return map[string]any{"token": "tok", "nodes": "", "BFsd": string(seeds[:]), "BFpe": string(leech[:])}
	})
	ctx := context.Background()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "x", Size: 1, FileCount: 1, Category: "other",
		FirstSeen: old, LastSeen: old, Source: "sample", Seeders: 50, Leechers: 9, ScrapedAt: old}
	if _, err := p.store.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	p.rescrape(ctx)
	got, _ := p.store.Get(ctx, tr.Infohash)
	if got.Seeders != 3 || got.Leechers != 0 {
		t.Fatalf("counts = %d/%d, want 3/0", got.Seeders, got.Leechers)
	}
	if !got.LastSeen.Equal(old) {
		t.Fatalf("last_seen moved by rescrape: %v", got.LastSeen)
	}
}

// A torrent with a huge name is stored truncated, but classified and
// safety-checked on the full text, so a term past the cut still counts (#39).
func TestTorrentFromLimitsLengthsAfterClassifying(t *testing.T) {
	pad := strings.Repeat("x ", 1<<19) // 1 MB
	adultName := pad + "Only" + "Fans Pack"
	info := &metadata.Info{Name: adultName, Size: 1, FileCount: 1, Files: []metadata.File{{Path: adultName, Size: 1}}}
	if why := safetyDecision(krpc.RandomID(), info.Name, info.Files); why != "" {
		t.Fatalf("unexpected safety decision %q", why)
	}
	tr := torrentFrom(info, krpc.RandomID(), "sample", dht.LookupResult{}, time.Now())
	if tr.Category != "adult" {
		t.Fatalf("category %q: classification did not see the full name", tr.Category)
	}
	if n := len([]rune(tr.Name)); n > metadata.MaxNameRunes {
		t.Fatalf("stored name has %d runes", n)
	}
	if n := len([]rune(tr.Files[0].Path)); n > metadata.MaxPathRunes {
		t.Fatalf("stored path has %d runes", n)
	}
	blockedName := pad + "p" + "thc 001"
	if why := safetyDecision(krpc.RandomID(), blockedName, nil); why != "blocked" {
		t.Fatal("blocked term past the cut-off was missed")
	}

	st := openStore(t)
	ctx := context.Background()
	if _, err := st.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, tr.Infohash)
	if err != nil || got == nil || got.Name != tr.Name {
		t.Fatalf("stored row: %v", err)
	}
}

// PurgeDenied deletes every stored torrent the denylist marks block.
func TestPurgeDenied(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	ids := make([]krpc.ID, 3)
	for i := range ids {
		ids[i] = krpc.RandomID()
		st.Insert(ctx, store.Torrent{Infohash: ids[i], Name: "Row", Size: 1, FileCount: 1, Category: "video",
			FirstSeen: now, LastSeen: now, Source: "sample"})
	}
	list := denylist.Static(map[krpc.ID]denylist.Action{ids[0]: denylist.Block, ids[1]: denylist.Mask, krpc.RandomID(): denylist.Block})
	if n, err := PurgeDenied(ctx, st, list); err != nil || n != 1 {
		t.Fatalf("PurgeDenied = %d %v", n, err)
	}
	if got, _ := st.Get(ctx, ids[0]); got != nil {
		t.Fatal("blocked row survived")
	}
	for _, ih := range ids[1:] {
		if got, _ := st.Get(ctx, ih); got == nil {
			t.Fatal("a row not marked block was deleted")
		}
	}
}

func TestTorrentFromUnscrapedStoresNoSwarmSize(t *testing.T) {
	info := &metadata.Info{Name: "n", Size: 1, FileCount: 1, Files: []metadata.File{{Path: "n", Size: 1}}}
	now := time.Now()
	tr := torrentFrom(info, krpc.RandomID(), "sample", dht.LookupResult{}, now)
	if tr.Seeders != 0 || tr.Leechers != 0 || !tr.ScrapedAt.IsZero() {
		t.Fatalf("unscraped row has seeders=%d leechers=%d scrapedAt=%v", tr.Seeders, tr.Leechers, tr.ScrapedAt)
	}
	res := dht.LookupResult{Scraped: true}
	if tr := torrentFrom(info, krpc.RandomID(), "sample", res, now); !tr.ScrapedAt.Equal(now) {
		t.Fatalf("scraped row ScrapedAt = %v, want %v", tr.ScrapedAt, now)
	}
}

func TestShortCooldownKeepsHashOutOfQueue(t *testing.T) {
	p := newTest(10, noGate)
	ih := krpc.RandomID()
	p.failFor(p.retry, ih, "timeout")
	p.Submit(ih, "get_peers", krpc.ID{})
	if p.QueueLen() != 0 || p.failed.Contains(ih) || p.FailedLen() != 1 {
		t.Fatalf("queue=%d inLong=%v failedLen=%d", p.QueueLen(), p.failed.Contains(ih), p.FailedLen())
	}
}
