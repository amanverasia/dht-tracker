// Package pipeline turns discovered infohashes into stored torrents:
// dedup → get_peers lookup (+scrape) → metadata fetch → classify → store.
// It also re-scrapes popular torrents and prunes the 48-hour window.
package pipeline

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/hashicorp/golang-lru/v2/expirable"

	"github.com/amanverasia/dht-tracker/observatory/internal/classify"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

type Config struct {
	QueueSize     int // capacity of each per-source fetch queue (announce, get_peers, sample)
	Concurrency   int
	FailCooldown  time.Duration
	FailCacheSize int
	KnownSize     int           // stored infohashes remembered so re-sightings skip the fetch queue
	TouchEvery    time.Duration // how often batched last_seen bumps are written
	TouchMax      int           // cap on pending last_seen bumps between flushes
	RescrapeEvery time.Duration
	RescrapeTop   int
	PruneEvery    time.Duration
	Window        time.Duration
	MinSightings  int // distinct sampling networks (/24 or /64) needed before a "sample" hash is fetched
	SightingsSize int // pending-sightings capacity (entries expire within an hour)
	// MaxQueueAge discards fetch jobs that waited longer than this; by then
	// the swarm has likely moved on. 0 keeps jobs until they are dropped
	// for space.
	MaxQueueAge time.Duration
}

func DefaultConfig() Config {
	return Config{
		QueueSize:     50_000,
		Concurrency:   200,
		FailCooldown:  6 * time.Hour,
		FailCacheSize: 1_000_000,
		KnownSize:     1_000_000,
		TouchEvery:    time.Minute,
		TouchMax:      200_000,
		RescrapeEvery: 30 * time.Minute,
		RescrapeTop:   500,
		PruneEvery:    10 * time.Minute,
		Window:        48 * time.Hour,
		MinSightings:  2,
		SightingsSize: 2_000_000,
		MaxQueueAge:   5 * time.Minute,
	}
}

// Per-phase budgets for one hash. Each phase gets its own context derived
// from the pipeline's, so a slow lookup cannot leave the fetch no time.
const (
	touchTimeout  = 15 * time.Second
	lookupTimeout = 40 * time.Second
	fetchTimeout  = 45 * time.Second // above metadata.Fetcher's own Total
	insertTimeout = 15 * time.Second
	// retryCooldown is the failure cooldown for timeouts after peers were
	// found: those say more about our load than about the swarm.
	retryCooldown = 5 * time.Minute
)

type job struct {
	ih     krpc.ID
	source string
	queued time.Time
}

const recentSize = 1000

type Pipeline struct {
	cfg   Config
	node  *dht.Node
	store *store.Store
	fetch *metadata.Fetcher
	bus   *events.Bus

	qmu    sync.Mutex
	queues [numQueues]*deque
	turn   bool          // whether sample goes before get_peers on the next take
	waits  []float64     // seconds queued, for jobs taken since the last WaitP50
	avail  chan struct{} // one token per queued job (or more), so workers can sleep
	stale  atomic.Uint64

	failed  *expirable.LRU[krpc.ID, struct{}]
	retry   *expirable.LRU[krpc.ID, struct{}] // short cooldown, see retryCooldown
	known   *lru.Cache[krpc.ID, struct{}]     // infohashes we know are stored
	dropped atomic.Uint64

	sightings *sightings // pending hash → fingerprints of distinct reporting nodes
	gated     atomic.Uint64

	touchMu      sync.Mutex
	touches      map[krpc.ID]struct{} // re-sighted known hashes awaiting a last_seen bump
	touchDropped atomic.Uint64

	stored atomic.Int64 // approximate number of stored torrents, for sample_infohashes "num"

	mu       sync.Mutex
	inflight map[krpc.ID]struct{}
	recent   [recentSize]krpc.ID
	recentN  int
	recentI  int
}

func New(cfg Config, node *dht.Node, st *store.Store, f *metadata.Fetcher, bus *events.Bus) *Pipeline {
	if cfg.KnownSize <= 0 {
		cfg.KnownSize = DefaultConfig().KnownSize
	}
	known, err := lru.New[krpc.ID, struct{}](cfg.KnownSize)
	if err != nil {
		panic(err) // only for a non-positive size, ruled out above
	}
	if cfg.SightingsSize <= 0 {
		cfg.SightingsSize = DefaultConfig().SightingsSize
	}
	p := &Pipeline{
		cfg: cfg, node: node, store: st, fetch: f, bus: bus,
		avail:     make(chan struct{}, numQueues*max(1, cfg.QueueSize)),
		failed:    expirable.NewLRU[krpc.ID, struct{}](cfg.FailCacheSize, nil, cfg.FailCooldown),
		retry:     expirable.NewLRU[krpc.ID, struct{}](cfg.FailCacheSize, nil, min(retryCooldown, cfg.FailCooldown)),
		known:     known,
		sightings: newSightings(cfg.SightingsSize, time.Hour),
		touches:   map[krpc.ID]struct{}{},
		inflight:  map[krpc.ID]struct{}{},
	}
	for i := range p.queues {
		p.queues[i] = newDeque(cfg.QueueSize)
	}
	return p
}

