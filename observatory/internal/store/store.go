// Package store keeps the 48-hour torrent window, minute metrics and
// distribution snapshots in SQLite. It never stores IP addresses.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	_ "modernc.org/sqlite"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep33"
	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

//go:embed schema.sql
var schema string

// adultCategory is the category whose titles and paths are masked everywhere
// public; such torrents get no search entry, so their words cannot be found.
const adultCategory = "adult"

type Torrent struct {
	Infohash  krpc.ID
	Name      string
	Size      int64
	FileCount int
	Category  string
	FirstSeen time.Time
	LastSeen  time.Time
	Source    string
	Seeders   int
	Leechers  int
	ScrapedAt time.Time
	TopExt    string
	Files     []metadata.File
}

// Store serialises writes with a mutex; SQLite allows one writer at a time.
type Store struct {
	db        *sql.DB
	wmu       sync.Mutex
	lastWrite atomic.Int64 // unix nanoseconds of the last committed write
}

// LastWrite is when the last successful metrics write or torrent insert
// committed, or the zero time if none has. /healthz uses it to notice a
// store that has stopped accepting writes (a full disk, for example).
func (s *Store) LastWrite() time.Time {
	if n := s.lastWrite.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func (s *Store) wrote() { s.lastWrite.Store(time.Now().UnixNano()) }

func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if err := migrateTorrentsID(db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// migrate applies additive schema changes to existing databases.
func (s *Store) migrate() error {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('torrents') WHERE name = 'top_ext'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := s.db.Exec(`ALTER TABLE torrents ADD COLUMN top_ext TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('report_reviews') WHERE name = 'revision'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := s.db.Exec(`ALTER TABLE report_reviews ADD COLUMN revision INTEGER NOT NULL DEFAULT 1`); err != nil {
			return err
		}
	}
	// Capture still-available metadata for old reports before a startup safety
	// sweep can change or delete it. Never present this as report-time evidence.
	_, err := s.db.Exec(reportSnapshotSQL+` WHERE NOT EXISTS (
		SELECT 1 FROM report_snapshots snap WHERE snap.infohash = r.infohash AND snap.reason = r.reason
	) ON CONFLICT (infohash, reason) DO NOTHING`, time.Now().Unix(), "backfill")
	return err
}

// migrateTorrentsID upgrades a torrents table created with the old
// "infohash BLOB PRIMARY KEY" layout to the explicit id column, keeping each
// row's rowid as its id so the FTS entries still line up.
func migrateTorrentsID(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'torrents'`).Scan(&n); err != nil || n == 0 {
		return err
	}
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('torrents') WHERE name = 'id'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DROP INDEX IF EXISTS torrents_last_seen`,
		`DROP INDEX IF EXISTS torrents_first_seen`,
		`DROP INDEX IF EXISTS torrents_category`,
		`DROP INDEX IF EXISTS torrents_seeders`,
		`ALTER TABLE torrents RENAME TO torrents_old`,
		schema,
		`INSERT INTO torrents (id, infohash, name, size, file_count, category, first_seen, last_seen, source, seeders, leechers, scraped_at)
		 SELECT rowid, infohash, name, size, file_count, category, first_seen, last_seen, source, seeders, leechers, scraped_at FROM torrents_old`,
		`DROP TABLE torrents_old`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("store: migrate torrents.id: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) DB() *sql.DB  { return s.db }

// Insert stores a new torrent with its files and search entry. If the torrent
// already exists only last_seen is advanced and false is returned.
func (s *Store) Insert(ctx context.Context, t Torrent) (bool, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// A metadata fetch can finish after an operator blocks this hash. Check
	// inside the write transaction so an in-flight fetch cannot resurrect it.
	var blocked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM moderation_overrides WHERE infohash=? AND action='block')`, t.Infohash[:]).Scan(&blocked); err != nil {
		return false, err
	}
	if blocked {
		return false, nil
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO torrents
		(infohash, name, size, file_count, category, first_seen, last_seen, source, seeders, leechers, scraped_at, top_ext)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(infohash) DO NOTHING`,
		t.Infohash[:], t.Name, t.Size, t.FileCount, t.Category, t.FirstSeen.Unix(), t.LastSeen.Unix(),
		t.Source, t.Seeders, t.Leechers, unixOrZero(t.ScrapedAt), t.TopExt)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE torrents SET last_seen = max(last_seen, ?) WHERE infohash = ?`,
			t.LastSeen.Unix(), t.Infohash[:]); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	rowid, err := res.LastInsertId()
	if err != nil {
		return false, err
	}
	paths := make([]string, len(t.Files))
	for i, f := range t.Files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO files (infohash, idx, path, size) VALUES (?, ?, ?, ?)`,
			t.Infohash[:], i, f.Path, f.Size); err != nil {
			return false, err
		}
		paths[i] = f.Path
	}
	// Adult torrents are masked everywhere public, so their words must not be
	// searchable either.
	if t.Category != adultCategory {
		if _, err := tx.ExecContext(ctx, `INSERT INTO torrents_fts (rowid, name, paths) VALUES (?, ?, ?)`,
			rowid, t.Name, strings.Join(paths, "\n")); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.wrote()
	return true, nil
}

// unixOrZero is t as unix seconds, or 0 for the zero time (whose Unix value
// is a large negative number): 0 means "never scraped" in scraped_at.
func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (s *Store) Touch(ctx context.Context, ih krpc.ID, at time.Time) (bool, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	res, err := s.db.ExecContext(ctx, `UPDATE torrents SET last_seen = max(last_seen, ?) WHERE infohash = ?`, at.Unix(), ih[:])
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// TouchMany advances last_seen for every stored torrent in ids in a single
// transaction and returns the ids that are no longer stored.
func (s *Store) TouchMany(ctx context.Context, ids []krpc.ID, at time.Time) ([]krpc.ID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `UPDATE torrents SET last_seen = max(last_seen, ?) WHERE infohash = ?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	var missing []krpc.ID
	for _, ih := range ids {
		res, err := stmt.ExecContext(ctx, at.Unix(), ih[:])
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			missing = append(missing, ih)
		}
	}
	return missing, tx.Commit()
}

