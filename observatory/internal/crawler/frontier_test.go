package crawler

import (
	"context"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht/dhttest"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func nodeAt(i int) krpc.NodeInfo {
	return krpc.NodeInfo{ID: krpc.RandomID(), Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{1, 0, byte(i >> 8), byte(i)}), 6881)}
}

// fill adds n nodes and lets mark adjust each entry.
func fill(f *frontier, n int, now time.Time, mark func(i int, e *entry)) {
	for i := 0; i < n; i++ {
		info := nodeAt(i)
		f.add(info, nil, now)
		if mark != nil {
			mark(i, f.byKey[info.Addr])
		}
	}
}

func (f *frontier) has(ap netip.AddrPort) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.byKey[ap]
	return ok
}

func TestFullFrontierEvictsNodesWithoutBEP51(t *testing.T) {
	now := time.Now()
	f := newFrontier(4)
	fill(f, 4, now, func(i int, e *entry) { e.noBEP51 = i == 2 })
	newcomer := nodeAt(100)
	f.add(newcomer, nil, now)
	if !f.has(newcomer.Addr) || f.len() != 4 {
		t.Fatalf("newcomer admitted=%v len=%d, want admitted at len 4", f.has(newcomer.Addr), f.len())
	}
	if f.has(nodeAt(2).Addr) {
		t.Fatal("the non-BEP51 node should have been the one evicted")
	}
	if f.evicted.Load() != 1 || f.refused.Load() != 0 {
		t.Fatalf("evicted=%d refused=%d", f.evicted.Load(), f.refused.Load())
	}
}

func TestFullFrontierEvictsFailingIdleOrStaleNodes(t *testing.T) {
	now := time.Now()
	for name, mark := range map[string]func(*entry){
		"failing": func(e *entry) { e.fails = 1 },
		"idle":    func(e *entry) { e.idle = frontierIdleEvict },
		"stale":   func(e *entry) { e.added = now.Add(-frontierRefreshAge - time.Minute) },
	} {
		f := newFrontier(3)
		fill(f, 3, now, func(i int, e *entry) {
			if i == 1 {
				mark(e)
			}
		})
		f.add(nodeAt(100), nil, now)
		if !f.has(nodeAt(100).Addr) || f.has(nodeAt(1).Addr) || f.len() != 3 {
			t.Errorf("%s: newcomer not admitted in place of the %s node", name, name)
		}
	}
}

func TestFullFrontierKeepsProductiveNodes(t *testing.T) {
	now := time.Now()
	f := newFrontier(4)
	fill(f, 4, now, nil)
	f.add(nodeAt(100), nil, now)
	if f.has(nodeAt(100).Addr) || f.len() != 4 {
		t.Fatal("a productive, fresh node was evicted for an unknown one")
	}
	if f.refused.Load() != 1 || f.evicted.Load() != 0 {
		t.Fatalf("evicted=%d refused=%d, want the refusal counted", f.evicted.Load(), f.refused.Load())
	}
}

func TestFullFrontierNeverEvictsInFlightNodes(t *testing.T) {
	now := time.Now()
	f := newFrontier(2)
	fill(f, 2, now, func(_ int, e *entry) { e.noBEP51 = true })
	a, _ := f.pop(now)
	b, _ := f.pop(now)
	if a == nil || b == nil {
		t.Fatal("could not pop both entries")
	}
	f.add(nodeAt(100), nil, now)
	if f.has(nodeAt(100).Addr) || f.len() != 2 {
		t.Fatal("an in-flight entry was evicted")
	}
}

func TestVisitTracksIdleSamplers(t *testing.T) {
	var samples atomic.Value
	samples.Store("")
	addr := dhttest.Responder(t, krpc.RandomID(), func(q *krpc.Msg) map[string]any {
		return map[string]any{"samples": samples.Load().(string), "nodes": "", "interval": int64(0)}
	})
	n, err := dht.Listen(dht.Config{Addr: "127.0.0.1:0", ID: krpc.RandomID(), Timeout: 300 * time.Millisecond, AllowPrivate: true}, events.NewBus(64), dht.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)
	c := New(DefaultConfig(), n, func(krpc.ID, string, krpc.ID) {})
	c.Learn(krpc.NodeInfo{ID: krpc.RandomID(), Addr: addr}, nil)
	e := c.f.byKey[addr]
	// visit like Run does: pop the entry, then visit it (visit requeues it).
	visit := func() {
		if got, _ := c.f.pop(time.Now().Add(7 * time.Hour)); got != e {
			t.Fatal("entry not due")
		}
		c.visit(ctx, e)
	}
	for i := 1; i <= 2; i++ {
		visit()
		if e.idle != i {
			t.Fatalf("idle = %d after %d empty sample replies", e.idle, i)
		}
	}
	samples.Store(string(make([]byte, 20)))
	visit()
	if e.idle != 0 {
		t.Fatalf("idle = %d after a reply with samples, want 0", e.idle)
	}
}
