package store

import (
	"context"
	"sort"
	"time"
)

// Aggregates behind the Trends, Torrents and Boards views and the About-this-node
// page. They return counts and bytes (never names), except the torrent
// listings, which callers must mask (wire.FromTorrent) or drop.

// SnapshotTimes lists every stored snapshot time, oldest first.
func (s *Store) SnapshotTimes(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at FROM snapshots ORDER BY at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		out = append(out, at)
	}
	return out, rows.Err()
}

// SnapshotRow is one stored snapshot, still as JSON.
type SnapshotRow struct {
	At   int64
	Data []byte
}

// SampledSnapshots returns about one snapshot per every, the first in each
// slot, from since onward: a series long enough to chart without reading
// every row.
func (s *Store) SampledSnapshots(ctx context.Context, since time.Time, every time.Duration) ([]SnapshotRow, error) {
	times, err := s.SnapshotTimes(ctx)
	if err != nil {
		return nil, err
	}
	slot := int64(every / time.Second)
	if slot < 1 {
		slot = 1
	}
	var picked []int64
	last := int64(-1)
	for _, at := range times {
		if at < since.Unix() {
			continue
		}
		if k := at / slot; k != last {
			picked = append(picked, at)
			last = k
		}
	}
	out := make([]SnapshotRow, 0, len(picked))
	for _, at := range picked {
		var data string
		if err := s.db.QueryRowContext(ctx, `SELECT data FROM snapshots WHERE at = ?`, at).Scan(&data); err != nil {
			continue // pruned between the two reads
		}
		out = append(out, SnapshotRow{At: at, Data: []byte(data)})
	}
	return out, nil
}

// CategoryHourRow counts torrents first seen in one hour in one category.
type CategoryHourRow struct {
	Category string
	Hour     int64 // start of the hour, unix seconds
	Count    int64
}

