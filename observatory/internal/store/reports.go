package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

// ReportRecord is private moderation evidence, never a public wire type.
type ReportRecord struct {
	Infohash                             string
	Reason                               string
	Count                                int
	FirstAt, LastAt                      int64
	Name, Category, RulesVersion, Source string
	Size                                 int64
	FileCount                            int
	CapturedAt                           int64
	HasSnapshot                          bool
	Files                                []ReportFile
	ReviewAction                         string
	ReviewedCount                        int
	ReviewedAt                           int64
	ReviewRevision                       int64
	CurrentCategory                      string
	Stored                               bool
	Restriction                          denylist.Action
	// Override is the dashboard decision stored for this hash ("mask", "block"
	// or ""), apart from classifier and denylist.txt restrictions.
	Override string
}

type ReportFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// Addressed is derived from live protection, never from the saved evidence.
// Masking addresses adult exposure only; other allegations still need review.
// An expired torrent alone is not a resolution: it may be collected again.
func (r ReportRecord) Addressed() bool {
	return r.Restriction == denylist.Block || (r.Reason == "adult" && r.Masked())
}

func (r ReportRecord) Masked() bool {
	return r.Restriction >= denylist.Mask || r.CurrentCategory == "adult"
}

func (r ReportRecord) Pending() bool {
	if r.Addressed() {
		return false
	}
	if r.ReviewAction == "" || r.Count > r.ReviewedCount {
		return true
	}
	// Dismissal closes an allegation. A mask decision alone cannot close abuse
	// or other reports, and a lost mask/block must reopen restrictive decisions.
	return r.ReviewAction != "dismiss"
}

func (r ReportRecord) Status() string {
	if r.Addressed() {
		return "addressed"
	}
	if r.Pending() {
		return "pending"
	}
	return "reviewed"
}

func (r ReportRecord) ReviewVersion() string {
	return strconv.FormatInt(r.ReviewRevision, 10)
}

const reportColumns = `lower(hex(r.infohash)), r.reason, r.count, r.first_at, r.last_at,
 COALESCE(s.name,''), COALESCE(s.category,''), COALESCE(s.size,0), COALESCE(s.file_count,0),
 COALESCE(s.rules_version,''), COALESCE(s.captured_at,0), COALESCE(s.source,''), s.infohash IS NOT NULL,
 COALESCE(v.action,''), COALESCE(v.reviewed_count,0), COALESCE(v.reviewed_at,0), COALESCE(v.revision,0),
 COALESCE(t.category,''), t.infohash IS NOT NULL, COALESCE(m.action,'')`
const reportJoins = ` FROM reports r LEFT JOIN report_snapshots s USING(infohash,reason)
 LEFT JOIN report_reviews v USING(infohash,reason)
 LEFT JOIN torrents t ON t.infohash=r.infohash
 LEFT JOIN moderation_overrides m ON m.infohash=r.infohash`

func scanReport(row interface{ Scan(...any) error }, restrictions map[krpc.ID]denylist.Action, files *string) (ReportRecord, error) {
	var r ReportRecord
	var override string
	args := []any{&r.Infohash, &r.Reason, &r.Count, &r.FirstAt, &r.LastAt, &r.Name, &r.Category, &r.Size, &r.FileCount,
		&r.RulesVersion, &r.CapturedAt, &r.Source, &r.HasSnapshot, &r.ReviewAction, &r.ReviewedCount, &r.ReviewedAt, &r.ReviewRevision,
		&r.CurrentCategory, &r.Stored, &override}
	if files != nil {
		args = append(args, files)
	}
	err := row.Scan(args...)
	if err != nil {
		return r, err
	}
	ih, err := krpc.ParseHexID(r.Infohash)
	if err != nil {
		return r, err
	}
	r.Override = override
	r.Restriction = restrictions[ih]
	if override == "block" {
		r.Restriction = denylist.Block
	} else if override == "mask" {
		r.Restriction = max(r.Restriction, denylist.Mask)
	}
	return r, err
}

type ReportPage struct {
	Reports                      []ReportRecord
	More                         bool
	Pending, Addressed, Reviewed int
}

// Reports derives status and counts from one SQLite read snapshot and one
// denylist snapshot. Filter before pagination, including manual file fixes.
// Only the requested page is retained; large evidence JSON is not read here.
func (s *Store) Reports(ctx context.Context, status, reason string, offset int, list *denylist.List) (ReportPage, error) {
	var page ReportPage
	restrictions := list.Snapshot()
	rows, err := s.db.QueryContext(ctx, `SELECT `+reportColumns+reportJoins+`
 WHERE (? = '' OR r.reason = ?) ORDER BY r.last_at DESC,r.infohash,r.reason`, reason, reason)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	matched := 0
	for rows.Next() {
		r, err := scanReport(rows, restrictions, nil)
		if err != nil {
			return page, err
		}
		state := r.Status()
		switch state {
		case "pending":
			page.Pending++
		case "addressed":
			page.Addressed++
		case "reviewed":
			page.Reviewed++
		}
		if status != "all" && status != state {
			continue
		}
		if matched >= offset && len(page.Reports) < 50 {
			page.Reports = append(page.Reports, r)
		} else if matched >= offset+50 {
			page.More = true
		}
		matched++
	}
	return page, rows.Err()
}

