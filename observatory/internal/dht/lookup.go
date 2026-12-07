package dht

import (
	"context"
	"net/netip"
	"sort"
	"sync"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep33"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

const (
	lookupAlpha = 3
	lookupK     = 8
	// lookupMaxQueries caps the get_peers queries one lookup sends. Dead
	// candidates use it up too, so it leaves room to step past them.
	lookupMaxQueries = 32
	lookupRetry      = 100 * time.Millisecond // wait when every candidate is rate limited
	// lookupMaxWait caps the total time one lookup spends waiting for busy
	// IPs. Waits do not use up the query budget: under load the starting
	// nodes are often busy with other lookups, which says nothing about
	// whether the swarm exists.
	lookupMaxWait = 3 * time.Second
	// lookupMaxPeers caps the peers one lookup collects; the fetcher tries
	// only a handful, so a hostile responder gains nothing by sending more.
	lookupMaxPeers = 200
)

type candState uint8

const (
	candPending   candState = iota // not queried yet
	candQueried                    // query in flight
	candResponded                  // answered get_peers
	candFailed                     // timed out or returned an error
)

type candidate struct {
	krpc.NodeInfo
	state candState
}

// LookupHop is one query of a lookup, anonymised to the ring slice of the
// queried node's ID (never the ID or address), and whether it answered.
type LookupHop struct {
	Slice int
	OK    bool
}

// LookupTrace is a finished lookup as the replay shows it: the slice of the
// target and the slices of the nodes asked, in the order they were queried.
type LookupTrace struct {
	At     time.Time
	Target int
	Hops   []LookupHop
}

// traceKeep is how many finished lookups a node remembers.
const traceKeep = 16

// traceLog is a small ring of the latest finished lookups.
type traceLog struct {
	mu   sync.Mutex
	buf  [traceKeep]LookupTrace
	next int
	n    int
}

func (l *traceLog) add(t LookupTrace) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf[l.next] = t
	l.next = (l.next + 1) % traceKeep
	l.n = min(l.n+1, traceKeep)
}

// recent returns up to max finished lookups, newest first.
func (l *traceLog) recent(max int) []LookupTrace {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LookupTrace, 0, min(max, l.n))
	for i := 1; i <= l.n && len(out) < max; i++ {
		t := l.buf[(l.next-i+traceKeep)%traceKeep]
		t.Hops = append([]LookupHop(nil), t.Hops...)
		out = append(out, t)
	}
	return out
}

// RecentLookups returns up to max of the latest lookups that got at least one
// answer, newest first, as ring slices only (see LookupTrace).
func (n *Node) RecentLookups(max int) []LookupTrace { return n.traces.recent(max) }

// LookupResult is what an iterative get_peers lookup found.
type LookupResult struct {
	Peers      []netip.AddrPort
	Seeds      bep33.Bloom // union of BFsd
	Leech      bep33.Bloom // union of BFpe
	Responders int
	// Scraped reports whether any responder sent a valid BFsd or BFpe
	// filter. Without one the empty unions estimate to zero, which says
	// nothing about the swarm, so callers must not store those counts.
	Scraped bool
}

// Seeders and Leechers are BEP 33 estimates from untrusted filters, clamped
// to [0, bep33.MaxEstimate] so a hostile or saturated reply cannot inflate them.
func (r *LookupResult) Seeders() int  { return clampEstimate(r.Seeds.Estimate()) }
func (r *LookupResult) Leechers() int { return clampEstimate(r.Leech.Estimate()) }

func clampEstimate(v float64) int {
	if v != v || v < 0 { // NaN or negative
		return 0
	}
	return int(min(v, bep33.MaxEstimate))
}