// Submit offers an infohash for processing. It never blocks: when its
// source's queue is full, that queue's oldest hash is dropped and counted. Hashes already stored only get
// their last_seen bumped, in batches, and never enter the fetch queue.
// Sampled hashes are fetched only once MinSightings distinct reporters
// reported them; get_peers and announce hashes are in active use and skip
// that gate. from identifies the reporter: for "sample" it must be derived
// from the source address (crawler.ReporterKey), not the self-reported node
// ID, which is free to forge.
func (p *Pipeline) Submit(ih krpc.ID, source string, from krpc.ID) {
	p.bus.Emit(events.Event{Kind: events.InfohashDiscovered, At: time.Now(), Infohash: ih, Source: source, NodeID: from})
	if p.failed.Contains(ih) || p.retry.Contains(ih) {
		return
	}
	if p.known.Contains(ih) {
		p.queueTouch(ih)
		return
	}
	if p.cfg.MinSightings > 1 && source == "sample" && !p.sightings.sighted(ih, from, p.cfg.MinSightings, time.Now()) {
		p.gated.Add(1)
		return
	}
	p.mu.Lock()
	if _, busy := p.inflight[ih]; busy {
		p.mu.Unlock()
		return
	}
	p.inflight[ih] = struct{}{}
	p.mu.Unlock()
	p.enqueue(job{ih: ih, source: source, queued: time.Now()})
}

func (p *Pipeline) done(ih krpc.ID) {
	p.mu.Lock()
	delete(p.inflight, ih)
	p.mu.Unlock()
}

// Dropped counts queued hashes dropped to make room for newer ones.
func (p *Pipeline) Dropped() uint64 { return p.dropped.Load() }

// Gated counts sampled hashes held back until enough distinct nodes report them.
func (p *Pipeline) Gated() uint64 { return p.gated.Load() }

// SightingsLen, KnownLen and FailedLen report how many hashes the pending
// sightings set, the stored-hash cache and the failure cooldown cache hold.
func (p *Pipeline) SightingsLen() int { return p.sightings.Len() }
func (p *Pipeline) KnownLen() int     { return p.known.Len() }
func (p *Pipeline) FailedLen() int    { return p.failed.Len() + p.retry.Len() }

// TouchDropped counts last_seen bumps lost because the pending set was full.
func (p *Pipeline) TouchDropped() uint64 { return p.touchDropped.Load() }

func (p *Pipeline) queueTouch(ih krpc.ID) {
	p.touchMu.Lock()
	defer p.touchMu.Unlock()
	if _, ok := p.touches[ih]; ok {
		return
	}
	if p.cfg.TouchMax > 0 && len(p.touches) >= p.cfg.TouchMax {
		p.touchDropped.Add(1)
		return
	}
	p.touches[ih] = struct{}{}
}

// flushTouches writes pending last_seen bumps in one transaction. Hashes the
// store no longer has (pruned) are forgotten so their next sighting refetches.
func (p *Pipeline) flushTouches(ctx context.Context) {
	p.touchMu.Lock()
	pending := p.touches
	p.touches = map[krpc.ID]struct{}{}
	p.touchMu.Unlock()
	if len(pending) == 0 {
		return
	}
	ids := make([]krpc.ID, 0, len(pending))
	for ih := range pending {
		ids = append(ids, ih)
	}
	missing, err := p.store.TouchMany(ctx, ids, time.Now())
	if err != nil {
		warn(ctx, "store touch batch failed", err)
		return
	}
	for _, ih := range missing {
		p.known.Remove(ih)
	}
}

// warn logs err unless it only reports that we are shutting down: either the
// error is a cancellation, or ctx was cancelled (database/sql then reports a
// rolled-back transaction rather than context.Canceled). Per-job deadlines
// are still logged.
func warn(ctx context.Context, msg string, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	slog.Warn(msg, "err", err)
}

func (p *Pipeline) remember(ih krpc.ID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recent[p.recentI] = ih
	p.recentI = (p.recentI + 1) % recentSize
	if p.recentN < recentSize {
		p.recentN++
	}
}

