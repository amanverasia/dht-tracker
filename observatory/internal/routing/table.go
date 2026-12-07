// Package routing holds the Kademlia routing table used to answer queries,
// and the tokens for get_peers/announce_peer.
package routing

import (
	"net/netip"
	"sort"
	"sync"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

const (
	K          = 8
	staleAfter = 15 * time.Minute
)

type entry struct {
	info     krpc.NodeInfo
	lastSeen time.Time
	fails    int // consecutive query timeouts since the last response
}

// Table is a k-bucket routing table indexed by shared-prefix length with self.
type Table struct {
	mu      sync.Mutex
	self    krpc.ID
	buckets [160][]entry
}

func New(self krpc.ID) *Table { return &Table{self: self} }

// Add inserts or refreshes a node that answered a query of ours, so n.Addr is
// verified (the reply came from the address we queried) and replaces any
// address stored for the ID. When the bucket is full, its stalest entry is
// replaced only if it has not been seen for staleAfter.
func (t *Table) Add(n krpc.NodeInfo, now time.Time) { t.add(n, now, true) }

// AddUnverified is Add for a node that only queried us. Its address is
// unverified, so it never replaces the address of a known entry: a spoofed
// query claiming a known ID from another address cannot redirect that entry.
// Callers should also require a BEP 42 valid ID.
func (t *Table) AddUnverified(n krpc.NodeInfo, now time.Time) { t.add(n, now, false) }

func (t *Table) add(n krpc.NodeInfo, now time.Time, verified bool) {
	if n.ID == t.self {
		return
	}
	i := krpc.CommonPrefixLen(t.self, n.ID)
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buckets[i]
	for j := range b {
		if b[j].info.ID == n.ID {
			if verified {
				b[j].info.Addr = n.Addr
				b[j].fails = 0
			} else if b[j].info.Addr != n.Addr {
				return
			}
			b[j].lastSeen = now
			return
		}
	}
	if len(b) < K {
		t.buckets[i] = append(b, entry{info: n, lastSeen: now})
		return
	}
	oldest := 0
	for j := range b {
		if b[j].lastSeen.Before(b[oldest].lastSeen) {
			oldest = j
		}
	}
	if now.Sub(b[oldest].lastSeen) > staleAfter {
		b[oldest] = entry{info: n, lastSeen: now}
	}
}

// Timeout records that a query to addr timed out and drops the node once it
// has failed maxFails times in a row without answering. It reports whether
// the node was removed. Unknown addresses are ignored.
func (t *Table) Timeout(addr netip.AddrPort, maxFails int) bool {
	var id krpc.ID
	found := false
	t.mu.Lock()
	for i := range t.buckets {
		for j := range t.buckets[i] {
			e := &t.buckets[i][j]
			if e.info.Addr != addr {
				continue
			}
			if e.fails++; e.fails >= maxFails {
				id, found = e.info.ID, true
			}
		}
	}
	t.mu.Unlock()
	if found {
		t.Remove(id)
	}
	return found
}

// Remove drops the node with the given ID, if present.
func (t *Table) Remove(id krpc.ID) {
	i := krpc.CommonPrefixLen(t.self, id)
	if i >= len(t.buckets) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buckets[i]
	for j := range b {
		if b[j].info.ID == id {
			t.buckets[i] = append(b[:j], b[j+1:]...)
			return
		}
	}
}

// Closest returns up to n nodes ordered by XOR distance to target. n <= 0
// returns nil.
func (t *Table) Closest(target krpc.ID, n int) []krpc.NodeInfo {
	if n <= 0 {
		return nil
	}
	t.mu.Lock()
	var all []krpc.NodeInfo
	for _, b := range t.buckets {
		for _, e := range b {
			all = append(all, e.info)
		}
	}
	t.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return krpc.Closer(target, all[i].ID, all[j].ID) })
	if len(all) > n {
		all = all[:n]
	}
	return all
}

func (t *Table) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, b := range t.buckets {
		n += len(b)
	}
	return n
}

// BucketCounts returns how many nodes each bucket holds, indexed by
// shared-prefix length with our own ID. It reveals fill only: no IDs, no
// addresses.
func (t *Table) BucketCounts() []int {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]int, len(t.buckets))
	for i, b := range t.buckets {
		out[i] = len(b)
	}
	return out
}