// Lookup walks toward target with get_peers, starting from our routing table
// and the configured seed provider, collecting peers and (when scrape is set)
// BEP 33 swarm bloom filters. Every query goes through the node's per-IP
// limiter: a candidate whose IP is busy or over budget is skipped for that
// round and retried in a later one. Candidates that time out or error drop
// out, so the lookup ends only once the k closest nodes that answered have
// all been queried, or its query budget is spent. Non-routable candidates
// and peers are dropped unless the node allows private addresses.
func Lookup(ctx context.Context, n *Node, target krpc.ID, scrape bool) LookupResult {
	var (
		res     LookupResult
		mu      sync.Mutex
		cands   []*candidate
		seen    = map[netip.AddrPort]bool{}
		peerSet = map[netip.AddrPort]bool{}
		hops    []LookupHop
	)
	defer func() {
		if res.Responders == 0 {
			n.lookupsEmpty.Add(1)
			return
		}
		mu.Lock()
		n.traces.add(LookupTrace{At: time.Now(), Target: krpc.RingSlice(target), Hops: hops})
		mu.Unlock()
	}()
	add := func(c krpc.NodeInfo) {
		if c.ID == n.cfg.ID || !n.Allowed(c.Addr) || seen[c.Addr] {
			return
		}
		seen[c.Addr] = true
		cands = append(cands, &candidate{NodeInfo: c})
	}
	for _, c := range n.table.Closest(target, lookupK) {
		add(c)
	}
	if n.cfg.Seeds != nil {
		for _, c := range n.cfg.Seeds(target, lookupK) {
			add(c)
		}
	}
	sent, waited := 0, time.Duration(0)
	for sent < lookupMaxQueries {
		now := time.Now()
		mu.Lock()
		sort.Slice(cands, func(i, j int) bool { return krpc.Closer(target, cands[i].ID, cands[j].ID) })
		batch, open, limited := pickBatch(n, cands, now, lookupMaxQueries-sent)
		mu.Unlock()
		if ctx.Err() != nil {
			for _, c := range batch {
				n.ipl.Release(c.Addr.Addr())
			}
			break
		}
		if !open {
			break // the k closest live candidates have all answered
		}
		if len(batch) == 0 {
			if !limited || waited >= lookupMaxWait {
				break
			}
			waited += lookupRetry
			// Everything left is rate limited; give it a moment.
			select {
			case <-ctx.Done():
				return res
			case <-time.After(lookupRetry):
			}
			continue
		}
		sent += len(batch)
		var wg sync.WaitGroup
		for _, c := range batch {
			wg.Add(1)
			mu.Lock()
			hop := len(hops)
			hops = append(hops, LookupHop{Slice: krpc.RingSlice(c.ID)})
			mu.Unlock()
			go func() {
				defer wg.Done()
				args := map[string]any{"info_hash": target.Raw()}
				if scrape {
					args["scrape"] = int64(1)
				}
				resp, err := n.Query(ctx, c.Addr, "get_peers", args, nil)
				n.ipl.Release(c.Addr.Addr())
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					c.state = candFailed
					return
				}
				c.state = candResponded
				hops[hop].OK = true
				res.Responders++
				if vals, ok := krpc.List(resp.R, "values"); ok {
					for _, p := range krpc.DecodePeers(vals) {
						if len(res.Peers) >= lookupMaxPeers {
							break
						}
						if n.Allowed(p) && !peerSet[p] {
							peerSet[p] = true
							res.Peers = append(res.Peers, p)
						}
					}
				}
				if s, ok := krpc.Str(resp.R, "BFsd"); ok {
					if b, ok := bep33.FromString(s); ok {
						res.Seeds.Union(&b)
						res.Scraped = true
					}
				}
				if s, ok := krpc.Str(resp.R, "BFpe"); ok {
					if b, ok := bep33.FromString(s); ok {
						res.Leech.Union(&b)
						res.Scraped = true
					}
				}
				if s, ok := krpc.Str(resp.R, "nodes"); ok {
					if ns, err := krpc.DecodeNodes(s); err == nil {
						for _, x := range ns {
							add(x)
						}
					}
				}
			}()
		}
		wg.Wait()
	}
	return res
}

// pickBatch chooses the next candidates to query from cands, sorted closest
// first. Failed candidates do not count toward the k closest, so dead nodes
// are stepped over rather than ending the lookup. It returns up to
// min(alpha, budget) candidates whose IP slot it acquired, whether any of the
// k closest live candidates is still unqueried (open), and whether any was
// skipped because its IP is rate limited. When some of the k closest are
// limited, farther pending candidates fill the batch instead.
func pickBatch(n *Node, cands []*candidate, now time.Time, budget int) (batch []*candidate, open, limited bool) {
	want := min(lookupAlpha, budget)
	live := 0
	for _, c := range cands {
		if live >= lookupK {
			break
		}
		if c.state == candFailed {
			continue
		}
		live++
		if c.state != candPending {
			continue
		}
		open = true
		if len(batch) >= want {
			continue
		}
		if !n.ipl.TryAcquire(c.Addr.Addr(), now) {
			limited = true
			continue
		}
		c.state = candQueried
		batch = append(batch, c)
	}
	if !limited {
		return batch, open, limited
	}
	live = 0
	for _, c := range cands {
		if len(batch) >= want {
			break
		}
		if c.state == candFailed {
			continue
		}
		if live++; live <= lookupK || c.state != candPending {
			continue
		}
		if n.ipl.TryAcquire(c.Addr.Addr(), now) {
			c.state = candQueried
			batch = append(batch, c)
		}
	}
	return batch, open, limited
}

// LookupsEmpty counts lookups that ended with no node answering.
func (n *Node) LookupsEmpty() uint64 { return n.lookupsEmpty.Load() }

// RoutingBuckets returns the routing table's fill per bucket, indexed by
// shared-prefix length with our own ID.
func (n *Node) RoutingBuckets() []int { return n.table.BucketCounts() }
