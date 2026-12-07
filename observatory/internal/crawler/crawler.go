// Package crawler discovers DHT nodes and harvests infohashes from them with
// BEP 51 sample_infohashes, falling back to find_node.
package crawler

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

type Config struct {
	Bootstrap       []string      // host:port routers
	Workers         int           // concurrent queries
	FrontierMax     int           // known-node cap
	Cooldown        time.Duration // minimum gap between queries to one node
	NoBEP51Cooldown time.Duration // gap for nodes without sample_infohashes
	MaxInterval     time.Duration // cap on node-advertised intervals
}

// Per-IP limits and the private-address filter are node-wide settings
// (dht.Config.PerIPPerMinute and AllowPrivate) so that the crawler and
// dht.Lookup share one budget.

func DefaultConfig() Config {
	return Config{
		Bootstrap: []string{
			"router.bittorrent.com:6881",
			"dht.transmissionbt.com:6881",
			"router.utorrent.com:6881",
			"dht.libtorrent.org:25401",
		},
		Workers:         256,
		FrontierMax:     500_000,
		Cooldown:        5 * time.Minute,
		NoBEP51Cooldown: 30 * time.Minute,
		MaxInterval:     6 * time.Hour,
	}
}

// Sink receives every sampled infohash. For "sample" hashes, from is not the
// node's self-reported ID (free to forge) but ReporterKey of the address that
// answered, so a distinct-reporters gate counts network neighbourhoods.
type Sink func(ih krpc.ID, source string, from krpc.ID)

// maxSamplesPerReply caps how many infohashes one sample_infohashes reply may
// contribute; BEP 51 replies carry at most 20 or so in practice.
const maxSamplesPerReply = 100

// ReporterKey identifies who reported something by network position: the /24
// of a public IPv4 address or the /64 of a public IPv6 one, laid out like an
// ID. Non-public addresses only occur in tests, where many nodes share one
// host, so they are keyed by full address and port.
func ReporterKey(ap netip.AddrPort) krpc.ID {
	var k krpc.ID
	ip := ap.Addr().Unmap()
	if ip.Is4() && !krpc.Routable(ip) {
		a := ip.As16()
		copy(k[1:], a[:])
		k[17], k[18] = byte(ap.Port()>>8), byte(ap.Port())
		return k
	}
	if ip.Is4() {
		a := ip.As4()
		k[0] = 4
		copy(k[1:], a[:3])
	} else {
		a := ip.As16()
		k[0] = 6
		copy(k[1:], a[:8])
	}
	return k
}

// recentGood is how many recently responsive nodes Seeds picks from.
const recentGood = 2048

type Crawler struct {
	cfg  Config
	node *dht.Node
	sink Sink
	f    *frontier

	goodMu sync.Mutex
	good   []krpc.NodeInfo // ring of recently responsive nodes
	goodI  int

	lastQuery  atomic.Int64  // unix nanoseconds of the last query sent
	ipDeferred atomic.Uint64 // visits put off because the per-IP budget said no
}

// IPDeferred counts visits the crawler put off because the node's per-IP
// limiter refused them.
func (c *Crawler) IPDeferred() uint64 { return c.ipDeferred.Load() }

// LastQuery is when the crawler last sent a query, or the zero time if it
// has not yet. /healthz uses it to notice a stalled crawler.
func (c *Crawler) LastQuery() time.Time {
	if n := c.lastQuery.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func New(cfg Config, node *dht.Node, sink Sink) *Crawler {
	return &Crawler{cfg: cfg, node: node, sink: sink, f: newFrontier(cfg.FrontierMax)}
}

// Learn adds a node to the frontier. Port-zero, non-routable (unless the node
// allows private addresses) and self entries are ignored. Safe to call from
// any goroutine.
func (c *Crawler) Learn(n krpc.NodeInfo, referrer *krpc.ID) {
	if !c.node.Allowed(n.Addr) || n.ID == c.node.ID() {
		return
	}
	c.f.add(n, referrer, time.Now())
}

func (c *Crawler) markGood(n krpc.NodeInfo) {
	c.goodMu.Lock()
	defer c.goodMu.Unlock()
	if len(c.good) < recentGood {
		c.good = append(c.good, n)
		return
	}
	c.good[c.goodI] = n
	c.goodI = (c.goodI + 1) % recentGood
}

// Seeds returns up to n recently responsive nodes closest to target. It is
// meant as the dht.Config.Seeds provider so lookups start from more than our
// routing table.
func (c *Crawler) Seeds(target krpc.ID, n int) []krpc.NodeInfo {
	if n <= 0 {
		return nil
	}
	c.goodMu.Lock()
	all := slices.Clone(c.good)
	c.goodMu.Unlock()
	slices.SortFunc(all, func(a, b krpc.NodeInfo) int {
		switch {
		case krpc.Closer(target, a.ID, b.ID):
			return -1
		case krpc.Closer(target, b.ID, a.ID):
			return 1
		}
		return 0
	})
	return all[:min(n, len(all))]
}

func (c *Crawler) FrontierLen() int { return c.f.len() }

// FrontierEvicted counts nodes evicted from the full frontier to admit new
// ones; FrontierRefused counts new nodes turned away because nothing in the
// full frontier was worth evicting.
func (c *Crawler) FrontierEvicted() uint64 { return c.f.evicted.Load() }
func (c *Crawler) FrontierRefused() uint64 { return c.f.refused.Load() }

func (c *Crawler) Run(ctx context.Context) error {
	work := make(chan *entry)
	var wg sync.WaitGroup
	for i := 0; i < c.cfg.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for e := range work {
				c.visit(ctx, e)
			}
		}()
	}
	defer func() {
		close(work)
		wg.Wait()
	}()
	go c.bootstrapLoop(ctx)

	for {
		now := time.Now()
		e, wait := c.f.pop(now)
		if e == nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(wait):
			case <-c.f.wake:
			}
			continue
		}
		if !c.node.IPLimiter().TryAcquire(e.info.Addr.Addr(), now) {
			c.ipDeferred.Add(1)
			c.f.requeue(e, now.Add(5*time.Second))
			continue
		}
		select {
		case work <- e:
		case <-ctx.Done():
			return nil
		}
	}
}