// UpdateSwarm stores fresh swarm counts. It leaves last_seen alone: a
// rescrape is our own query, not a sighting, and must not keep a torrent that
// is no longer announced inside the window.
func (s *Store) UpdateSwarm(ctx context.Context, ih krpc.ID, seeders, leechers int, at time.Time) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE torrents SET seeders = ?, leechers = ?, scraped_at = ?
		WHERE infohash = ?`, seeders, leechers, at.Unix(), ih[:])
	return err
}

func (s *Store) TopBySeeders(ctx context.Context, n int) ([]krpc.ID, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT infohash FROM torrents ORDER BY seeders DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []krpc.ID
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var id krpc.ID
		copy(id[:], b)
		out = append(out, id)
	}
	return out, rows.Err()
}

// RecentInfohashes returns up to n stored infohashes, most recently seen first.
func (s *Store) RecentInfohashes(ctx context.Context, n int) ([]krpc.ID, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT infohash FROM torrents ORDER BY last_seen DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []krpc.ID
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var id krpc.ID
		copy(id[:], b)
		out = append(out, id)
	}
	return out, rows.Err()
}

const torrentCols = `t.infohash, t.name, t.size, t.file_count, t.category, t.first_seen, t.last_seen,
	t.source, t.seeders, t.leechers, t.scraped_at, t.top_ext`

func scanTorrent(sc interface{ Scan(...any) error }) (Torrent, error) {
	var (
		t                   Torrent
		ih                  []byte
		first, last, scrape int64
	)
	err := sc.Scan(&ih, &t.Name, &t.Size, &t.FileCount, &t.Category, &first, &last, &t.Source, &t.Seeders, &t.Leechers, &scrape, &t.TopExt)
	copy(t.Infohash[:], ih)
	t.FirstSeen, t.LastSeen = time.Unix(first, 0), time.Unix(last, 0)
	if scrape != 0 {
		t.ScrapedAt = time.Unix(scrape, 0) // the zero time means never scraped
	}
	// Rows stored before BEP 33 estimates were capped can hold absurd values.
	t.Seeders, t.Leechers = clampSwarm(t.Seeders), clampSwarm(t.Leechers)
	return t, err
}

func clampSwarm(n int) int { return max(0, min(n, int(bep33.MaxEstimate))) }

// Get returns a torrent with its files, or nil if it is not stored.
func (s *Store) Get(ctx context.Context, ih krpc.ID) (*Torrent, error) {
	t, err := scanTorrent(s.db.QueryRowContext(ctx, `SELECT `+torrentCols+` FROM torrents t WHERE t.infohash = ?`, ih[:]))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT path, size FROM files WHERE infohash = ? ORDER BY idx`, ih[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f metadata.File
		if err := rows.Scan(&f.Path, &f.Size); err != nil {
			return nil, err
		}
		t.Files = append(t.Files, f)
	}
	return &t, rows.Err()
}

