// Command dhtviz crawls the BitTorrent Mainline DHT.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/agg"
	"github.com/amanverasia/dht-tracker/observatory/internal/api"
	"github.com/amanverasia/dht-tracker/observatory/internal/crawler"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/pipeline"
	"github.com/amanverasia/dht-tracker/observatory/internal/routing"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/vitals"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
	"github.com/amanverasia/dht-tracker/observatory/web"
)

func main() {
	cfgPath := flag.String("config", "", "path to config.toml")
	dataDir := flag.String("data", "", "data directory (overrides config)")
	port := flag.Int("port", 0, "DHT UDP port (overrides config)")
	publicIP := flag.String("public-ip", "", "public IPv4 for the BEP 42 node ID (overrides config)")
	pps := flag.Int("pps", 0, "outbound packets per second (overrides config)")
	version := flag.Bool("version", false, "print the build version and exit")
	flag.Parse()
	if *version {
		fmt.Println("dhtviz", versionString())
		return
	}

	cfg, err := Load(*cfgPath)
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	// Load already validated the file; only command-line overrides need
	// another check.
	overridden := *dataDir != "" || *port != 0 || *publicIP != "" || *pps != 0
	if *dataDir != "" {
		cfg.DataDir = *dataDir
	}
	if *port != 0 {
		cfg.Port = *port
	}
	if *publicIP != "" {
		cfg.PublicIP = *publicIP
	}
	if *pps != 0 {
		cfg.PacketsPerSecond = *pps
	}
	if overridden {
		if err := cfg.Validate(); err != nil {
			slog.Error("config", "err", err)
			os.Exit(1)
		}
	}
	if err := run(cfg); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// perIPPerMinute is the shared per-IP query budget for the crawler and lookups
// (one outstanding query per IP as well).
const perIPPerMinute = 10

// Inbound queries per source IP: a sustained rate and a burst. Real nodes
// query any one node rarely; this caps what a single (possibly spoofed)
// source can make us send, and so the reply bytes per source per second.
const (
	inboundPerIPPerSecond = 5
	inboundPerIPBurst     = 20
)

// shutdownGrace is how long each shutdown stage may take before the process
// gives up on it. The service's TimeoutStopSec must stay longer
// (45 s), or systemd would SIGKILL the process mid-flush.
const shutdownGrace = 30 * time.Second

func run(cfg Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// /admin is guarded by Cloudflare Access alone; the origin verifies the
	// Access token. A password is no longer used.
	var adminAccess *api.AccessConfig
	if cfg.AdminAccessTeam != "" || cfg.AdminAccessAUD != "" {
		ac := api.AccessConfig{TeamDomain: cfg.AdminAccessTeam, AUD: cfg.AdminAccessAUD}
		if err := ac.Validate(); err != nil {
			return err
		}
		adminAccess = &ac
	}
	if os.Getenv("DHTVIZ_ADMIN_PASSWORD_HASH") != "" {
		slog.Warn("DHTVIZ_ADMIN_PASSWORD_HASH is ignored: /admin uses Cloudflare Access only; remove it from /etc/dhtviz/env")
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return err
	}
	var pub netip.Addr
	if cfg.PublicIP != "" {
		var err error
		if pub, err = netip.ParseAddr(cfg.PublicIP); err != nil {
			return fmt.Errorf("public_ip: %w", err)
		}
	}
	id, err := LoadIdentity(filepath.Join(cfg.DataDir, "node_id"), pub)
	if err != nil {
		return err
	}
	dbPath := filepath.Join(cfg.DataDir, "dhtviz.db")
	st, recovered, err := store.OpenOrRecover(dbPath, time.Now())
	if err != nil {
		return err
	}
	if recovered {
		slog.Error("database was corrupt or a reset was requested: the old files were moved aside as dhtviz.db.corrupt-* and an empty store was started; moderation data was restored from the newest data/backups/*.db when one exists (see the log lines just above, which give the exact manual restore command)")
	}
	// Corruption that only shows when pages are read: check in the background
	// and, on failure, ask for a reset and exit so systemd restarts us fresh.
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Minute):
		}
		if err := st.QuickCheck(ctx); err != nil && ctx.Err() == nil {
			slog.Error("database integrity check failed; resetting on restart", "err", err)
			if merr := store.MarkForReset(dbPath); merr != nil {
				slog.Error("could not mark the database for reset", "err", merr)
			}
			os.Exit(1)
		}
	}()
	// The store is closed only once every writer has stopped; after a
	// shutdown timeout it is left for the process exit to release.
	closeStore := true
	defer func() {
		if closeStore {
			st.Close()
		}
	}()

	// The operator denylist (see internal/denylist) masks or drops single
	// torrents. It is re-read every minute and on SIGHUP.
	deny := denylist.New(filepath.Join(cfg.DataDir, "denylist.txt"))
	if _, err := deny.Reload(); err != nil {
		return fmt.Errorf("denylist: %w", err)
	}
	overrides, err := st.ModerationOverrides(ctx)
	if err != nil {
		return fmt.Errorf("moderation overrides: %w", err)
	}
	deny.SetOverrides(overrides)
	denylist.Use(deny)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	var srvRef atomic.Pointer[api.Server]
	purge := func(ctx context.Context) {
		if n, err := pipeline.PurgeDenied(ctx, st, deny); err != nil {
			if ctx.Err() == nil {
				slog.Warn("denylist purge failed", "err", err)
			}
		} else if n > 0 {
			slog.Info("denylist purge", "deleted", n)
		}
		if s := srvRef.Load(); s != nil {
			s.InvalidateCaches()
		}
	}
	denyLoop := func(ctx context.Context) error {
		purge(ctx)
		return deny.Run(ctx, time.Minute, hup, func() { purge(ctx) })
	}

	bus := events.NewBus(65536)
	var (
		pipe  *pipeline.Pipeline
		crawl *crawler.Crawler
	)
	node, err := dht.Listen(dht.Config{
		Addr: fmt.Sprintf(":%d", cfg.Port), ID: id, Version: "DV\x00\x01", PacketsPerSecond: cfg.PacketsPerSecond,
		PerIPPerMinute:        perIPPerMinute,
		InboundPerIPPerSecond: inboundPerIPPerSecond, InboundPerIPBurst: inboundPerIPBurst,
		InboundPerSecond: float64(cfg.InboundPerSecond), InboundBurst: cfg.InboundPerSecond / 5,
		Seeds: func(target krpc.ID, n int) []krpc.NodeInfo { return crawl.Seeds(target, n) },
	}, bus, dht.Hooks{
		OnInfohash: func(ih krpc.ID, source string, from krpc.NodeInfo) { pipe.Submit(ih, source, from.ID) },
		OnNode:     func(n krpc.NodeInfo) { crawl.Learn(n, nil) },
		Samples:    func(max int) ([]krpc.ID, int) { return pipe.Samples(max) },
	})
	if err != nil {
		return err
	}

	pcfg := pipeline.DefaultConfig()
	pcfg.Concurrency = cfg.FetchConcurrency
	pcfg.MinSightings = cfg.MinSightings
	fetcher := metadata.NewFetcher()
	fetcher.Budget = metadata.NewByteBudget(int64(cfg.MetadataBudgetMB) << 20)
	pipe = pipeline.New(pcfg, node, st, fetcher, bus)
	ccfg := crawler.DefaultConfig()
	ccfg.Workers = cfg.CrawlWorkers
	crawl = crawler.New(ccfg, node, pipe.Submit)

	// A missing or unreadable geo database only leaves geo fields empty. The
	// databases are retried every 6 hours and on SIGHUP, so starting before
	// deploy/geoip-update.sh has run needs no restart.
	gl := geo.NewLive(cfg.GeoIPDir)
	var g agg.Geo = gl
	refreshGeo := func() {
		if changed, err := gl.Refresh(); err != nil {
			slog.Warn("geoip unavailable", "err", err)
		} else if changed {
			slog.Info("geoip databases loaded")
		}
	}
	refreshGeo()
	geoHup := make(chan os.Signal, 1)
	signal.Notify(geoHup, syscall.SIGHUP)
	go func() {
		defer signal.Stop(geoHup)
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				refreshGeo()
			case <-geoHup:
				refreshGeo()
			}
		}
	}()
	hub := api.NewHub(cfg.WSMax)
	vit := vitals.New(filepath.Join(cfg.DataDir, "dhtviz.db"))
	// The gauge callback runs once a minute, on the aggregator goroutine;
	// perMinute turns a cumulative counter into this minute's increase.
	last := map[string]uint64{}
	perMinute := func(v map[string]float64, key string, total uint64) {
		v[key] = float64(total - last[key])
		last[key] = total
	}
	acfg := agg.DefaultConfig()
	// The node table holds hashed node IDs, times, geo and client only.
	acfg.NodesFile = filepath.Join(cfg.DataDir, "nodes.snap")
	acfg.OwnID, acfg.HasOwnID = id, true
	aggregator := agg.New(acfg, bus, g, st, hub, func(now time.Time) map[string]float64 {
		v := vit.Sample(now)
		perMinute(v, "lookups_empty", node.LookupsEmpty())
		perMinute(v, "queries_limited", node.InboundLimited())
		perMinute(v, "queries_limited_ip", node.InboundLimitedPerIP())
		perMinute(v, "queries_limited_global", node.InboundLimitedGlobal())
		perMinute(v, "replies_malformed", node.MalformedReplies())
		perMinute(v, "metadata_dials_refused", fetcher.DialsRefused())
		perMinute(v, "frontier_evicted", crawl.FrontierEvicted())
		perMinute(v, "frontier_refused", crawl.FrontierRefused())
		perMinute(v, "pipeline_stale", pipe.Stale())
		perMinute(v, "pipeline_touch_dropped", pipe.TouchDropped())
		v["pipeline_wait_p50"] = pipe.WaitP50() // seconds, over the last minute
		v["pipeline_dropped"] = float64(pipe.Dropped())
		v["pipeline_queue"] = float64(pipe.QueueLen())
		v["pipeline_gated"] = float64(pipe.Gated())
		v["frontier"] = float64(crawl.FrontierLen())
		v["pipeline_sightings"] = float64(pipe.SightingsLen())
		v["pipeline_known"] = float64(pipe.KnownLen())
		v["pipeline_failed"] = float64(pipe.FailedLen())
		return v
	})
	// The startup safety sweep re-applies the current rules to rows stored by
	// older builds. HTTP answers /healthz from the start, but serves no store
	// data until the sweep is done, and the other components wait for it.
	swept := make(chan struct{})
	var sweptAt atomic.Int64 // unix nanoseconds; 0 while sweeping
	sweep := func(ctx context.Context) error {
		res, skipped, err := pipeline.SweepStore(ctx, st)
		if err != nil {
			if ctx.Err() != nil {
				return nil // shutting down mid-sweep
			}
			return fmt.Errorf("safety sweep: %w", err)
		}
		if skipped {
			slog.Info("safety sweep skipped: rules unchanged since last sweep")
		} else {
			slog.Info("safety sweep", "checked", res.Checked, "deleted", res.Deleted, "recategorized", res.Recategorized, "unmasked", res.Unmasked)
		}
		sweptAt.Store(time.Now().UnixNano())
		close(swept)
		<-ctx.Done()
		return nil
	}
	health := func(now time.Time) error {
		at := sweptAt.Load()
		if at == 0 {
			return nil // sweeping; nothing else has started yet
		}
		return checkHealth(now, time.Unix(0, at), healthSignals{
			AggTick: aggregator.LastTick(), StoreWrite: st.LastWrite(), CrawlQuery: crawl.LastQuery(),
		})
	}
	ready := func() bool { return sweptAt.Load() != 0 }
	sweptTime := func() time.Time {
		if at := sweptAt.Load(); at != 0 {
			return time.Unix(0, at)
		}
		return time.Time{}
	}
	server := api.New(api.Config{Addr: cfg.HTTPAddr, SearchPerMinute: cfg.SearchPerMinute, APIPerMinute: cfg.APIPerMinute, Health: health, Ready: ready, SweptAt: sweptTime, AdminAccess: adminAccess, Denylist: deny,
		PublicURL: cfg.PublicURL, Lookups: func(n int) []wire.LookupTrace { return lookupTraces(node.RecentLookups(n)) },
		// The node page shows caps and table fill only: never our node ID,
		// port or address (a BEP 42 ID is derived from the box's IP).
		Node: &api.NodeInfo{Version: buildVersion(), Started: time.Now(), Buckets: node.RoutingBuckets, BucketSize: routing.K,
			Config: wire.NodeConfig{PacketsPerSecond: cfg.PacketsPerSecond, InboundPerSecond: cfg.InboundPerSecond,
				InboundPerSourcePerSec: inboundPerIPPerSecond, QueriesPerSourcePerMin: perIPPerMinute,
				FetchConcurrency: cfg.FetchConcurrency, CrawlWorkers: cfg.CrawlWorkers}}},
		st, aggregator, hub, web.FS())
	srvRef.Store(server)
	// Keep aggregate traffic counters without writing visitor addresses.
	recorder := server.EnableTraffic(st, nil)

	slog.Info("starting", "version", buildVersion(), "port", cfg.Port, "bep42", pub.IsValid(), "pps", cfg.PacketsPerSecond, "http", cfg.HTTPAddr)
	// Any component stopping stops the process with an error, so systemd
	// restarts it. Shutdown runs stage by stage: first what takes in work
	// (HTTP, crawler), then the pipeline (which flushes pending last_seen
	// bumps), then the aggregator (which writes the partial minute), and the
	// UDP node that the others query through last.
	err = supervise(ctx, [][]component{
		{{"http", server.Run}, {"crawler", after(swept, crawl.Run)}},
		{{"safety sweep", sweep}, {"pipeline", after(swept, pipe.Run)}, {"denylist", after(swept, denyLoop)}, {"traffic", recorder.Run}},
		{{"aggregator", after(swept, aggregator.Run)}},
		{{"node", after(swept, node.Run)}},
	}, shutdownGrace)
	if errors.Is(err, errShutdownTimeout) {
		closeStore = false // a writer may still be running
	}
	return err
}

// lookupTraces converts finished lookups to their public form: ring slices
// only, never an ID or address.
func lookupTraces(in []dht.LookupTrace) []wire.LookupTrace {
	out := make([]wire.LookupTrace, 0, len(in))
	for _, t := range in {
		hops := make([]wire.LookupHop, len(t.Hops))
		for i, h := range t.Hops {
			hops[i] = wire.LookupHop{Slice: h.Slice, OK: h.OK}
		}
		out = append(out, wire.LookupTrace{At: t.At.Unix(), Target: t.Target, Hops: hops})
	}
	return out
}