func (c *Crawler) visit(ctx context.Context, e *entry) {
	defer c.node.IPLimiter().Release(e.info.Addr.Addr())
	method := "sample_infohashes"
	if e.noBEP51 {
		method = "find_node"
	}
	var ref *krpc.ID
	if e.hasRef {
		r := e.referrer
		ref = &r
	}
	c.lastQuery.Store(time.Now().UnixNano())
	resp, err := c.node.Query(ctx, e.info.Addr, method, map[string]any{"target": krpc.RandomID().Raw()}, ref)
	now := time.Now()
	var kerr *krpc.Error
	switch {
	case err == nil:
	case errors.As(err, &kerr) && kerr.Code == krpc.ErrMethodUnknown && method == "sample_infohashes":
		// Only "method unknown" means no BEP 51; other errors are failures.
		e.noBEP51 = true
		c.f.requeue(e, now)
		return
	case ctx.Err() != nil:
		return
	default:
		e.fails++
		if e.fails >= 2 {
			c.f.remove(e)
			return
		}
		c.f.requeue(e, now.Add(c.cfg.Cooldown))
		return
	}

	e.fails = 0
	e.info.ID = resp.From.ID
	c.markGood(e.info)
	id := resp.From.ID
	if s, ok := krpc.Str(resp.R, "nodes"); ok {
		if nodes, err := krpc.DecodeNodes(s); err == nil {
			for _, n := range nodes {
				c.Learn(n, &id)
			}
		}
	}
	next := c.cfg.NoBEP51Cooldown
	if method == "sample_infohashes" {
		if s, ok := krpc.Str(resp.R, "samples"); ok {
			reporter := ReporterKey(e.info.Addr)
			for i := 0; i+20 <= len(s) && i/20 < maxSamplesPerReply; i += 20 {
				var ih krpc.ID
				copy(ih[:], s[i:i+20])
				c.sink(ih, "sample", reporter)
			}
			if len(s) >= 20 {
				e.idle = 0
			} else {
				e.idle++
			}
			next = c.cfg.Cooldown
			if iv, ok := krpc.Int(resp.R, "interval"); ok {
				if d := time.Duration(iv) * time.Second; d > next {
					next = min(d, c.cfg.MaxInterval)
				}
			}
		} else {
			e.noBEP51 = true
		}
	}
	c.f.requeue(e, now.Add(next))
}

func (c *Crawler) bootstrapLoop(ctx context.Context) {
	c.bootstrap(ctx)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if c.f.len() == 0 {
				c.bootstrap(ctx)
			}
		}
	}
}

func (c *Crawler) bootstrap(ctx context.Context) {
	for _, hp := range c.cfg.Bootstrap {
		for _, ap := range resolve(ctx, hp) {
			go func() {
				resp, err := c.node.Query(ctx, ap, "find_node", map[string]any{"target": c.node.ID().Raw()}, nil)
				if err != nil {
					return
				}
				id := resp.From.ID
				c.Learn(resp.From, nil)
				if s, ok := krpc.Str(resp.R, "nodes"); ok {
					if nodes, err := krpc.DecodeNodes(s); err == nil {
						for _, n := range nodes {
							c.Learn(n, &id)
						}
					}
				}
			}()
		}
	}
}

func resolve(ctx context.Context, hostport string) []netip.AddrPort {
	if ap, err := netip.ParseAddrPort(hostport); err == nil {
		return []netip.AddrPort{ap}
	}
	host, portStr, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		return nil
	}
	out := make([]netip.AddrPort, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, netip.AddrPortFrom(a.Unmap(), uint16(port)))
	}
	return out
}
