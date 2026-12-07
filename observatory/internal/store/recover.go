package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"modernc.org/sqlite"
)

// IsCorrupt reports whether err means the database file itself is damaged
// (as opposed to a busy lock, a full disk or a bad query).
func IsCorrupt(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	// The low byte is the primary result code; the rest is the extended code
	// (SQLITE_CORRUPT_VTAB, SQLITE_CORRUPT_INDEX and so on).
	switch se.Code() & 0xff {
	case sqliteCorrupt, sqliteNotADB:
		return true
	}
	return false
}

const (
	sqliteCorrupt = 11 // SQLITE_CORRUPT
	sqliteNotADB  = 26 // SQLITE_NOTADB
)

// MarkForReset asks the next OpenOrRecover to set the database aside and
// start fresh (used when an integrity check fails while running).
func MarkForReset(path string) error {
	return os.WriteFile(path+".reset", []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
}

// quarantine renames the database and its WAL/SHM files to
// <name>.corrupt-<unix>[-wal|-shm], keeping them for inspection.
func quarantine(path string, now time.Time) error {
	suffix := fmt.Sprintf(".corrupt-%d", now.Unix())
	for _, ext := range []string{"", "-wal", "-shm"} {
		if err := os.Rename(path+ext, path+suffix+ext); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// OpenOrRecover opens the store. If a reset was requested, or the file is
// damaged, it sets the old files aside and starts with an empty store; the
// torrent window refills from the network within hours.
func OpenOrRecover(path string, now time.Time) (*Store, bool, error) {
	if _, err := os.Stat(path + ".reset"); err == nil {
		if err := quarantine(path, now); err != nil {
			return nil, false, fmt.Errorf("reset requested but the old database could not be moved aside: %w", err)
		}
		os.Remove(path + ".reset")
		s, err := Open(path)
		if err == nil {
			restoreModeration(s, path)
		}
		return s, true, err
	}
	s, err := Open(path)
	if err == nil || !IsCorrupt(err) {
		return s, false, err
	}
	if qerr := quarantine(path, now); qerr != nil {
		return nil, false, fmt.Errorf("database is corrupt (%v) and could not be moved aside: %w", err, qerr)
	}
	s, err = Open(path)
	if err == nil {
		restoreModeration(s, path)
	}
	return s, true, err
}

// moderationTables are the tables a fresh database cannot rebuild from the
// network, each with the columns copied from a backup (the columns every
// backup has; later ones take their defaults).
var moderationTables = []struct{ name, cols string }{
	{"moderation_overrides", "infohash, action, updated_at"},
	{"reports", "infohash, reason, count, first_at, last_at"},
	{"report_snapshots", "infohash, reason, name, category, size, file_count, files_json, rules_version, captured_at, source"},
	{"report_reviews", "infohash, reason, action, reviewed_count, reviewed_at"},
}

// newestBackup returns the most recent database copy deploy/backup.sh wrote
// next to the database (<data>/backups/dhtviz-<timestamp>.db), or "".
func newestBackup(dbPath string) string {
	m, _ := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", "*.db"))
	if len(m) == 0 {
		return ""
	}
	sort.Strings(m) // timestamped names sort oldest to newest
	return m[len(m)-1]
}

// restoreCommand is the sqlite3 command that does by hand what
// restoreModeration does, logged so an operator can repeat or adapt it.
func restoreCommand(dbPath, backup string) string {
	sql := "ATTACH '" + backup + "' AS bk;"
	for _, t := range moderationTables {
		sql += fmt.Sprintf(" INSERT OR IGNORE INTO main.%[1]s (%[2]s) SELECT %[2]s FROM bk.%[1]s;", t.name, t.cols)
	}
	return fmt.Sprintf("sqlite3 %q %q", dbPath, sql)
}

// restoreModeration copies the moderation tables from the newest backup into
// the fresh database s, so a recovery does not silently unmask or unblock
// torrents. It is best effort: a missing, damaged or older-schema backup is
// logged, together with the manual command, and the store starts without it.
func restoreModeration(s *Store, dbPath string) {
	backup := newestBackup(dbPath)
	if backup == "" {
		slog.Error("no backup found under data/backups: moderation overrides and reports were NOT restored; "+
			"the denylist.txt file still applies, and visitors can report titles again",
			"dir", filepath.Join(filepath.Dir(dbPath), "backups"))
		return
	}
	cmd := restoreCommand(dbPath, backup)
	if err := s.restoreFrom(context.Background(), backup); err != nil {
		slog.Error("could not restore moderation data from the newest backup; restore it by hand with the service stopped",
			"backup", backup, "err", err, "command", cmd)
		return
	}
	slog.Warn("restored moderation data from the newest backup (changes since it was taken are lost); to repeat it by hand",
		"backup", backup, "command", cmd)
}

// restoreFrom copies the moderation tables from the database file backup.
// Rows already present are kept. A table the backup lacks is skipped.
func (s *Store) restoreFrom(ctx context.Context, backup string) (err error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS bk`, backup); err != nil {
		return err
	}
	defer func() {
		if _, derr := conn.ExecContext(ctx, `DETACH DATABASE bk`); err == nil {
			err = derr
		}
	}()
	for _, t := range moderationTables {
		var n int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM bk.sqlite_master WHERE type = 'table' AND name = ?`, t.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf(`INSERT OR IGNORE INTO main.%[1]s (%[2]s) SELECT %[2]s FROM bk.%[1]s`, t.name, t.cols)); err != nil {
			return fmt.Errorf("restore %s: %w", t.name, err)
		}
	}
	return nil
}

// QuickCheck runs SQLite's quick_check and returns an error unless it is ok.
func (s *Store) QuickCheck(ctx context.Context) error {
	var res string
	if err := s.db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("sqlite quick_check: %s", res)
	}
	return nil
}
