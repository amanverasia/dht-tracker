// Package dht implements a Mainline DHT node: UDP transport, outgoing queries
// with transaction tracking, and answers to incoming queries.
package dht

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/iplimit"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/routing"
)

var (
	ErrTimeout = errors.New("dht: query timed out")
	ErrClosed  = errors.New("dht: node closed")
	// ErrFiltered means the destination is not a public unicast address and
	// Config.AllowPrivate is off.
	ErrFiltered = errors.New("dht: address not allowed")
)

type Config struct {
	Addr             string        // UDP listen address, e.g. ":6900"
	ID               krpc.ID       // our node ID
	Version          string        // KRPC "v" field
	PacketsPerSecond int           // outbound query rate; 0 = unlimited
	Timeout          time.Duration // per-query timeout; default 5s

	// PerIPPerMinute is the per-IP query budget shared by every caller that
	// honours IPLimiter (the crawler and Lookup): at most one outstanding
	// query per IP and this many per minute. 0 = unlimited.
	PerIPPerMinute int
	// AllowPrivate lets the node talk to and learn private, loopback and
	// reserved addresses. Off in production; tests on loopback turn it on.
	AllowPrivate bool
	// Seeds optionally supplies extra starting nodes for Lookup, beyond our
	// routing table (e.g. recently responsive nodes known to the crawler).
	Seeds func(target krpc.ID, n int) []krpc.NodeInfo

	// Inbound query limits, applied before a query is handled. Queries over
	// a limit are dropped without a reply, so a spoofed source cannot use us
	// as an amplifier, flood the pipeline or pollute node statistics. Each
	// source IP gets InboundPerIPPerSecond with bursts of InboundPerIPBurst,
	// and all sources together get InboundPerSecond with bursts of
	// InboundBurst. 0 = unlimited; a zero burst defaults to the rate.
	InboundPerIPPerSecond float64
	InboundPerIPBurst     int
	InboundPerSecond      float64
	InboundBurst          int
}

// Hooks connect the node to the rest of the system. All are optional and
// must return quickly: they run on the UDP read loop.
type Hooks struct {
	OnInfohash func(ih krpc.ID, source string, from krpc.NodeInfo) // incoming get_peers/announce_peer
	OnNode     func(n krpc.NodeInfo)                               // a node that queried us
	Samples    func(max int) ([]krpc.ID, int)                      // our sample_infohashes answer and total count
	PeersFor   func(ih krpc.ID) []netip.AddrPort                   // get_peers "values" (tests only)
}

type Response struct {
	From    krpc.NodeInfo
	R       map[string]any
	Latency time.Duration
}

const (
	// maxTableFails is how many consecutive query timeouts drop a node from
	// the routing table.
	maxTableFails = 3
	// readBackoff grows with each consecutive UDP read error, up to
	// maxReadBackoff.
	readBackoff    = 50 * time.Millisecond
	maxReadBackoff = time.Second
)

type call struct {
	to   netip.AddrPort
	done chan *krpc.Msg
}

type Node struct {
	cfg     Config
	conn    *net.UDPConn
	table   *routing.Table
	tokens  *routing.Tokens
	bus     *events.Bus
	hooks   Hooks
	limiter *rate.Limiter
	ipl     *iplimit.Limiter

	mu      sync.Mutex
	pending map[string]*call

	bytesIn, bytesOut, pktsIn, pktsOut atomic.Int64
	lookupsEmpty                       atomic.Uint64
	inboundLimitedIP                   atomic.Uint64
	inboundLimitedGlobal               atomic.Uint64
	malformedReplies                   atomic.Uint64
	in                                 *inbound
	traces                             traceLog

	closed    chan struct{}
	closeOnce sync.Once
}

