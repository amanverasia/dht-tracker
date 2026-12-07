package api

import (
	"context"
	"net/http"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// NodeInfo is what the process tells the "About this node" page about itself:
// the configured caps and the routing table's fill. It deliberately has no
// node ID, port or address: a BEP 42 node ID is derived from the box's IP.
type NodeInfo struct {
	Version string
	Started time.Time
	Config  wire.NodeConfig
	// Buckets returns the routing table's fill by shared-prefix length.
	Buckets    func() []int
	BucketSize int // k: how many nodes a bucket holds
}

// nodeWindow is the span the node page's recent figures cover.
const nodeWindow = 10 * time.Minute

var nodeMetrics = []string{
	"packets_out", "packets_in", "queries_sent", "response_rate",
	"queries_limited", "queries_limited_ip", "queries_limited_global", "replies_malformed", "metadata_dials_refused",
	"frontier", "pipeline_queue", "pipeline_wait_p50", "pipeline_gated", "pipeline_sightings", "goroutines",
}

func (s *Server) buildNode(ctx context.Context) (any, error) {
	now := time.Now()
	m, err := s.st.LatestMetrics(ctx, nodeMetrics, now.Add(-nodeWindow))
	if err != nil {
		return nil, err
	}
	out := wire.NodeStatus{At: now.Unix(), Table: wire.TableStatus{Buckets: []wire.BucketFill{}}}
	// perSec turns a per-minute counter's recent sum into a per-second rate.
	perSec := func(k string) float64 {
		if n := m[k].N; n > 0 {
			return m[k].Sum / (float64(n) * 60)
		}
		return 0
	}
	out.Rates = wire.NodeRates{PacketsOutPerSec: perSec("packets_out"), PacketsInPerSec: perSec("packets_in"),
		QueriesPerSec: perSec("queries_sent"), ResponseRate: m["response_rate"].Last}
	out.Dropped = wire.NodeDrops{WindowMinutes: int(nodeWindow / time.Minute), InboundLimited: m["queries_limited"].Sum,
		InboundLimitedPerSource: m["queries_limited_ip"].Sum, InboundLimitedAll: m["queries_limited_global"].Sum,
		MalformedReplies: m["replies_malformed"].Sum, DialsRefused: m["metadata_dials_refused"].Sum}
	out.Queues = wire.NodeQueues{Frontier: m["frontier"].Last, Fetch: m["pipeline_queue"].Last, FetchWait: m["pipeline_wait_p50"].Last,
		Gated: m["pipeline_gated"].Last, Sightings: m["pipeline_sightings"].Last, Goroutines: m["goroutines"].Last}
	if n := s.cfg.Node; n != nil {
		out.Version = n.Version
		out.Config = n.Config
		if !n.Started.IsZero() {
			out.UptimeS = now.Sub(n.Started).Seconds()
		}
		out.Table.Capacity = n.BucketSize
		if n.Buckets != nil {
			counts := n.Buckets()
			last := -1
			for i, c := range counts {
				out.Table.Size += c
				if c > 0 {
					last = i
				}
			}
			for i := 0; i <= last; i++ {
				out.Table.Buckets = append(out.Table.Buckets, wire.BucketFill{Prefix: i, Count: counts[i]})
			}
		}
	}
	return out, nil
}

// handleNode serves the politeness page: configured caps beside what the
// node did over the last ten minutes, from the per-minute metrics.
func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, s.short, "node", "public, max-age=30", s.buildNode)
}
