package store

import (
	"context"
	"testing"
	"time"
)

func TestTrafficMergeAndPrune(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0).UTC()
	min := now.Truncate(time.Minute).Unix()
	for _, v := range []map[string]float64{
		{"c:req": 2, "g:ws": 5, "h:api:3": 1, "u:all": 10},
		{"c:req": 3, "g:ws": 4, "h:api:3": 2, "u:all": 7},
	} {
		if err := s.WriteTraffic(ctx, TrafficMinutes, min, v); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ReadTraffic(ctx, TrafficMinutes, min)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, r := range rows {
		got[r.Key] = r.Value
	}
	want := map[string]float64{"c:req": 5, "g:ws": 5, "h:api:3": 3, "u:all": 7}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	day := now.Format(time.DateOnly)
	if err := s.WriteTraffic(ctx, TrafficDaily, day, map[string]float64{"u:all": 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadTraffic(ctx, "bogus", 0); err == nil {
		t.Fatal("unknown table accepted")
	}
	// Everything is older than retention eight days on.
	if err := s.PruneTraffic(ctx, now.Add(TrafficMinuteRetention+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rows, _ := s.ReadTraffic(ctx, TrafficMinutes, 0); len(rows) != 0 {
		t.Fatalf("minutes kept past retention: %v", rows)
	}
	if rows, _ := s.ReadTraffic(ctx, TrafficDaily, ""); len(rows) != 1 {
		t.Fatalf("daily rows pruned too early: %v", rows)
	}
}
