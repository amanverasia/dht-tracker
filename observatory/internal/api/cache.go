package api

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// ttlCache holds the JSON of an expensive aggregate for ttl, building it at
// most once at a time per key: visitors who arrive while it is being built
// wait for that one build instead of each running the queries. Callers pass
// only keys from a fixed allow-list, so it cannot grow without bound. A
// failed build keeps serving the previous body when there is one.
type ttlCache struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu  sync.Mutex
	gen uint64
	m   map[string]*cacheEntry
}

type cacheEntry struct {
	at   time.Time
	body []byte
	busy chan struct{} // non-nil while a build runs; closed when it ends
}

func newTTLCache(ttl time.Duration) *ttlCache {
	return newBoundedTTLCache(ttl, 0)
}

func newBoundedTTLCache(ttl time.Duration, maxEntries int) *ttlCache {
	return &ttlCache{ttl: ttl, maxEntries: maxEntries, now: time.Now, m: map[string]*cacheEntry{}}
}

// buildTimeout bounds one build, which runs detached from the request that
// started it so that visitor leaving does not fail everyone waiting.
const buildTimeout = 20 * time.Second

func (c *ttlCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	for k, e := range c.m {
		e.at = time.Time{}
		e.body = nil
		if e.busy == nil {
			delete(c.m, k)
		}
	}
	c.mu.Unlock()
}

func (c *ttlCache) evictLocked(now time.Time) {
	if c.maxEntries <= 0 || len(c.m) < c.maxEntries {
		return
	}
	for k, e := range c.m {
		if e.busy == nil && (e.body == nil || now.Sub(e.at) >= c.ttl) {
			delete(c.m, k)
		}
	}
	for len(c.m) >= c.maxEntries {
		var victim string
		var oldest time.Time
		for k, e := range c.m {
			if e.busy != nil {
				continue
			}
			if victim == "" || e.at.Before(oldest) {
				victim, oldest = k, e.at
			}
		}
		if victim == "" {
			return
		}
		delete(c.m, victim)
	}
}

func (c *ttlCache) get(ctx context.Context, key string, build func(context.Context) (any, error)) ([]byte, error) {
	return c.getBytes(ctx, key, func(bctx context.Context) ([]byte, error) {
		v, err := build(bctx)
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return append(body, '\n'), nil
	})
}

func (c *ttlCache) getBytes(ctx context.Context, key string, build func(context.Context) ([]byte, error)) ([]byte, error) {
	for {
		now := c.now()
		c.mu.Lock()
		e := c.m[key]
		if e == nil {
			c.evictLocked(now)
			e = &cacheEntry{}
			c.m[key] = e
		}
		if e.body != nil && now.Sub(e.at) < c.ttl {
			b := e.body
			c.mu.Unlock()
			return b, nil
		}
		if e.busy != nil {
			wait := e.busy
			c.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		busy := make(chan struct{})
		e.busy = busy
		startGen := c.gen
		c.mu.Unlock()

		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildTimeout)
		body, err := build(bctx)
		cancel()

		c.mu.Lock()
		e.busy = nil
		genChanged := c.gen != startGen
		if err == nil && !genChanged {
			e.body, e.at = body, c.now()
			c.mu.Unlock()
			close(busy)
			return body, nil
		}
		if err == nil {
			// Invalidated while building: do not publish pre-invalidation data.
			if e.body == nil {
				delete(c.m, key)
			}
			c.mu.Unlock()
			close(busy)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		stale := e.body
		if stale != nil && !genChanged {
			c.mu.Unlock()
			close(busy)
			return stale, nil
		}
		if e.body == nil {
			delete(c.m, key)
		}
		c.mu.Unlock()
		close(busy)
		return nil, err
	}
}
