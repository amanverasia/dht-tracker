package agg

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

var metricBases = map[string]bool{
	"queries_sent": true, "queries_received": true, "responses": true, "errors": true, "timeouts": true,
	"response_rate": true, "latency_p50": true, "latency_p90": true, "latency_p99": true,
	"nodes_alive": true, "nodes_new": true, "nodes_seen_48h": true, "bep51_pct": true, "bep42_pct": true,
	"infohashes": true, "metadata_fetched": true, "metadata_failed": true, "fetch_time_p50": true,
	"bus_dropped": true, "pipeline_dropped": true, "pipeline_queue": true, "pipeline_gated": true, "frontier": true,
	"lookups_empty": true, "queries_limited": true, "queries_limited_ip": true, "queries_limited_global": true,
	"replies_malformed": true, "metadata_dials_refused": true, "frontier_evicted": true, "frontier_refused": true,
	"pipeline_wait_p50": true, "pipeline_stale": true, "pipeline_touch_dropped": true,
	"pipeline_sightings": true, "pipeline_known": true, "pipeline_failed": true,
	"bytes_in": true, "bytes_out": true, "packets_in": true, "packets_out": true,
	"cpu_pct": true, "rss_bytes": true, "db_bytes": true, "goroutines": true, "uptime_s": true,
}

var metricSubs = map[string]map[string]bool{
	"queries_sent":     {"ping": true, "find_node": true, "get_peers": true, "announce_peer": true, "sample_infohashes": true, "other": true},
	"queries_received": {"ping": true, "find_node": true, "get_peers": true, "announce_peer": true, "sample_infohashes": true, "other": true},
	"infohashes":       {"sample": true, "get_peers": true, "announce": true, "other": true},
	"metadata_failed":  {"no_peers": true, "refused": true, "timeout": true, "invalid": true, "blocked": true, "other": true},
}

// KnownMetric reports whether key is a metric the aggregator can produce.
func KnownMetric(key string) bool {
	base, sub, hasSub := strings.Cut(key, ".")
	if !metricBases[base] {
		return false
	}
	if !hasSub {
		return true
	}
	return metricSubs[base][sub]
}

func percentiles(xs []float64, qs ...float64) []float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	out := make([]float64, len(qs))
	for i, q := range qs {
		idx := int(math.Ceil(q*float64(len(s)))) - 1
		out[i] = s[max(0, min(idx, len(s)-1))]
	}
	return out
}

// FlushMinute writes this minute's metrics, evicts expired nodes and rolls the
// hourly funnel window.
func (a *Aggregator) FlushMinute(ctx context.Context, now time.Time) {
	a.evictNodes(now.Add(-a.cfg.NodeTTL).Unix())
	vals := make(map[string]float64, len(a.counters)+24)
	// Every base with sub-keys also gets its total under the bare name, so
	// each key KnownMetric accepts has data; zero totals are written too.
	for base := range metricSubs {
		vals[base] = 0
	}
	for k, v := range a.counters {
		vals[k] = v
		if base, _, ok := strings.Cut(k, "."); ok && metricSubs[base] != nil {
			vals[base] += v
		}
	}
	sent, infohashes := vals["queries_sent"], vals["infohashes"]
	if sent > 0 {
		vals["response_rate"] = a.counters["responses"] / sent
	}
	if len(a.latencies) > 0 {
		p := percentiles(a.latencies, 0.5, 0.9, 0.99)
		vals["latency_p50"], vals["latency_p90"], vals["latency_p99"] = p[0], p[1], p[2]
	}
	if len(a.fetchMs) > 0 {
		vals["fetch_time_p50"] = percentiles(a.fetchMs, 0.5)[0]
	}
	vals["nodes_alive"] = float64(a.alive)
	vals["nodes_new"] = float64(a.newNodes)
	vals["nodes_seen_48h"] = float64(len(a.nodes))
	if a.alive > 0 {
		vals["bep51_pct"] = 100 * float64(a.bep51Alive) / float64(a.alive)
		vals["bep42_pct"] = 100 * float64(a.bep42Alive) / float64(a.alive)
	}
	if a.bus != nil {
		d := a.bus.Dropped()
		vals["bus_dropped"] = float64(d - a.busDropped)
		a.busDropped = d
	}
	if a.vitals != nil {
		for k, v := range a.vitals(now) {
			vals[k] = v
		}
	}
	if a.st != nil {
		if err := a.st.WriteMetrics(ctx, now.Truncate(time.Minute), vals); err != nil && ctx.Err() == nil {
			slog.Warn("write metrics failed", "err", err)
		}
	}
	slog.Info("crawl", "queries_sent", int(sent), "responses", int(a.counters["responses"]), "nodes_alive", a.alive,
		"nodes_seen", len(a.nodes), "infohashes", int(infohashes), "fetched", int(a.counters["metadata_fetched"]),
		"torrents", a.window.Count)

	a.counters = map[string]float64{}
	a.latencies, a.latN, a.fetchMs, a.fetchN, a.newNodes = nil, 0, nil, 0, 0
	a.hourI = (a.hourI + 1) % len(a.hour)
	a.hour[a.hourI] = wire.Funnel{}
}