const searchWindow = 48 * time.Hour
const minInfohashPrefix = 6

// SearchOpts filters torrent searches within the rolling 48-hour window.
type SearchOpts struct {
	Query    string
	Category string
	Ext      string
	MinSize  int64
	MaxSize  int64
	Scraped  bool
	Limit    int
}

func searchFilters(opts SearchOpts) (string, []any, bool) {
	var b strings.Builder
	var args []any
	hasExtra := false
	if opts.Category != "" {
		b.WriteString(` AND t.category = ?`)
		args = append(args, opts.Category)
	}
	if ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(opts.Ext)), "."); ext != "" {
		b.WriteString(` AND t.top_ext = ?`)
		args = append(args, ext)
		hasExtra = true
	}
	if opts.MinSize > 0 {
		b.WriteString(` AND t.size >= ?`)
		args = append(args, opts.MinSize)
		hasExtra = true
	}
	if opts.MaxSize > 0 {
		b.WriteString(` AND t.size <= ?`)
		args = append(args, opts.MaxSize)
		hasExtra = true
	}
	if opts.Scraped {
		b.WriteString(` AND t.scraped_at > 0`)
		hasExtra = true
	}
	return b.String(), args, hasExtra
}

// Search matches names and paths with FTS, and matches infohashes by a hex
// prefix of at least six characters. Infohash range lookups use the existing
// BLOB index. Both kinds of results are restricted to the rolling 48-hour
// window; hash matches are listed first. Each whitespace-separated FTS term
// is quoted so user input cannot be interpreted as FTS5 syntax.
func (s *Store) Search(ctx context.Context, q, category string, limit int) ([]Torrent, error) {
	return s.SearchFiltered(ctx, SearchOpts{Query: q, Category: category, Limit: limit})
}

