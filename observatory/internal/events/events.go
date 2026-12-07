// Package events defines the crawler's telemetry events and a lossy bus.
package events

import (
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

type Kind uint8

const (
	QuerySent Kind = iota
	ResponseReceived
	QueryTimeout
	QueryReceived
	InfohashDiscovered
	TorrentFetched
	TorrentFailed
	Traffic
	NumKinds
)

var kindNames = [...]string{
	"query_sent", "response_received", "query_timeout", "query_received",
	"infohash_discovered", "torrent_fetched", "torrent_failed", "traffic",
}

func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// Event is one telemetry record. Which fields are set depends on Kind.
type Event struct {
	Kind    Kind
	At      time.Time
	Method  string         // KRPC query type
	NodeID  krpc.ID        // remote node
	Addr    netip.AddrPort // remote address; in-process only, never persisted or published
	Client  string         // KRPC "v" tag
	Latency time.Duration
	ErrCode int64 // KRPC error code when the reply was an error

	Referrer        krpc.ID // node that told us about NodeID
	HasReferrer     bool
	NodesReturned   int
	SamplesReturned int
	BEP51           bool

	Infohash krpc.ID
	Source   string // sample | get_peers | announce

	Name          string
	Size          int64
	Files         int
	Category      string
	Seeders       int
	Leechers      int
	Scraped       bool // Seeders and Leechers come from a BEP 33 scrape; false means unknown
	FetchDuration time.Duration
	Reason        string // failure reason: no_peers | refused | timeout | invalid

	BytesIn, BytesOut, PacketsIn, PacketsOut int64
}

// Bus is a buffered, lossy event channel: Emit never blocks.
type Bus struct {
	ch      chan Event
	dropped atomic.Uint64
}

func NewBus(size int) *Bus { return &Bus{ch: make(chan Event, size)} }

func (b *Bus) Emit(e Event) {
	select {
	case b.ch <- e:
	default:
		b.dropped.Add(1)
	}
}

func (b *Bus) C() <-chan Event { return b.ch }

func (b *Bus) Dropped() uint64 { return b.dropped.Load() }