// CategoryHours counts torrents first seen since, per category and hour.
func (s *Store) CategoryHours(ctx context.Context, since time.Time) ([]CategoryHourRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, first_seen / 3600 * 3600, count(*) FROM torrents
		WHERE first_seen >= ? GROUP BY 1, 2 ORDER BY 2`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CategoryHourRow
	for rows.Next() {
		var r CategoryHourRow
		if err := rows.Scan(&r.Category, &r.Hour, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LifetimeBuckets names the buckets of LifetimeCounts: how long a torrent has
// been seen, last_seen minus first_seen.
var LifetimeBuckets = []string{"<5m", "5-30m", "30m-2h", "2-6h", "6-24h", ">24h"}

// LifetimeCounts counts torrents per category in each of LifetimeBuckets.
func (s *Store) LifetimeCounts(ctx context.Context) (map[string][]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, CASE
			WHEN last_seen - first_seen < 300 THEN 0 WHEN last_seen - first_seen < 1800 THEN 1
			WHEN last_seen - first_seen < 7200 THEN 2 WHEN last_seen - first_seen < 21600 THEN 3
			WHEN last_seen - first_seen < 86400 THEN 4 ELSE 5 END, count(*)
		FROM torrents GROUP BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var c string
		var b int
		var n int64
		if err := rows.Scan(&c, &b, &n); err != nil {
			return nil, err
		}
		if out[c] == nil {
			out[c] = make([]int64, len(LifetimeBuckets))
		}
		out[c][b] = n
	}
	return out, rows.Err()
}

// CategoryBytesRow is the bytes and torrents of one category.
type CategoryBytesRow struct {
	Category string
	Bytes    int64
	Count    int64
}

// CategoryBytes totals size per category.
func (s *Store) CategoryBytes(ctx context.Context) ([]CategoryBytesRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, coalesce(sum(size), 0), count(*) FROM torrents GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CategoryBytesRow
	for rows.Next() {
		var r CategoryBytesRow
		if err := rows.Scan(&r.Category, &r.Bytes, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ExtBytesRow is the bytes and torrents whose dominant file type is Ext.
type ExtBytesRow struct {
	Category string
	Ext      string
	Bytes    int64
	Count    int64
}

// ExtBytes totals size per category and dominant file extension. The adult
// category is left out entirely: it is shown as one tile with no detail.
func (s *Store) ExtBytes(ctx context.Context) ([]ExtBytesRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, top_ext, coalesce(sum(size), 0), count(*) FROM torrents
		WHERE top_ext != '' AND category != 'adult' GROUP BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtBytesRow
	for rows.Next() {
		var r ExtBytesRow
		if err := rows.Scan(&r.Category, &r.Ext, &r.Bytes, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BiggestSwarms returns torrents whose swarm was scraped, last seen since,
// largest swarm first. Adult torrents are left out; callers also drop
// denylisted ones, so they over-fetch with limit.
func (s *Store) BiggestSwarms(ctx context.Context, since time.Time, limit int) ([]Torrent, error) {
	return s.torrents(ctx, `SELECT `+torrentCols+` FROM torrents t
		WHERE t.scraped_at > 0 AND t.last_seen >= ? AND t.category != 'adult'
		ORDER BY t.seeders + t.leechers DESC, t.last_seen DESC LIMIT ?`, since.Unix(), limit)
}

// LargestNew returns torrents first seen since, biggest first, without adult
// ones (callers also drop denylisted ones).
func (s *Store) LargestNew(ctx context.Context, since time.Time, limit int) ([]Torrent, error) {
	return s.torrents(ctx, `SELECT `+torrentCols+` FROM torrents t
		WHERE t.first_seen >= ? AND t.category != 'adult' ORDER BY t.size DESC, t.first_seen DESC LIMIT ?`, since.Unix(), limit)
}

// RecentVisible returns the newest torrents without adult ones, optionally in
// one category, for feeds. Callers also drop denylisted ones.
func (s *Store) RecentVisible(ctx context.Context, category string, limit int) ([]Torrent, error) {
	return s.torrents(ctx, `SELECT `+torrentCols+` FROM torrents t
		WHERE t.category != 'adult' AND (? = '' OR t.category = ?) ORDER BY t.first_seen DESC LIMIT ?`, category, category, limit)
}

func (s *Store) torrents(ctx context.Context, query string, args ...any) ([]Torrent, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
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

// ComplaintRow is a flagged torrent as counts only: its category, how many
// times it was reported in the window and for which reasons. It carries no
// infohash, name or size.
type ComplaintRow struct {
	Category string
	Count    int64
	Reasons  []string
}

// Complaints returns the most reported torrents among those reported since,
// most reports first. Reports of torrents no longer stored are ignored.
func (s *Store) Complaints(ctx context.Context, since time.Time, limit int) ([]ComplaintRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.category, sum(r.count) AS n, group_concat(r.reason, ',')
		FROM reports r JOIN torrents t ON t.infohash = r.infohash
		WHERE r.last_at >= ? GROUP BY r.infohash ORDER BY n DESC, max(r.last_at) DESC LIMIT ?`, since.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ComplaintRow
	for rows.Next() {
		var r ComplaintRow
		var reasons string
		if err := rows.Scan(&r.Category, &r.Count, &reasons); err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, x := range splitComma(reasons) {
			if !seen[x] {
				seen[x] = true
				r.Reasons = append(r.Reasons, x)
			}
		}
		sort.Strings(r.Reasons)
		out = append(out, r)
	}
	return out, rows.Err()
}