// SearchFiltered runs Search with optional extension, size-range and scraped filters.
func (s *Store) SearchFiltered(ctx context.Context, opts SearchOpts) ([]Torrent, error) {
	if opts.Limit <= 0 {
		return nil, nil
	}
	cutoff := time.Now().Add(-searchWindow).Unix()
	filterSQL, filterArgs, hasExtra := searchFilters(opts)
	var out []Torrent
	seen := make(map[krpc.ID]struct{})
	q := btihQuery(opts.Query)
	if lo, hi, ok := infohashPrefixBounds(q); ok {
		exact := len(strings.TrimSpace(q)) == 40
		hideMasked := !exact || hasExtra
		query := `SELECT ` + torrentCols + ` FROM torrents t
			WHERE t.infohash >= ? AND t.last_seen >= ?` + filterSQL
		if hideMasked {
			query += ` AND t.category != 'adult'`
		}
		args := append([]any{lo, cutoff}, filterArgs...)
		if hi != nil {
			query += ` AND t.infohash < ?`
			args = append(args, hi)
		}
		query += ` ORDER BY t.last_seen DESC LIMIT ?`
		args = append(args, opts.Limit)
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			t, err := scanTorrent(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if hideMasked && denylist.Lookup(t.Infohash) != denylist.None {
				continue
			}
			out = append(out, t)
			seen[t.Infohash] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	if len(out) >= opts.Limit {
		return out, nil
	}
	var terms []string
	for _, f := range strings.Fields(q) {
		if strings.IndexFunc(f, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue // punctuation-only terms tokenize to nothing
		}
		terms = append(terms, `"`+strings.ReplaceAll(f, `"`, `""`)+`"`)
	}
	var query string
	var args []any
	if len(terms) > 0 {
		query = `SELECT ` + torrentCols + ` FROM torrents_fts
			JOIN torrents t ON t.id = torrents_fts.rowid
			WHERE torrents_fts MATCH ? AND t.last_seen >= ? AND t.category != 'adult'` + filterSQL + `
			ORDER BY bm25(torrents_fts) LIMIT ?`
		args = append([]any{strings.Join(terms, " "), cutoff}, filterArgs...)
		args = append(args, opts.Limit)
	} else if strings.TrimSpace(q) == "" && (hasExtra || opts.Category != "") {
		query = `SELECT ` + torrentCols + ` FROM torrents t
			WHERE t.last_seen >= ? AND t.category != 'adult'` + filterSQL + `
			ORDER BY t.last_seen DESC LIMIT ?`
		args = append([]any{cutoff}, filterArgs...)
		args = append(args, opts.Limit)
	} else {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanTorrent(rows)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[t.Infohash]; ok {
			continue
		}
		// Words of a masked title must not find it (a hash lookup, which
		// reveals nothing, still can).
		if denylist.Lookup(t.Infohash) != denylist.None {
			continue
		}
		out = append(out, t)
		if len(out) == opts.Limit {
			break
		}
	}
	return out, rows.Err()
}

// btihQuery turns a pasted magnet link (magnet:?xt=urn:btih:…&dn=…) or a bare
// urn:btih:… into the plain hex infohash, so it matches like a typed hash.
// The hash may be 40 hex characters or the 32-character base32 form magnet
// links often use. Anything else comes back unchanged.
func btihQuery(q string) string {
	t := strings.TrimSpace(q)
	var hash string
	switch {
	case strings.HasPrefix(strings.ToLower(t), "magnet:"):
		u, err := url.Parse(t)
		if err != nil {
			return q
		}
		for _, xt := range u.Query()["xt"] {
			if len(xt) >= len("urn:btih:") && strings.EqualFold(xt[:len("urn:btih:")], "urn:btih:") {
				hash = xt[len("urn:btih:"):]
				break
			}
		}
	case strings.HasPrefix(strings.ToLower(t), "urn:btih:"):
		hash = t[len("urn:btih:"):]
	}
	switch len(hash) {
	case 40:
		if _, err := hex.DecodeString(hash); err == nil {
			return strings.ToLower(hash)
		}
	case 32:
		if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(hash)); err == nil && len(raw) == 20 {
			return hex.EncodeToString(raw)
		}
	}
	return q
}

// infohashPrefixBounds converts a hex prefix into a half-open byte range for
// the indexed, fixed-width infohash column. An all-f prefix has no upper bound.
func infohashPrefixBounds(q string) (lo, hi []byte, ok bool) {
	prefix := strings.ToLower(strings.TrimSpace(q))
	if len(prefix) < minInfohashPrefix || len(prefix) > 40 {
		return nil, nil, false
	}
	for i := range prefix {
		if !((prefix[i] >= '0' && prefix[i] <= '9') || (prefix[i] >= 'a' && prefix[i] <= 'f')) {
			return nil, nil, false
		}
	}
	lo, err := hex.DecodeString(prefix + strings.Repeat("0", 40-len(prefix)))
	if err != nil {
		return nil, nil, false
	}
	upper := []byte(prefix)
	for i := len(upper) - 1; i >= 0; i-- {
		if upper[i] == 'f' {
			continue
		}
		if upper[i] == '9' {
			upper[i] = 'a' // the next hex digit, not the next ASCII character
		} else {
			upper[i]++
		}
		upper = upper[:i+1]
		hi, err = hex.DecodeString(string(upper) + strings.Repeat("0", 40-len(upper)))
		if err != nil {
			return nil, nil, false
		}
		break
	}
	return lo, hi, true
}

func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM torrents`).Scan(&n)
	return n, err
}

// Prune deletes torrents (with files and FTS rows) whose last_seen is before
// cutoff, in batches, then old metrics and snapshots.
func (s *Store) Prune(ctx context.Context, cutoff time.Time, batch int) (int, error) {
	total := 0
	for {
		n, err := s.pruneBatch(ctx, cutoff.Unix(), batch)
		total += n
		if err != nil || n < batch {
			if err != nil {
				return total, err
			}
			break
		}
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM metrics WHERE minute < ?`, cutoff.Unix()); err != nil {
		return total, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM reports WHERE last_at < ?`, cutoff.Add(-ReportRetention).Unix()); err != nil {
		return total, err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM snapshots WHERE at < ?`, cutoff.Unix())
	return total, err
}