func Listen(cfg Config, bus *events.Bus, hooks Hooks) (*Node, error) {
	addr, err := net.ResolveUDPAddr("udp4", cfg.Addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetReadBuffer(4 << 20)
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	lim := rate.NewLimiter(rate.Inf, 0)
	if cfg.PacketsPerSecond > 0 {
		lim = rate.NewLimiter(rate.Limit(cfg.PacketsPerSecond), cfg.PacketsPerSecond/10+1)
	}
	return &Node{
		cfg:     cfg,
		conn:    conn,
		table:   routing.New(cfg.ID),
		tokens:  routing.NewTokens(time.Now()),
		bus:     bus,
		hooks:   hooks,
		limiter: lim,
		ipl:     iplimit.New(cfg.PerIPPerMinute),
		in:      newInbound(cfg),
		pending: map[string]*call{},
		closed:  make(chan struct{}),
	}, nil
}

func (n *Node) ID() krpc.ID           { return n.cfg.ID }
func (n *Node) Table() *routing.Table { return n.table }

// IPLimiter is the node-wide per-IP budget; callers that pick their own
// destinations must TryAcquire before Query and Release afterwards.
func (n *Node) IPLimiter() *iplimit.Limiter { return n.ipl }

// Allowed reports whether ap may be contacted or learned under the node's
// AllowPrivate setting.
func (n *Node) Allowed(ap netip.AddrPort) bool { return krpc.Allowed(ap, n.cfg.AllowPrivate) }

func (n *Node) LocalAddr() netip.AddrPort {
	ap := n.conn.LocalAddr().(*net.UDPAddr).AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func (n *Node) Close() error {
	var err error
	n.closeOnce.Do(func() {
		close(n.closed)
		err = n.conn.Close()
	})
	return err
}

// Run reads packets until ctx is cancelled or the node is closed.
func (n *Node) Run(ctx context.Context) error {
	go func() {
		select {
		case <-ctx.Done():
			n.Close()
		case <-n.closed:
		}
	}()
	go n.trafficLoop()
	buf := make([]byte, 65536)
	var readErrs time.Duration
	for {
		sz, from, err := n.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			select {
			case <-n.closed:
				return nil
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			// A persistent read error must not become a busy loop.
			readErrs++
			select {
			case <-n.closed:
				return nil
			case <-time.After(min(readErrs*readBackoff, maxReadBackoff)):
			}
			continue
		}
		readErrs = 0
		n.bytesIn.Add(int64(sz))
		n.pktsIn.Add(1)
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		msg, err := krpc.Parse(buf[:sz])
		if err != nil {
			continue
		}
		switch msg.Y {
		case "q":
			switch n.in.allow(from.Addr(), time.Now()) {
			case limitedPerIP:
				n.inboundLimitedIP.Add(1)
				continue
			case limitedGlobal:
				n.inboundLimitedGlobal.Add(1)
				continue
			}
			n.handleQuery(msg, from)
		case "r", "e":
			n.handleReply(msg, from)
		}
	}
}

func (n *Node) handleReply(msg *krpc.Msg, from netip.AddrPort) {
	n.mu.Lock()
	c, ok := n.pending[msg.T]
	if ok && c.to == from {
		delete(n.pending, msg.T)
	} else {
		ok = false
	}
	n.mu.Unlock()
	if ok {
		c.done <- msg
	}
}

// newTxLocked returns a random transaction ID not used by any pending call, so
// an off-path attacker cannot guess one. n.mu must be held.
func (n *Node) newTxLocked() string {
	var b [4]byte
	for {
		if _, err := rand.Read(b[:]); err != nil {
			panic(err) // crypto/rand does not fail on supported platforms
		}
		if _, used := n.pending[string(b[:])]; !used {
			return string(b[:])
		}
	}
}

func (n *Node) send(m *krpc.Msg, to netip.AddrPort) error {
	b, err := m.Encode()
	if err != nil {
		return err
	}
	if _, err := n.conn.WriteToUDPAddrPort(b, to); err != nil {
		return err
	}
	n.bytesOut.Add(int64(len(b)))
	n.pktsOut.Add(1)
	return nil
}

// Query sends a KRPC query and waits for its reply. args gets our "id" added.
// A KRPC error reply is returned as a *krpc.Error.
func (n *Node) Query(ctx context.Context, to netip.AddrPort, method string, args map[string]any, referrer *krpc.ID) (*Response, error) {
	if !n.Allowed(to) {
		return nil, ErrFiltered
	}
	if err := n.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	args["id"] = n.cfg.ID.Raw()
	c := &call{to: to, done: make(chan *krpc.Msg, 1)}
	n.mu.Lock()
	t := n.newTxLocked()
	n.pending[t] = c
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.pending, t)
		n.mu.Unlock()
	}()
	sent := time.Now()
	if err := n.send(&krpc.Msg{T: t, Y: "q", Q: method, A: args, V: n.cfg.Version}, to); err != nil {
		return nil, err
	}
	n.bus.Emit(events.Event{Kind: events.QuerySent, At: sent, Method: method, Addr: to})

	timer := time.NewTimer(n.cfg.Timeout)
	defer timer.Stop()
	select {
	case msg := <-c.done:
		lat := time.Since(sent)
		ev := events.Event{Kind: events.ResponseReceived, At: time.Now(), Method: method, Addr: to, Client: msg.V, Latency: lat}
		if referrer != nil {
			ev.Referrer, ev.HasReferrer = *referrer, true
		}
		if msg.Y == "e" {
			kerr := msg.Err()
			ev.ErrCode = kerr.Code
			n.bus.Emit(ev)
			return nil, kerr
		}
		id, ok := msg.SenderID()
		if !ok {
			n.malformedReplies.Add(1)
			return nil, krpc.ErrMalformed
		}
		ev.NodeID = id
		if s, ok := krpc.Str(msg.R, "nodes"); ok {
			ev.NodesReturned = len(s) / 26
		}
		if s, ok := krpc.Str(msg.R, "samples"); ok {
			ev.SamplesReturned = len(s) / 20
			ev.BEP51 = true
		}
		n.bus.Emit(ev)
		from := krpc.NodeInfo{ID: id, Addr: to}
		n.table.Add(from, time.Now())
		return &Response{From: from, R: msg.R, Latency: lat}, nil
	case <-timer.C:
		n.bus.Emit(events.Event{Kind: events.QueryTimeout, At: time.Now(), Method: method, Addr: to})
		n.table.Timeout(to, maxTableFails)
		return nil, ErrTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-n.closed:
		return nil, ErrClosed
	}
}

func (n *Node) trafficLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var lastIn, lastOut, lastPIn, lastPOut int64
	for tick := 1; ; tick++ {
		select {
		case <-n.closed:
			return
		case now := <-t.C:
			if tick%60 == 0 {
				n.ipl.Sweep(now)
			}
			in, out, pin, pout := n.bytesIn.Load(), n.bytesOut.Load(), n.pktsIn.Load(), n.pktsOut.Load()
			n.bus.Emit(events.Event{Kind: events.Traffic, At: now,
				BytesIn: in - lastIn, BytesOut: out - lastOut, PacketsIn: pin - lastPIn, PacketsOut: pout - lastPOut})
			lastIn, lastOut, lastPIn, lastPOut = in, out, pin, pout
		}
	}
}