func splitComma(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// LatestMetric is a metric's newest value and its sum over a window.
type LatestMetric struct {
	Last float64
	Sum  float64
	N    int // how many per-minute points the sum covers
}

// LatestMetrics reads the given metric keys since a time: the newest value of
// each (for gauges) and the sum of its values (for per-minute counters).
func (s *Store) LatestMetrics(ctx context.Context, keys []string, since time.Time) (map[string]LatestMetric, error) {
	out := map[string]LatestMetric{}
	newest := map[string]int64{}
	for _, k := range keys {
		rows, err := s.db.QueryContext(ctx, seriesQuery, k, since.Unix())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var m int64
			var v float64
			if err := rows.Scan(&m, &v); err != nil {
				rows.Close()
				return nil, err
			}
			lm := out[k]
			lm.Sum += v
			lm.N++
			if m >= newest[k] {
				lm.Last, newest[k] = v, m
			}
			out[k] = lm
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DailyRollupRow is one day's macro summary JSON stored across the 48h window.
type DailyRollupRow struct {
	Day  string
	Data []byte
}

// UpsertDailyRollup writes or updates one UTC day's aggregate JSON rollup.
func (s *Store) UpsertDailyRollup(ctx context.Context, day string, data []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO daily_rollups (day, data) VALUES (?, ?)
		ON CONFLICT (day) DO UPDATE SET data = excluded.data`, day, string(data)); err != nil {
		return err
	}
	s.wrote()
	return nil
}

// DailyRollups returns up to limit recent daily rollups, oldest first.
func (s *Store) DailyRollups(ctx context.Context, limit int) ([]DailyRollupRow, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT day, data FROM (SELECT day, data FROM daily_rollups ORDER BY day DESC LIMIT ?) ORDER BY day ASC`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DailyRollupRow
	for rows.Next() {
		var r DailyRollupRow
		var data string
		if err := rows.Scan(&r.Day, &data); err != nil {
			return nil, err
		}
		r.Data = []byte(data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SwarmHealthRow counts swarm scrape/balance states for one category.
type SwarmHealthRow struct {
	Category   string
	Unscraped  int64
	Dead       int64
	LeechHeavy int64
	Balanced   int64
	Healthy    int64
}

// SwarmHealth summarizes scraped vs unscraped and seeder/leecher balance per category.
func (s *Store) SwarmHealth(ctx context.Context) ([]SwarmHealthRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category,
		sum(CASE WHEN scraped_at = 0 THEN 1 ELSE 0 END),
		sum(CASE WHEN scraped_at > 0 AND seeders = 0 AND leechers = 0 THEN 1 ELSE 0 END),
		sum(CASE WHEN scraped_at > 0 AND leechers > seeders THEN 1 ELSE 0 END),
		sum(CASE WHEN scraped_at > 0 AND seeders >= leechers AND seeders > 0 AND seeders <= 10 THEN 1 ELSE 0 END),
		sum(CASE WHEN scraped_at > 0 AND seeders > 10 THEN 1 ELSE 0 END)
		FROM torrents GROUP BY 1 ORDER BY count(*) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SwarmHealthRow
	for rows.Next() {
		var r SwarmHealthRow
		if err := rows.Scan(&r.Category, &r.Unscraped, &r.Dead, &r.LeechHeavy, &r.Balanced, &r.Healthy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SwarmSampleRows returns recently scraped non-adult torrents for log-log size vs swarm plotting.
// Callers must pass rows through wire.FromTorrent to drop denylisted ones.
func (s *Store) SwarmSampleRows(ctx context.Context, limit int) ([]Torrent, error) {
	return s.torrents(ctx, `SELECT `+torrentCols+` FROM torrents t
		WHERE t.scraped_at > 0 AND t.size > 0 AND (t.seeders + t.leechers) > 0 AND t.category != 'adult'
		ORDER BY t.last_seen DESC LIMIT ?`, limit)
}

// SourceStatRow aggregates torrent statistics for one discovery source.
type SourceStatRow struct {
	Source      string
	Count       int64
	Bytes       int64
	AvgSize     float64
	AvgSeeders  float64
	AvgLeechers float64
	Categories  map[string]int64
}

// SourceStats summarizes torrents first seen since by discovery source.
func (s *Store) SourceStats(ctx context.Context, since time.Time) ([]SourceStatRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT source, count(*), coalesce(sum(size), 0), coalesce(avg(size), 0),
		coalesce(avg(CASE WHEN scraped_at > 0 THEN seeders END), 0),
		coalesce(avg(CASE WHEN scraped_at > 0 THEN leechers END), 0)
		FROM torrents WHERE first_seen >= ? GROUP BY 1 ORDER BY 2 DESC`, since.Unix())
	if err != nil {
		return nil, err
	}
	var out []SourceStatRow
	idx := map[string]int{}
	for rows.Next() {
		var r SourceStatRow
		if err := rows.Scan(&r.Source, &r.Count, &r.Bytes, &r.AvgSize, &r.AvgSeeders, &r.AvgLeechers); err != nil {
			rows.Close()
			return nil, err
		}
		r.Categories = map[string]int64{}
		idx[r.Source] = len(out)
		out = append(out, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	crows, err := s.db.QueryContext(ctx, `SELECT source, category, count(*) FROM torrents WHERE first_seen >= ? GROUP BY 1, 2`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer crows.Close()
	for crows.Next() {
		var src, cat string
		var n int64
		if err := crows.Scan(&src, &cat, &n); err != nil {
			return nil, err
		}
		if i, ok := idx[src]; ok {
			out[i].Categories[cat] = n
		}
	}
	return out, crows.Err()
}
