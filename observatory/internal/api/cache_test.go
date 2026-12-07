package api

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTLCacheBuildsOnceAndExpires(t *testing.T) {
	c := newTTLCache(time.Minute)
	clock := time.Unix(1000, 0)
	c.now = func() time.Time { return clock }
	var builds atomic.Int32
	build := func(context.Context) (any, error) {
		builds.Add(1)
		time.Sleep(20 * time.Millisecond)
		return map[string]int{"n": int(builds.Load())}, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.get(context.Background(), "k", build); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := builds.Load(); n != 1 {
		t.Fatalf("concurrent visitors ran %d builds, want 1", n)
	}
	clock = clock.Add(30 * time.Second)
	c.get(context.Background(), "k", build)
	if builds.Load() != 1 {
		t.Fatal("rebuilt before the ttl")
	}
	clock = clock.Add(time.Minute)
	c.get(context.Background(), "k", build)
	if builds.Load() != 2 {
		t.Fatal("did not rebuild after the ttl")
	}
}

func TestTTLCacheKeepsServingAfterFailure(t *testing.T) {
	c := newTTLCache(time.Minute)
	clock := time.Unix(1000, 0)
	c.now = func() time.Time { return clock }
	ok := true
	build := func(context.Context) (any, error) {
		if !ok {
			return nil, errors.New("db down")
		}
		return "fresh", nil
	}
	first, err := c.get(context.Background(), "k", build)
	if err != nil {
		t.Fatal(err)
	}
	ok = false
	clock = clock.Add(2 * time.Minute)
	got, err := c.get(context.Background(), "k", build)
	if err != nil || string(got) != string(first) {
		t.Fatalf("stale body not served after a failed build: %q, %v", got, err)
	}
	if _, err := c.get(context.Background(), "other", build); err == nil {
		t.Fatal("a failure with nothing cached must be an error")
	}
}

func TestBoundedTTLCacheEvictsAndInvalidatesMidBuild(t *testing.T) {
	c := newBoundedTTLCache(time.Minute, 3)
	clock := time.Unix(1000, 0)
	c.now = func() time.Time { return clock }

	for i := 0; i < 6; i++ {
		k := fmt.Sprintf("k%d", i)
		if _, err := c.getBytes(context.Background(), k, func(context.Context) ([]byte, error) {
			return []byte(k), nil
		}); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Second)
	}
	if len(c.m) > 3 {
		t.Fatalf("cache grew to %d entries, want <= 3", len(c.m))
	}

	// Verify invalidate() during an in-flight build forces a fresh rebuild
	// rather than serving pre-invalidation data.
	var ver atomic.Int32
	ver.Store(1)
	started := make(chan struct{})
	release := make(chan struct{})
	var builds atomic.Int32
	done := make(chan []byte, 1)
	go func() {
		b, err := c.getBytes(context.Background(), "mod", func(context.Context) ([]byte, error) {
			n := builds.Add(1)
			v := ver.Load()
			if n == 1 {
				close(started)
				<-release
			}
			return []byte(fmt.Sprintf("v%d", v)), nil
		})
		if err != nil {
			t.Error(err)
		}
		done <- b
	}()
	<-started
	ver.Store(2)
	c.invalidate()
	close(release)
	got := string(<-done)
	if got != "v2" {
		t.Fatalf("got %q after mid-build invalidation, want v2", got)
	}
}
