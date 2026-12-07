package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

type WindowStats struct {
	Count int
	Bytes int64
}

func (s *Store) Window(ctx context.Context) (WindowStats, error) {
	var w WindowStats
	err := s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM torrents`).Scan(&w.Count, &w.Bytes)
	return w, err
}

func (s *Store) Recent(ctx context.Context, category string, limit int) ([]Torrent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+torrentCols+` FROM torrents t
		WHERE (? = '' OR t.category = ?) ORDER BY t.first_seen DESC LIMIT ?`, category, category, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Torrent
	for rows.Next() {
		t, err := scanTorrent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) WriteMetrics(ctx context.Context, minute time.Time, vals map[string]float64) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range vals {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metrics (minute, key, value) VALUES (?, ?, ?)`, minute.Unix(), k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.wrote()
	return nil
}

type MetricPoint struct {
	Minute time.Time
	Value  float64
}

const seriesQuery = `SELECT minute, value FROM metrics WHERE key = ? AND minute >= ? ORDER BY minute`

func (s *Store) Series(ctx context.Context, key string, since time.Time) ([]MetricPoint, error) {
	rows, err := s.db.QueryContext(ctx, seriesQuery, key, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MetricPoint
	for rows.Next() {
		var m int64
		var v float64
		if err := rows.Scan(&m, &v); err != nil {
			return nil, err
		}
		out = append(out, MetricPoint{time.Unix(m, 0), v})
	}
	return out, rows.Err()
}

func (s *Store) WriteSnapshot(ctx context.Context, at time.Time, data []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO snapshots (at, data) VALUES (?, ?)`, at.Unix(), string(data))
	return err
}

// Snapshot returns the newest snapshot at or before at, or the oldest one if
// all are later. An empty table returns a zero time and nil data.
func (s *Store) Snapshot(ctx context.Context, at time.Time) (time.Time, []byte, error) {
	var ts int64
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT at, data FROM snapshots WHERE at <= ? ORDER BY at DESC LIMIT 1`, at.Unix()).Scan(&ts, &data)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, `SELECT at, data FROM snapshots ORDER BY at ASC LIMIT 1`).Scan(&ts, &data)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil, nil
	}
	if err != nil {
		return time.Time{}, nil, err
	}
	return time.Unix(ts, 0), []byte(data), nil
}

type TorrentHists struct {
	Categories, Extensions, Sizes, FileCounts, Swarms map[string]int64
}

func (s *Store) Hists(ctx context.Context) (TorrentHists, error) {
	var h TorrentHists
	queries := []struct {
		dst *map[string]int64
		sql string
	}{
		{&h.Categories, `SELECT category, count(*) FROM torrents GROUP BY 1`},
		{&h.Extensions, `SELECT top_ext, count(*) FROM torrents WHERE top_ext != '' GROUP BY 1 ORDER BY 2 DESC LIMIT 60`},
		{&h.Sizes, `SELECT CASE WHEN size < 10485760 THEN '<10MB' WHEN size < 104857600 THEN '10-100MB'
			WHEN size < 1073741824 THEN '100MB-1GB' WHEN size < 4294967296 THEN '1-4GB'
			WHEN size < 17179869184 THEN '4-16GB' ELSE '>16GB' END, count(*) FROM torrents GROUP BY 1`},
		{&h.FileCounts, `SELECT CASE WHEN file_count <= 1 THEN '1' WHEN file_count <= 10 THEN '2-10'
			WHEN file_count <= 100 THEN '11-100' WHEN file_count <= 1000 THEN '101-1000' ELSE '>1000' END,
			count(*) FROM torrents GROUP BY 1`},
		{&h.Swarms, `SELECT CASE WHEN seeders + leechers = 0 THEN '0' WHEN seeders + leechers <= 10 THEN '1-10'
			WHEN seeders + leechers <= 100 THEN '11-100' WHEN seeders + leechers <= 1000 THEN '101-1000' ELSE '>1000' END,
			count(*) FROM torrents GROUP BY 1`},
	}
	for _, q := range queries {
		m := map[string]int64{}
		rows, err := s.db.QueryContext(ctx, q.sql)
		if err != nil {
			return h, err
		}
		for rows.Next() {
			var k string
			var n int64
			if err := rows.Scan(&k, &n); err != nil {
				rows.Close()
				return h, err
			}
			m[k] = n
		}
		rows.Close()
		*q.dst = m
	}
	return h, nil
}

type NameRow struct {
	Name      string
	FirstSeen time.Time
}

// Names returns torrent names first seen at or after since, leaving out
// adult torrents and those on the operator's denylist, whose titles are
// masked everywhere public.
func (s *Store) Names(ctx context.Context, since time.Time) ([]NameRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT infohash, name, first_seen FROM torrents WHERE first_seen >= ? AND category != 'adult'`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NameRow
	for rows.Next() {
		var n NameRow
		var ih []byte
		var fs int64
		if err := rows.Scan(&ih, &n.Name, &fs); err != nil {
			return nil, err
		}
		var id krpc.ID
		copy(id[:], ih)
		if denylist.Lookup(id) != denylist.None {
			continue
		}
		n.FirstSeen = time.Unix(fs, 0)
		out = append(out, n)
	}
	return out, rows.Err()
}

// Top returns the torrents with the largest swarms.
func (s *Store) Top(ctx context.Context, limit int) ([]Torrent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+torrentCols+` FROM torrents t
		ORDER BY t.seeders + t.leechers DESC, t.last_seen DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Torrent
	for rows.Next() {
		t, err := scanTorrent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetMeta reads a value from the meta table.
func (s *Store) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetMeta writes a value to the meta table.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, key, value)
	return err
}