// Samples returns up to max of the most recently stored infohashes, newest
// first, and how many torrents we hold (the stored count when known, else
// how many are remembered).
func (p *Pipeline) Samples(max int) ([]krpc.ID, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := min(max, p.recentN)
	out := make([]krpc.ID, n)
	for i := 0; i < n; i++ {
		out[i] = p.recent[(p.recentI-1-i+recentSize)%recentSize]
	}
	total := int64(p.recentN)
	if st := p.stored.Load(); st > total {
		total = min(st, math.MaxInt32)
	}
	return out, int(total)
}

// LoadKnown fills the stored-hash cache from the store, so after a restart
// re-sighted stored hashes skip the fetch queue. The most recently seen are
// kept when the store holds more than KnownSize.
func (p *Pipeline) LoadKnown(ctx context.Context) error {
	ids, err := p.store.RecentInfohashes(ctx, p.cfg.KnownSize)
	if err != nil {
		return err
	}
	// Oldest first, so the newest end up most recently used.
	for i := len(ids) - 1; i >= 0; i-- {
		p.known.Add(ids[i], struct{}{})
	}
	// Seed the sample_infohashes answer, so it is not empty after a restart.
	for i := min(len(ids), recentSize) - 1; i >= 0; i-- {
		p.remember(ids[i])
	}
	if n, err := p.store.Count(ctx); err == nil {
		p.stored.Store(int64(n))
	}
	return nil
}

func (p *Pipeline) Run(ctx context.Context) error {
	if p.store != nil {
		if err := p.LoadKnown(ctx); err != nil {
			warn(ctx, "preload known hashes failed", err)
		} else {
			slog.Info("preloaded known hashes", "count", p.known.Len())
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < p.cfg.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case <-p.avail:
					if j, ok := p.take(time.Now()); ok {
						p.process(ctx, j)
						p.done(j.ih)
					}
				}
			}
		}()
	}
	for _, l := range []struct {
		d  time.Duration
		fn func(context.Context)
	}{
		{p.cfg.RescrapeEvery, p.rescrape},
		{p.cfg.PruneEvery, p.prune},
		{p.cfg.TouchEvery, p.flushTouches},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.every(ctx, l.d, l.fn)
		}()
	}
	wg.Wait()
	// Write the last batch of last_seen bumps even though ctx is done.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	p.flushTouches(fctx)
	return nil
}

// every runs fn every d until ctx is done. d <= 0 disables the loop.
func (p *Pipeline) every(ctx context.Context, d time.Duration, fn func(context.Context)) {
	if d <= 0 {
		return
	}
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn(ctx)
		}
	}
}

func (p *Pipeline) process(parent context.Context, j job) {
	phase := func(d time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(parent, d)
	}
	now := time.Now()
	ctx, cancel := phase(touchTimeout)
	exists, err := p.store.Touch(ctx, j.ih, now)
	cancel()
	if err != nil {
		warn(parent, "store touch failed", err)
		return
	}
	if exists {
		p.known.Add(j.ih, struct{}{})
		return
	}
	lctx, cancel := phase(lookupTimeout)
	res := dht.Lookup(lctx, p.node, j.ih, true)
	cancel()
	start := time.Now()
	fctx, cancel := phase(fetchTimeout)
	raw, err := p.fetch.Fetch(fctx, j.ih, res.Peers)
	cancel()
	if err != nil {
		if parent.Err() != nil {
			return // shutting down
		}
		if errors.Is(err, metadata.ErrTimeout) && len(res.Peers) > 0 {
			p.failFor(p.retry, j.ih, reason(err))
			return
		}
		p.fail(j.ih, reason(err))
		return
	}
	// The decoded form is many times the raw bytes; hold budget while parsing.
	release, err := p.fetch.HoldForParse(parent, len(raw))
	if err != nil {
		if parent.Err() == nil {
			p.failFor(p.retry, j.ih, "timeout")
		}
		return
	}
	info, err := metadata.Parse(raw)
	release()
	if err != nil {
		p.fail(j.ih, "invalid")
		return
	}
	if why := safetyDecision(j.ih, info.Name, info.Files); why != "" {
		p.fail(j.ih, why)
		return
	}
	t := torrentFrom(info, j.ih, j.source, res, now)
	ictx, cancel := phase(insertTimeout)
	inserted, err := p.store.Insert(ictx, t)
	cancel()
	if err != nil {
		warn(parent, "store insert failed", err)
		return
	}
	if inserted {
		p.stored.Add(1)
	}
	p.known.Add(j.ih, struct{}{})
	p.remember(j.ih)
	p.bus.Emit(events.Event{
		Kind: events.TorrentFetched, At: time.Now(), Infohash: j.ih, Source: j.source,
		Name: t.Name, Size: t.Size, Files: t.FileCount, Category: t.Category,
		Seeders: t.Seeders, Leechers: t.Leechers, Scraped: res.Scraped, FetchDuration: time.Since(start),
	})
}

