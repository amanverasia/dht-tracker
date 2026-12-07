package crawler

import (
	"container/heap"
	"math/rand/v2"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

type entry struct {
	info     krpc.NodeInfo
	referrer krpc.ID
	hasRef   bool
	next     time.Time
	fails    int
	noBEP51  bool
	idle     int       // consecutive answered visits that yielded no samples
	added    time.Time // when the entry joined the frontier
	index    int       // heap position; -1 while in flight
}

type entryHeap []*entry

func (h entryHeap) Len() int           { return len(h) }
func (h entryHeap) Less(i, j int) bool { return h[i].next.Before(h[j].next) }
func (h entryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *entryHeap) Push(x any)        { e := x.(*entry); e.index = len(*h); *h = append(*h, e) }
func (h *entryHeap) Pop() any {
	old := *h
	e := old[len(old)-1]
	*h = old[:len(old)-1]
	e.index = -1
	return e
}

// frontier holds every node we know, keyed by address, ordered by when each
// is next due for a query.
type frontier struct {
	mu    sync.Mutex
	byKey map[netip.AddrPort]*entry
	h     entryHeap
	max   int
	wake  chan struct{} // signalled when an entry is pushed, so Run need not sleep out a stale wait

	evicted, refused atomic.Uint64 // nodes evicted to admit others; nodes turned away while full
}

const (
	// frontierEvictSample is how many random entries a full frontier looks
	// at to find one to evict.
	frontierEvictSample = 16
	// frontierIdleEvict is how many answered visits in a row without samples
	// make an entry evictable.
	frontierIdleEvict = 3
	// frontierRefreshAge makes any entry evictable once it has been in the
	// frontier this long, so a full frontier keeps turning over instead of
	// cycling through the same nodes (and their repeating samples) for good.
	frontierRefreshAge = 6 * time.Hour
)

func newFrontier(max int) *frontier {
	return &frontier{byKey: map[netip.AddrPort]*entry{}, max: max, wake: make(chan struct{}, 1)}
}

func (f *frontier) add(n krpc.NodeInfo, ref *krpc.ID, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.byKey[n.Addr]; ok {
		return
	}
	if len(f.byKey) >= f.max {
		victim := f.victim(now)
		if victim == nil {
			f.refused.Add(1)
			return
		}
		heap.Remove(&f.h, victim.index)
		delete(f.byKey, victim.info.Addr)
		f.evicted.Add(1)
	}
	e := &entry{info: n, next: now, added: now}
	if ref != nil {
		e.referrer, e.hasRef = *ref, true
	}
	f.byKey[n.Addr] = e
	heap.Push(&f.h, e)
	f.signal()
}

// victim picks an entry to evict from a full frontier: from a window of
// queued entries starting at a random heap position, the one least worth
// keeping. Nodes without BEP 51 go first, then failing ones, then idle ones,
// then any past frontierRefreshAge, oldest first within each. Entries in
// flight are not in the heap and so are never picked. It returns nil when no
// entry in the window is evictable: a known productive node is worth more
// than an unknown one.
func (f *frontier) victim(now time.Time) *entry {
	n := len(f.h)
	if n == 0 {
		return nil
	}
	var best *entry
	bestRank := -1
	start := rand.IntN(n)
	for i := range min(frontierEvictSample, n) {
		e := f.h[(start+i)%n]
		r := evictRank(e, now)
		if r < 0 {
			continue
		}
		if r > bestRank || (r == bestRank && e.added.Before(best.added)) {
			best, bestRank = e, r
		}
	}
	return best
}

// evictRank orders entries by how readily they are evicted; -1 means keep.
func evictRank(e *entry, now time.Time) int {
	switch {
	case e.noBEP51:
		return 3
	case e.fails > 0:
		return 2
	case e.idle >= frontierIdleEvict:
		return 1
	case now.Sub(e.added) >= frontierRefreshAge:
		return 0
	}
	return -1
}

// signal wakes a Run loop waiting in pop without ever blocking.
func (f *frontier) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// pop returns the next due entry, or nil and how long to wait.
func (f *frontier) pop(now time.Time) (*entry, time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.h) == 0 {
		return nil, 100 * time.Millisecond
	}
	if wait := f.h[0].next.Sub(now); wait > 0 {
		return nil, min(wait, time.Second)
	}
	return heap.Pop(&f.h).(*entry), 0
}

func (f *frontier) requeue(e *entry, next time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e.next = next
	heap.Push(&f.h, e)
	f.signal()
}

func (f *frontier) remove(e *entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.byKey, e.info.Addr)
}

func (f *frontier) len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.byKey)
}
