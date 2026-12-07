package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// component is one long-running part of the process. run blocks until its
// context is cancelled; returning earlier, with or without an error, means
// the component has died.
type component struct {
	name string
	run  func(context.Context) error
}

var errShutdownTimeout = errors.New("shutdown timed out")

// after wraps run so it starts only once gate is closed. If ctx is done
// first it returns nil without running.
func after(gate <-chan struct{}, run func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-gate:
			return run(ctx)
		case <-ctx.Done():
			return nil
		}
	}
}

// supervise runs every component of every stage until parent is done or any
// component stops. It then stops the stages in order, waiting for each to
// finish before cancelling the next, so that producers stop before the parts
// they write through (stages[0] stops first). It returns the error of the
// component that stopped first, an error if one stopped unexpectedly, or
// errShutdownTimeout when a stage did not stop within grace; on a clean
// shutdown after parent is done it returns nil.
func supervise(parent context.Context, stages [][]component, grace time.Duration) error {
	type result struct {
		stage int
		name  string
		err   error
	}
	n := 0
	for _, stage := range stages {
		n += len(stage)
	}
	results := make(chan result, n) // buffered so no component blocks after a timeout
	cancels := make([]context.CancelFunc, len(stages))
	remaining := make([]map[string]int, len(stages))
	total := 0
	for i, stage := range stages {
		ctx, cancel := context.WithCancel(context.Background())
		cancels[i] = cancel
		remaining[i] = map[string]int{}
		for _, c := range stage {
			remaining[i][c.name]++
			total++
			go func() { results <- result{i, c.name, c.run(ctx)} }()
		}
	}
	defer func() {
		for _, cancel := range cancels {
			cancel()
		}
	}()
	record := func(r result) {
		remaining[r.stage][r.name]--
		if remaining[r.stage][r.name] == 0 {
			delete(remaining[r.stage], r.name)
		}
		total--
	}

	var first error
	if total > 0 {
		select {
		case <-parent.Done():
		case r := <-results:
			record(r)
			if r.err != nil {
				first = fmt.Errorf("%s: %w", r.name, r.err)
			} else {
				first = fmt.Errorf("%s exited unexpectedly", r.name)
			}
			slog.Error("component stopped", "component", r.name, "err", first)
		}
	}
	slog.Info("shutting down")

	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	for i := range stages {
		cancels[i]()
		for len(remaining[i]) > 0 {
			select {
			case r := <-results:
				record(r)
				if r.err != nil && !errors.Is(r.err, context.Canceled) {
					slog.Warn("component stopped with error", "component", r.name, "err", r.err)
				}
			case <-deadline.C:
				var stuck []string
				for j := i; j < len(stages); j++ {
					for name := range remaining[j] {
						stuck = append(stuck, name)
					}
				}
				err := fmt.Errorf("%w waiting for %s", errShutdownTimeout, strings.Join(stuck, ", "))
				return errors.Join(first, err)
			}
		}
	}
	return first
}

// healthSignals are the last times each part of the process showed progress.
// A zero time means it has not happened yet.
type healthSignals struct {
	AggTick    time.Time // aggregator one-second tick
	StoreWrite time.Time // successful store write (metrics are written every minute)
	CrawlQuery time.Time // crawler query sent
}

// Staleness limits for /healthz. The aggregator ticks every second but may
// spend a few seconds on a snapshot; metrics are written every minute.
const (
	healthAggMax   = 15 * time.Second
	healthStoreMax = 5 * time.Minute
	healthCrawlMax = 2 * time.Minute
)

// checkHealth reports which part of the process has stalled, if any. Times
// before start (including zero) count from start, so a fresh process gets
// the full limit before anything is expected.
func checkHealth(now, start time.Time, s healthSignals) error {
	var stalled []string
	for _, c := range []struct {
		name string
		at   time.Time
		max  time.Duration
	}{
		{"aggregator", s.AggTick, healthAggMax},
		{"store", s.StoreWrite, healthStoreMax},
		{"crawler", s.CrawlQuery, healthCrawlMax},
	} {
		at := c.at
		if at.Before(start) {
			at = start
		}
		if now.Sub(at) > c.max {
			stalled = append(stalled, fmt.Sprintf("%s stalled for %s", c.name, now.Sub(at).Round(time.Second)))
		}
	}
	if len(stalled) > 0 {
		return errors.New(strings.Join(stalled, "; "))
	}
	return nil
}