// torrentFrom builds the row to store. It classifies the full info, then
// truncates names and paths, so a category term past the cut still counts.
func torrentFrom(info *metadata.Info, ih krpc.ID, source string, res dht.LookupResult, now time.Time) store.Torrent {
	category, topExt := classify.Classify(info.Name, info.Files), classify.DominantExt(info.Files)
	info = metadata.Limit(info)
	t := store.Torrent{
		Infohash: ih, Name: info.Name, Size: info.Size, FileCount: info.FileCount,
		Category: category, FirstSeen: now, LastSeen: now,
		Source: source, Files: info.Files,
		TopExt: topExt,
	}
	// Without a BEP 33 filter the estimates say nothing about the swarm:
	// store zeros and leave ScrapedAt unset so the row reads "not scraped".
	if res.Scraped {
		t.Seeders, t.Leechers, t.ScrapedAt = res.Seeders(), res.Leechers(), now
	}
	return t
}

func (p *Pipeline) fail(ih krpc.ID, why string) { p.failFor(p.failed, ih, why) }

// failFor records a failure and keeps ih out of the queue for as long as
// cache remembers it.
func (p *Pipeline) failFor(cache *expirable.LRU[krpc.ID, struct{}], ih krpc.ID, why string) {
	cache.Add(ih, struct{}{})
	p.bus.Emit(events.Event{Kind: events.TorrentFailed, At: time.Now(), Infohash: ih, Reason: why})
}

// safetyDecision returns "blocked" for torrents that must never be stored:
// those the rules block and those on the operator's denylist as block.
func safetyDecision(ih krpc.ID, name string, files []metadata.File) string {
	if denylist.Lookup(ih) == denylist.Block || classify.Blocked(name, files) {
		return "blocked"
	}
	return ""
}

// SweepStore re-applies the current content-safety rules to every stored
// torrent: blocked rows are deleted, adult rows are recategorised so their
// titles are masked, and rows masked by an older, wider rule are classified
// again. It is run at startup, before anything is served, so rows
// stored under older rules (or before a list change) are never shown.
//
// The sweep is skipped (skipped = true) when the store was already swept with
// the current rules; new rows are always classified with the current rules at
// insert time, so they need no re-check.
func SweepStore(ctx context.Context, st *store.Store) (res store.SweepResult, skipped bool, err error) {
	version := classify.RulesVersion()
	if v, ok, err := st.GetMeta(ctx, safetyRulesKey); err != nil {
		return res, false, err
	} else if ok && v == version {
		return res, true, nil
	}
	if res, err = st.Sweep(ctx, classify.Blocked, classify.IsAdult, classify.Classify, classify.Adult, 1000); err != nil {
		return res, false, err
	}
	return res, false, st.SetMeta(ctx, safetyRulesKey, version)
}

const safetyRulesKey = "safety_rules_version"

// PurgeDenied deletes the stored torrents that list marks block and returns
// how many there were. Run it after loading the store and after each change
// to the list; the pipeline refuses to store them again.
func PurgeDenied(ctx context.Context, st *store.Store, list *denylist.List) (int, error) {
	n := 0
	for _, ih := range list.Blocked() {
		ok, err := st.Delete(ctx, ih)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

func reason(err error) string {
	switch {
	case errors.Is(err, metadata.ErrNoPeers):
		return "no_peers"
	case errors.Is(err, metadata.ErrInvalid):
		return "invalid"
	case errors.Is(err, metadata.ErrTimeout):
		return "timeout"
	default:
		return "refused"
	}
}

func (p *Pipeline) rescrape(ctx context.Context) {
	ids, err := p.store.TopBySeeders(ctx, p.cfg.RescrapeTop)
	if err != nil {
		warn(ctx, "rescrape list failed", err)
		return
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, ih := range ids {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			res := dht.Lookup(ctx, p.node, ih, true)
			if res.Scraped { // no BEP 33 filter means no estimate, not an empty swarm
				if err := p.store.UpdateSwarm(ctx, ih, res.Seeders(), res.Leechers(), time.Now()); err != nil {
					warn(ctx, "rescrape update failed", err)
				}
			}
		}()
	}
	wg.Wait()
}

func (p *Pipeline) prune(ctx context.Context) {
	n, err := p.store.Prune(ctx, time.Now().Add(-p.cfg.Window), 5000)
	if err != nil {
		warn(ctx, "prune failed", err)
		return
	}
	p.stored.Add(-int64(n))
	if n > 0 {
		slog.Info("pruned expired torrents", "count", n)
	}
}