// ReportRetention is how long reports are kept past the prune cutoff, so the
// operator can still act on them after the torrent leaves the window.
const ReportRetention = 7 * 24 * time.Hour

// The stored safety version identifies the rules that classified this row.
// File lists contain metadata only; no file contents or visitor data are saved.
// A report snapshot keeps at most 200 files, each path cut to 512 characters,
// so reports against huge torrents cannot make the database grow without
// bound (the operator needs enough to judge, not the whole listing).
const reportSnapshotSQL = `INSERT INTO report_snapshots
	(infohash, reason, name, category, size, file_count, files_json, rules_version, captured_at, source)
	SELECT r.infohash, r.reason, t.name, t.category, t.size, t.file_count,
		(SELECT json_group_array(json_object('path', path, 'size', size)) FROM
			(SELECT substr(path, 1, 512) AS path, size FROM files WHERE infohash = t.infohash ORDER BY idx LIMIT 200)),
		COALESCE((SELECT value FROM meta WHERE key = 'safety_rules_version'), 'unknown'), ?, ?
	FROM reports r JOIN torrents t ON t.infohash = r.infohash`

// Report records a visitor report of a stored torrent and returns how many
// times it has now been reported for reason, or 0 when the torrent is not
// stored (nothing is recorded then).
func (s *Store) Report(ctx context.Context, ih krpc.ID, reason string, at time.Time) (int, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int
	err = tx.QueryRowContext(ctx, `INSERT INTO reports (infohash, reason, count, first_at, last_at)
		SELECT ?, ?, 1, ?, ? WHERE EXISTS (SELECT 1 FROM torrents WHERE infohash = ?)
		ON CONFLICT (infohash, reason) DO UPDATE SET count = count + 1, last_at = excluded.last_at
		RETURNING count`, ih[:], reason, at.Unix(), at.Unix(), ih[:]).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if n == 1 {
		if _, err := tx.ExecContext(ctx, reportSnapshotSQL+`
			WHERE r.infohash = ? AND r.reason = ?
			ON CONFLICT (infohash, reason) DO NOTHING`, at.Unix(), "report", ih[:], reason); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.wrote()
	return n, nil
}

func (s *Store) pruneBatch(ctx context.Context, cutoff int64, batch int) (int, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, infohash FROM torrents WHERE last_seen < ? LIMIT ?`, cutoff, batch)
	if err != nil {
		return 0, err
	}
	type victim struct {
		rowid int64
		ih    []byte
	}
	var vs []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.rowid, &v.ih); err != nil {
			rows.Close()
			return 0, err
		}
		vs = append(vs, v)
	}
	rows.Close()
	for _, v := range vs {
		for _, q := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM torrents_fts WHERE rowid = ?`, v.rowid},
			{`DELETE FROM files WHERE infohash = ?`, v.ih},
			{`DELETE FROM torrents WHERE id = ?`, v.rowid},
		} {
			if _, err := tx.ExecContext(ctx, q.sql, q.arg); err != nil {
				return 0, err
			}
		}
	}
	return len(vs), tx.Commit()
}

