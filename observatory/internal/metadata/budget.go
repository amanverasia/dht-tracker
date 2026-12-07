package metadata

import (
	"context"
	"fmt"
	"sync"
)

// ByteBudget caps the bytes held in metadata piece buffers across all
// fetches. A peer exchange acquires the claimed metadata size before it
// requests any piece and releases it when the exchange ends, so hostile
// peers claiming large sizes cannot push memory past the budget.
//
// Waiters are served first come, first served, so a large request is not
// starved by a stream of small ones.
type ByteBudget struct {
	mu      sync.Mutex
	cap     int64
	used    int64
	waiters []*waiter
}

type waiter struct {
	n       int64
	ready   chan struct{} // closed once the bytes are granted
	granted bool
}

func NewByteBudget(capacity int64) *ByteBudget {
	return &ByteBudget{cap: capacity}
}

// Cap is the total budget in bytes.
func (b *ByteBudget) Cap() int64 { return b.cap }

// Acquire waits until n bytes fit in the budget, after every earlier waiter,
// or until ctx is done. A request larger than the whole budget fails at once.
func (b *ByteBudget) Acquire(ctx context.Context, n int64) error {
	if n > b.cap {
		return fmt.Errorf("metadata: %d bytes exceed the %d byte budget", n, b.cap)
	}
	b.mu.Lock()
	if len(b.waiters) == 0 && b.used+n <= b.cap {
		b.used += n
		b.mu.Unlock()
		return nil
	}
	w := &waiter{n: n, ready: make(chan struct{})}
	b.waiters = append(b.waiters, w)
	b.mu.Unlock()
	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		b.mu.Lock()
		defer b.mu.Unlock()
		if w.granted { // granted just as ctx ended: hand it back
			b.used -= n
		} else {
			for i, x := range b.waiters {
				if x == w {
					b.waiters = append(b.waiters[:i], b.waiters[i+1:]...)
					break
				}
			}
		}
		b.grant() // a departed head may unblock those behind it
		return ctx.Err()
	}
}

// grant hands bytes to waiters from the front of the queue while they fit.
// b.mu must be held.
func (b *ByteBudget) grant() {
	for len(b.waiters) > 0 {
		w := b.waiters[0]
		if b.used+w.n > b.cap {
			return
		}
		b.used += w.n
		w.granted = true
		close(w.ready)
		b.waiters[0] = nil
		b.waiters = b.waiters[1:]
	}
}

// Release returns n bytes acquired earlier.
func (b *ByteBudget) Release(n int64) {
	b.mu.Lock()
	b.used -= n
	b.grant()
	b.mu.Unlock()
}

// InUse is the number of bytes currently acquired.
func (b *ByteBudget) InUse() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}
