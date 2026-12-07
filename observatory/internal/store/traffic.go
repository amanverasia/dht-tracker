package store

import (
	"context"
	"fmt"
	"time"
)

// TrafficTable names one of the private traffic aggregate tables.
type TrafficTable string

const (
	TrafficMinutes TrafficTable = "traffic_minutes" // bucket: unix minute start
	TrafficHours   TrafficTable = "traffic_hours"   // bucket: unix hour start
	TrafficDaily   TrafficTable = "traffic_daily"   // bucket: "2006-01-02" (UTC)
)

// Traffic retention: per-minute rows a week, hourly breakdowns five weeks,
// daily totals about thirteen months.
const (
	TrafficMinuteRetention = 7 * 24 * time.Hour
	TrafficHourRetention   = 35 * 24 * time.Hour
	TrafficDayRetention    = 400 * 24 * time.Hour
)

func (t TrafficTable) bucketCol() (string, error) {
	switch t {
	case TrafficMinutes:
		return "minute", nil
	case TrafficHours:
		return "hour", nil
	case TrafficDaily:
		return "day", nil
	}
	return "", fmt.Errorf("store: unknown traffic table %q", string(t))
}

// trafficMerge folds a new value into a stored one by key prefix: counters
// and histogram buckets add, gauges keep the maximum, and unique-visitor
// estimates are replaced (the caller sends the running total).
const trafficMerge = `ON CONFLICT DO UPDATE SET value = CASE substr(key, 1, 2)
	WHEN 'c:' THEN value + excluded.value
	WHEN 'h:' THEN value + excluded.value
	WHEN 'g:' THEN max(value, excluded.value)
	ELSE excluded.value END`

// WriteTraffic merges vals into one bucket of a traffic table.
func (s *Store) WriteTraffic(ctx context.Context, table TrafficTable, bucket any, vals map[string]float64) error {
	col, err := table.bucketCol()
	if err != nil || len(vals) == 0 {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO `+string(table)+` (`+col+`, key, value) VALUES (?, ?, ?) `+trafficMerge)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range vals {
		if _, err := stmt.ExecContext(ctx, bucket, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TrafficRow is one stored aggregate. Bucket is the unix start of the minute
// or hour, or the day string for TrafficDaily.
type TrafficRow struct {
	Bucket string
	Key    string
	Value  float64
}

// ReadTraffic returns rows with bucket >= since, oldest first.
func (s *Store) ReadTraffic(ctx context.Context, table TrafficTable, since any) ([]TrafficRow, error) {
	col, err := table.bucketCol()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT CAST(`+col+` AS TEXT), key, value FROM `+string(table)+` WHERE `+col+` >= ? ORDER BY `+col, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrafficRow
	for rows.Next() {
		var r TrafficRow
		if err := rows.Scan(&r.Bucket, &r.Key, &r.Value); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PruneTraffic drops traffic rows past their retention.
func (s *Store) PruneTraffic(ctx context.Context, now time.Time) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	now = now.UTC()
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM traffic_minutes WHERE minute < ?`, now.Add(-TrafficMinuteRetention).Unix()},
		{`DELETE FROM traffic_hours WHERE hour < ?`, now.Add(-TrafficHourRetention).Unix()},
		{`DELETE FROM traffic_daily WHERE day < ?`, now.Add(-TrafficDayRetention).Format(time.DateOnly)},
	} {
		if _, err := s.db.ExecContext(ctx, q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}
