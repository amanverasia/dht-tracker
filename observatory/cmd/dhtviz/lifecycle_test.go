package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// blocker runs until its context is cancelled, then records its name.
func blocker(name string, mu *sync.Mutex, order *[]string) component {
	return component{name: name, run: func(ctx context.Context) error {
		<-ctx.Done()
		mu.Lock()
		*order = append(*order, name)
		mu.Unlock()
		return nil
	}}
}

func TestSuperviseStopsStagesInOrderOnSignal(t *testing.T) {
	var mu sync.Mutex
	var order []string
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- supervise(ctx, [][]component{
			{blocker("http", &mu, &order)},
			{blocker("pipeline", &mu, &order)},
			{blocker("aggregator", &mu, &order)},
			{blocker("node", &mu, &order)},
		}, time.Second)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("clean shutdown returned %v", err)
	}
	if got := strings.Join(order, ","); got != "http,pipeline,aggregator,node" {
		t.Fatalf("stop order = %s", got)
	}
}

func TestSuperviseFailingComponentStopsEverything(t *testing.T) {
	var mu sync.Mutex
	var order []string
	boom := errors.New("listen: address already in use")
	failing := component{name: "http", run: func(context.Context) error { return boom }}
	done := make(chan error, 1)
	go func() {
		done <- supervise(context.Background(), [][]component{
			{failing, blocker("crawler", &mu, &order)},
			{blocker("pipeline", &mu, &order)},
		}, time.Second)
	}()
	select {
	case err := <-done:
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "http") {
			t.Fatalf("err = %v, want the component's error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a failed component did not stop the process")
	}
	if got := strings.Join(order, ","); got != "crawler,pipeline" {
		t.Fatalf("stop order = %s", got)
	}
}

func TestSuperviseEarlyNilReturnIsAnError(t *testing.T) {
	quit := component{name: "crawler", run: func(context.Context) error { return nil }}
	err := supervise(context.Background(), [][]component{{quit}}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "crawler") {
		t.Fatalf("err = %v, want an unexpected-exit error", err)
	}
}

func TestSuperviseReportsStuckShutdown(t *testing.T) {
	stuck := component{name: "pipeline", run: func(context.Context) error { select {} }}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := supervise(ctx, [][]component{{stuck}}, 50*time.Millisecond)
	if !errors.Is(err, errShutdownTimeout) || !strings.Contains(err.Error(), "pipeline") {
		t.Fatalf("err = %v, want a shutdown timeout naming the component", err)
	}
}

func TestCheckHealth(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	now := start.Add(time.Hour)
	fresh := healthSignals{AggTick: now.Add(-time.Second), StoreWrite: now.Add(-time.Minute), CrawlQuery: now.Add(-time.Second)}
	if err := checkHealth(now, start, fresh); err != nil {
		t.Fatalf("fresh signals unhealthy: %v", err)
	}
	for name, mut := range map[string]func(*healthSignals){
		"aggregator": func(s *healthSignals) { s.AggTick = now.Add(-time.Minute) },
		"store":      func(s *healthSignals) { s.StoreWrite = now.Add(-10 * time.Minute) },
		"crawler":    func(s *healthSignals) { s.CrawlQuery = now.Add(-5 * time.Minute) },
	} {
		s := fresh
		mut(&s)
		if err := checkHealth(now, start, s); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s stalled: err = %v", name, err)
		}
	}
	// Just after start nothing has happened yet; that is not a stall.
	if err := checkHealth(start.Add(2*time.Second), start, healthSignals{}); err != nil {
		t.Fatalf("startup grace: %v", err)
	}
}

func TestAfterWaitsForGate(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	run := after(gate, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	select {
	case <-started:
		t.Fatal("started before the gate opened")
	case <-time.After(30 * time.Millisecond):
	}
	close(gate)
	<-started
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// Cancelled before the gate opens: returns without running.
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	ran := false
	if err := after(make(chan struct{}), func(context.Context) error { ran = true; return nil })(ctx2); err != nil || ran {
		t.Fatalf("err=%v ran=%v", err, ran)
	}
}