func (s *Store) ReportEvidence(ctx context.Context, ih krpc.ID, reason string, list *denylist.List) (*ReportRecord, error) {
	var files string
	r, err := scanReport(s.db.QueryRowContext(ctx, `SELECT `+reportColumns+`, COALESCE(s.files_json,'[]')`+reportJoins+` WHERE r.infohash=? AND r.reason=?`, ih[:], reason), list.Snapshot(), &files)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.HasSnapshot {
		if err := json.Unmarshal([]byte(files), &r.Files); err != nil {
			return nil, err
		}
	}
	return &r, nil
}

var ErrReportChanged = errors.New("report changed or expired; refresh before reviewing")

type overrideReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readOverrides(ctx context.Context, db overrideReader) (map[krpc.ID]denylist.Action, error) {
	rows, err := db.QueryContext(ctx, `SELECT infohash,action FROM moderation_overrides`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[krpc.ID]denylist.Action{}
	for rows.Next() {
		var b []byte
		var action string
		if err := rows.Scan(&b, &action); err != nil {
			return nil, err
		}
		var ih krpc.ID
		copy(ih[:], b)
		if action == "block" {
			out[ih] = denylist.Block
		} else {
			out[ih] = denylist.Mask
		}
	}
	return out, rows.Err()
}

func (s *Store) ModerationOverrides(ctx context.Context) (map[krpc.ID]denylist.Action, error) {
	return readOverrides(ctx, s.db)
}

// ReviewReport atomically records the decision, persists any restriction, and
// deletes blocked metadata. It refuses stale forms when new reports arrived.
// The returned immutable snapshot is published to the live denylist by the caller.
func (s *Store) ReviewReport(ctx context.Context, ih krpc.ID, reason, action string, count int, reviewVersion string, at time.Time) (map[krpc.ID]denylist.Action, error) {
	if action != "mask" && action != "block" && action != "dismiss" {
		return nil, fmt.Errorf("invalid review action")
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var current ReportRecord
	err = tx.QueryRowContext(ctx, `SELECT r.count, COALESCE(v.action,''), COALESCE(v.reviewed_count,0), COALESCE(v.reviewed_at,0), COALESCE(v.revision,0)
 FROM reports r LEFT JOIN report_reviews v USING(infohash,reason) WHERE r.infohash=? AND r.reason=?`, ih[:], reason).
		Scan(&current.Count, &current.ReviewAction, &current.ReviewedCount, &current.ReviewedAt, &current.ReviewRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReportChanged
	}
	if err != nil {
		return nil, err
	}
	if current.Count != count || current.ReviewVersion() != reviewVersion {
		return nil, ErrReportChanged
	}
	if action != "dismiss" {
		_, err = tx.ExecContext(ctx, `INSERT INTO moderation_overrides(infohash,action,updated_at) VALUES(?,?,?)
  ON CONFLICT(infohash) DO UPDATE SET action=CASE WHEN moderation_overrides.action='block' THEN 'block' ELSE excluded.action END,updated_at=excluded.updated_at`, ih[:], action, at.Unix())
		if err != nil {
			return nil, err
		}
	}
	if action == "block" {
		for _, q := range []string{`DELETE FROM torrents_fts WHERE rowid IN (SELECT id FROM torrents WHERE infohash=?)`, `DELETE FROM files WHERE infohash=?`, `DELETE FROM torrents WHERE infohash=?`} {
			if _, err := tx.ExecContext(ctx, q, ih[:]); err != nil {
				return nil, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO report_reviews(infohash,reason,action,reviewed_count,reviewed_at) VALUES(?,?,?,?,?)
 ON CONFLICT(infohash,reason) DO UPDATE SET action=excluded.action,reviewed_count=excluded.reviewed_count,reviewed_at=excluded.reviewed_at,revision=report_reviews.revision+1`, ih[:], reason, action, count, at.Unix())
	if err != nil {
		return nil, err
	}
	overrides, err := readOverrides(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.wrote()
	return overrides, nil
}

// RemoveMask lifts a dashboard mask (never a block: a block deleted metadata
// and stays). It refuses a stale form the same way ReviewReport does, and it
// bumps the revision of every review of this hash so other open forms go stale.
// The report then needs review again, because its protection is gone. The
// returned snapshot is published to the live denylist by the caller.
func (s *Store) RemoveMask(ctx context.Context, ih krpc.ID, reason, reviewVersion string) (map[krpc.ID]denylist.Action, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var revision int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(v.revision,0) FROM reports r LEFT JOIN report_reviews v USING(infohash,reason) WHERE r.infohash=? AND r.reason=?`, ih[:], reason).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReportChanged
	}
	if err != nil {
		return nil, err
	}
	if strconv.FormatInt(revision, 10) != reviewVersion {
		return nil, ErrReportChanged
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM moderation_overrides WHERE infohash=? AND action='mask'`, ih[:])
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrReportChanged // no dashboard mask to lift (or it is a block)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE report_reviews SET revision=revision+1 WHERE infohash=?`, ih[:]); err != nil {
		return nil, err
	}
	overrides, err := readOverrides(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.wrote()
	return overrides, nil
}