// Delete removes one torrent with its files and search entry, reporting
// whether it was stored.
func (s *Store) Delete(ctx context.Context, ih krpc.ID) (bool, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int64
	switch err := tx.QueryRowContext(ctx, `SELECT id FROM torrents WHERE infohash = ?`, ih[:]).Scan(&id); {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	}
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM torrents_fts WHERE rowid = ?`, id},
		{`DELETE FROM files WHERE infohash = ?`, ih[:]},
		{`DELETE FROM torrents WHERE id = ?`, id},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.arg); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.wrote()
	return true, nil
}

// SweepResult counts what Sweep changed.
type SweepResult struct {
	Checked, Deleted, Recategorized, Unmasked int
}

// Sweep re-applies content-safety rules to every stored torrent: rows for
// which blocked returns true are deleted (with files and search entry), and
// rows for which adult returns true are recategorised as adultCategory, and
// rows in adultCategory for which adult is now false get the category
// classify gives them (Unmasked), so a narrowed rule unmasks them. It runs at
// startup so rows stored under older rules are brought up to date.
func (s *Store) Sweep(ctx context.Context, blocked, adult func(name string, files []metadata.File) bool,
	classify func(name string, files []metadata.File) string, adultCategory string, batch int) (SweepResult, error) {
	var res SweepResult
	var after int64
	for {
		type row struct {
			id       int64
			ih       []byte
			name     string
			category string
			files    []metadata.File
		}
		rows, err := s.db.QueryContext(ctx, `SELECT id, infohash, name, category FROM torrents WHERE id > ? ORDER BY id LIMIT ?`, after, batch)
		if err != nil {
			return res, err
		}
		var rs []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.ih, &r.name, &r.category); err != nil {
				rows.Close()
				return res, err
			}
			rs = append(rs, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}
		if len(rs) == 0 {
			return res, nil
		}
		// One query loads the files of the whole batch.
		byIH := make(map[string]int, len(rs))
		args := make([]any, len(rs))
		for i, r := range rs {
			byIH[string(r.ih)] = i
			args[i] = r.ih
		}
		fr, err := s.db.QueryContext(ctx, `SELECT infohash, path, size FROM files WHERE infohash IN (?`+
			strings.Repeat(", ?", len(rs)-1)+`) ORDER BY infohash, idx`, args...)
		if err != nil {
			return res, err
		}
		for fr.Next() {
			var (
				ih []byte
				f  metadata.File
			)
			if err := fr.Scan(&ih, &f.Path, &f.Size); err != nil {
				fr.Close()
				return res, err
			}
			if i, ok := byIH[string(ih)]; ok {
				rs[i].files = append(rs[i].files, f)
			}
		}
		fr.Close()
		if err := fr.Err(); err != nil {
			return res, err
		}
		s.wmu.Lock()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			s.wmu.Unlock()
			return res, err
		}
		for _, r := range rs {
			res.Checked++
			switch {
			case blocked(r.name, r.files):
				for _, q := range []struct {
					sql string
					arg any
				}{
					{`DELETE FROM torrents_fts WHERE rowid = ?`, r.id},
					{`DELETE FROM files WHERE infohash = ?`, r.ih},
					{`DELETE FROM torrents WHERE id = ?`, r.id},
				} {
					if _, err = tx.ExecContext(ctx, q.sql, q.arg); err != nil {
						break
					}
				}
				res.Deleted++
			case r.category != adultCategory && adult(r.name, r.files):
				if _, err = tx.ExecContext(ctx, `UPDATE torrents SET category = ? WHERE id = ?`, adultCategory, r.id); err == nil {
					// Its words must stop matching searches too.
					_, err = tx.ExecContext(ctx, `DELETE FROM torrents_fts WHERE rowid = ?`, r.id)
				}
				res.Recategorized++
			case r.category == adultCategory && !adult(r.name, r.files):
				if c := classify(r.name, r.files); c != adultCategory {
					if _, err = tx.ExecContext(ctx, `UPDATE torrents SET category = ? WHERE id = ?`, c, r.id); err == nil {
						// Adult rows have no search entry; restore it.
						paths := make([]string, len(r.files))
						for i, f := range r.files {
							paths[i] = f.Path
						}
						if _, err = tx.ExecContext(ctx, `DELETE FROM torrents_fts WHERE rowid = ?`, r.id); err == nil {
							_, err = tx.ExecContext(ctx, `INSERT INTO torrents_fts (rowid, name, paths) VALUES (?, ?, ?)`,
								r.id, r.name, strings.Join(paths, "\n"))
						}
					}
					res.Unmasked++
				}
			}
			if err != nil {
				tx.Rollback()
				s.wmu.Unlock()
				return res, err
			}
		}
		err = tx.Commit()
		s.wmu.Unlock()
		if err != nil {
			return res, err
		}
		after = rs[len(rs)-1].id
	}
}
