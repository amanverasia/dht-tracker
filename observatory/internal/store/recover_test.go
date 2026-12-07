package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenOrRecoverQuarantinesCorruptDB(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dhtviz.db")
	os.WriteFile(path, []byte(strings.Repeat("this is not a sqlite database ", 400)), 0o644)
	if _, err := Open(path); err == nil || !IsCorrupt(err) {
		t.Fatalf("Open on garbage: err = %v, want a corruption error", err)
	}
	now := time.Unix(1_800_000_000, 0)
	s, recovered, err := OpenOrRecover(path, now)
	if err != nil || !recovered {
		t.Fatalf("recovered=%v err=%v", recovered, err)
	}
	defer s.Close()
	if _, err := os.Stat(path + ".corrupt-1800000000"); err != nil {
		t.Fatalf("corrupt copy not kept: %v", err)
	}
	if n, err := s.Count(context.Background()); err != nil || n != 0 {
		t.Fatalf("fresh store: n=%d err=%v", n, err)
	}
}

func TestResetMarkerForcesFreshStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dhtviz.db")
	s, _, err := OpenOrRecover(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.Insert(context.Background(), torrent("Kept?", time.Now()))
	s.Close()
	if err := MarkForReset(path); err != nil {
		t.Fatal(err)
	}
	s, recovered, err := OpenOrRecover(path, time.Unix(1_800_000_001, 0))
	if err != nil || !recovered {
		t.Fatalf("recovered=%v err=%v", recovered, err)
	}
	defer s.Close()
	if n, _ := s.Count(context.Background()); n != 0 {
		t.Fatalf("store not reset: %d rows", n)
	}
	if _, err := os.Stat(path + ".reset"); !os.IsNotExist(err) {
		t.Fatal("reset marker not removed")
	}
}

func TestQuickCheckHealthy(t *testing.T) {
	s := open(t)
	if err := s.QuickCheck(context.Background()); err != nil {
		t.Fatalf("quick_check on a healthy db: %v", err)
	}
	if IsCorrupt(nil) || IsCorrupt(os.ErrNotExist) {
		t.Fatal("IsCorrupt false positives")
	}
}

func TestRecoveryRestoresModerationFromNewestBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dhtviz.db")
	ctx := context.Background()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old, newer := bytes20(1), bytes20(2)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB().ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO moderation_overrides VALUES (?, 'mask', 1)`, old)
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	exec(`VACUUM INTO ?`, filepath.Join(dir, "backups", "dhtviz-20260101T000000Z.db"))
	exec(`INSERT INTO moderation_overrides VALUES (?, 'block', 2)`, newer)
	exec(`INSERT INTO reports VALUES (?, 'adult', 3, 10, 20)`, newer)
	exec(`INSERT INTO report_reviews (infohash, reason, action, reviewed_count, reviewed_at) VALUES (?, 'adult', 'block', 3, 30)`, newer)
	exec(`VACUUM INTO ?`, filepath.Join(dir, "backups", "dhtviz-20260102T000000Z.db"))
	exec(`DELETE FROM moderation_overrides`)
	s.Close()
	os.WriteFile(path, []byte(strings.Repeat("this is not a sqlite database ", 400)), 0o644)

	s, recovered, err := OpenOrRecover(path, time.Unix(1_800_000_000, 0))
	if err != nil || !recovered {
		t.Fatalf("recovered=%v err=%v", recovered, err)
	}
	defer s.Close()
	m, err := s.ModerationOverrides(ctx)
	if err != nil || len(m) != 2 {
		t.Fatalf("overrides after recovery = %v, err %v; want both rows of the newest backup", m, err)
	}
	var n int
	s.DB().QueryRow(`SELECT count(*) FROM reports`).Scan(&n)
	var r int
	s.DB().QueryRow(`SELECT count(*) FROM report_reviews`).Scan(&r)
	if n != 1 || r != 1 {
		t.Fatalf("reports=%d reviews=%d, want 1 and 1", n, r)
	}
}

func TestRecoveryWithoutBackupStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dhtviz.db")
	os.WriteFile(path, []byte(strings.Repeat("junk ", 2000)), 0o644)
	s, recovered, err := OpenOrRecover(path, time.Now())
	if err != nil || !recovered {
		t.Fatalf("recovered=%v err=%v", recovered, err)
	}
	defer s.Close()
	if m, _ := s.ModerationOverrides(context.Background()); len(m) != 0 {
		t.Fatalf("overrides = %v, want none", m)
	}
}

func TestIsCorruptMatchesSQLiteCodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	os.WriteFile(path, []byte(strings.Repeat("not a database ", 500)), 0o644)
	_, err := Open(path)
	if !IsCorrupt(err) || !IsCorrupt(fmt.Errorf("wrapped: %w", err)) {
		t.Fatalf("garbage file: IsCorrupt(%v) = false", err)
	}
	if IsCorrupt(errors.New("database disk image is malformed")) {
		t.Fatal("a plain string is not an sqlite error code")
	}
}

func bytes20(b byte) []byte { return bytes.Repeat([]byte{b}, 20) }
