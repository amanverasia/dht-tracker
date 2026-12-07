package store

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

func open(t *testing.T) *Store {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func torrent(name string, seen time.Time) Torrent {
	return Torrent{
		Infohash: krpc.RandomID(), Name: name, Size: 3000, FileCount: 2, Category: "video",
		FirstSeen: seen, LastSeen: seen, Source: "sample", Seeders: 5, Leechers: 2, ScrapedAt: seen,
		Files: []metadata.File{{Path: name + "/movie.mkv", Size: 2000}, {Path: name + "/extras/featurette.mkv", Size: 1000}},
	}
}

func TestInsertGetAndDuplicate(t *testing.T) {
	s, ctx := open(t), context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	tr := torrent("Some Movie", t0)
	added, err := s.Insert(ctx, tr)
	if err != nil || !added {
		t.Fatalf("insert: added=%v err=%v", added, err)
	}
	tr2 := tr
	tr2.LastSeen = t0.Add(time.Hour)
	added, err = s.Insert(ctx, tr2)
	if err != nil || added {
		t.Fatalf("duplicate insert: added=%v err=%v", added, err)
	}
	got, err := s.Get(ctx, tr.Infohash)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Some Movie" || len(got.Files) != 2 || got.Files[1].Path != "Some Movie/extras/featurette.mkv" {
		t.Fatalf("got %+v", got)
	}
	if !got.LastSeen.Equal(t0.Add(time.Hour)) || !got.FirstSeen.Equal(t0) {
		t.Fatalf("first=%v last=%v", got.FirstSeen, got.LastSeen)
	}
	if missing, err := s.Get(ctx, krpc.RandomID()); err != nil || missing != nil {
		t.Fatalf("missing = %v, %v", missing, err)
	}
}

func TestTouchAndSwarm(t *testing.T) {
	s, ctx := open(t), context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	tr := torrent("x", t0)
	s.Insert(ctx, tr)
	if ok, err := s.Touch(ctx, krpc.RandomID(), t0); err != nil || ok {
		t.Fatalf("touch missing: %v %v", ok, err)
	}
	if ok, _ := s.Touch(ctx, tr.Infohash, t0.Add(time.Minute)); !ok {
		t.Fatal("touch existing returned false")
	}
	if err := s.UpdateSwarm(ctx, tr.Infohash, 99, 7, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, tr.Infohash)
	// A rescrape says nothing about whether the torrent is still announced,
	// so it must not keep the row inside the 48 h window (#9).
	if got.Seeders != 99 || got.Leechers != 7 || !got.LastSeen.Equal(t0.Add(time.Minute)) {
		t.Fatalf("got %+v", got)
	}
	if !got.ScrapedAt.Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("scraped_at = %v", got.ScrapedAt)
	}
}

func TestSearch(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	s.Insert(ctx, torrent("Ubuntu Desktop", now))
	s.Insert(ctx, torrent("Blender Release", now))
	res, err := s.Search(ctx, "ubuntu", "", 10)
	if err != nil || len(res) != 1 || res[0].Name != "Ubuntu Desktop" {
		t.Fatalf("by name: %v %v", res, err)
	}
	res, err = s.Search(ctx, "featurette", "", 10)
	if err != nil || len(res) != 2 {
		t.Fatalf("by file path: %d %v", len(res), err)
	}
	for _, q := range []string{`foo" OR`, `"`, `*`, `NEAR(`, ""} {
		if _, err := s.Search(ctx, q, "", 10); err != nil {
			t.Errorf("Search(%q) error: %v", q, err)
		}
	}
}

func TestSearchByMagnetLink(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	tr := torrent("Zork Quest", now)
	s.Insert(ctx, tr)
	s.Insert(ctx, torrent("Another Thing", now))
	hexHash := tr.Infohash.String()
	b32 := base32.StdEncoding.EncodeToString(tr.Infohash[:])
	for _, q := range []string{
		"magnet:?xt=urn:btih:" + hexHash + "&dn=whatever&tr=udp%3A%2F%2Ftracker.example%3A80",
		"MAGNET:?dn=x&xt=urn:btih:" + strings.ToUpper(hexHash),
		"urn:btih:" + hexHash,
		"magnet:?xt=urn:btih:" + b32 + "&dn=Zork",
	} {
		res, err := s.Search(ctx, q, "", 10)
		if err != nil || len(res) != 1 || res[0].Name != "Zork Quest" {
			t.Errorf("Search(%q) = %v, %v", q, res, err)
		}
	}
	for _, q := range []string{"magnet:?xt=urn:btih:abc", "magnet:?dn=nothing", "urn:btih:", "magnet:?xt=urn:btmh:1220" + hexHash} {
		if _, err := s.Search(ctx, q, "", 10); err != nil {
			t.Errorf("Search(%q) error: %v", q, err)
		}
	}
}

func TestPruneRemovesExpiredEverywhere(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	old := torrent("Ancient Thing", now.Add(-49*time.Hour))
	fresh := torrent("Fresh Thing", now.Add(-time.Hour))
	s.Insert(ctx, old)
	s.Insert(ctx, fresh)
	s.DB().Exec(`INSERT INTO metrics(minute, key, value) VALUES (?, 'x', 1), (?, 'x', 2)`, now.Add(-49*time.Hour).Unix(), now.Unix())
	s.DB().Exec(`INSERT INTO snapshots(at, data) VALUES (?, '{}'), (?, '{}')`, now.Add(-49*time.Hour).Unix(), now.Unix())

	n, err := s.Prune(ctx, now.Add(-48*time.Hour), 1)
	if err != nil || n != 1 {
		t.Fatalf("pruned %d, err %v", n, err)
	}
	if got, _ := s.Get(ctx, old.Infohash); got != nil {
		t.Fatal("old torrent still present")
	}
	if res, _ := s.Search(ctx, "ancient", "", 10); len(res) != 0 {
		t.Fatal("old torrent still searchable")
	}
	var files, metrics, snaps int
	s.DB().QueryRow(`SELECT count(*) FROM files WHERE infohash = ?`, old.Infohash[:]).Scan(&files)
	s.DB().QueryRow(`SELECT count(*) FROM metrics`).Scan(&metrics)
	s.DB().QueryRow(`SELECT count(*) FROM snapshots`).Scan(&snaps)
	if files != 0 || metrics != 1 || snaps != 1 {
		t.Fatalf("files=%d metrics=%d snapshots=%d", files, metrics, snaps)
	}
	if c, _ := s.Count(ctx); c != 1 {
		t.Fatalf("count = %d", c)
	}
}

func TestTopBySeeders(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	var ids []krpc.ID
	for _, seeds := range []int{3, 50, 10} {
		tr := torrent("t", now)
		tr.Seeders = seeds
		s.Insert(ctx, tr)
		ids = append(ids, tr.Infohash)
	}
	top, err := s.TopBySeeders(ctx, 2)
	if err != nil || len(top) != 2 || top[0] != ids[1] || top[1] != ids[2] {
		t.Fatalf("top = %v err = %v", top, err)
	}
}

func TestTouchManyReportsMissing(t *testing.T) {
	s, ctx := open(t), context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	a, b := torrent("a", t0), torrent("b", t0)
	s.Insert(ctx, a)
	s.Insert(ctx, b)
	gone := krpc.RandomID()
	missing, err := s.TouchMany(ctx, []krpc.ID{a.Infohash, gone, b.Infohash}, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != gone {
		t.Fatalf("missing = %v", missing)
	}
	for _, ih := range []krpc.ID{a.Infohash, b.Infohash} {
		got, _ := s.Get(ctx, ih)
		if !got.LastSeen.Equal(t0.Add(time.Hour)) {
			t.Fatalf("last_seen = %v", got.LastSeen)
		}
	}
	// last_seen never moves backwards.
	s.TouchMany(ctx, []krpc.ID{a.Infohash}, t0)
	if got, _ := s.Get(ctx, a.Infohash); !got.LastSeen.Equal(t0.Add(time.Hour)) {
		t.Fatal("last_seen went backwards")
	}
	if m, err := s.TouchMany(ctx, nil, t0); m != nil || err != nil {
		t.Fatal("empty batch")
	}
}

func TestRecentInfohashesNewestFirst(t *testing.T) {
	s, ctx := open(t), context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	var ids []krpc.ID
	for i := 0; i < 3; i++ {
		tr := torrent("t"+strconv.Itoa(i), t0.Add(time.Duration(i)*time.Minute))
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tr.Infohash)
	}
	got, err := s.RecentInfohashes(ctx, 2)
	if err != nil || len(got) != 2 || got[0] != ids[2] || got[1] != ids[1] {
		t.Fatalf("recent = %v err = %v", got, err)
	}
}

func TestTorrentsHaveIntegerIDAndUniqueInfohash(t *testing.T) {
	s, ctx := open(t), context.Background()
	var pk string
	if err := s.DB().QueryRowContext(ctx, `SELECT name FROM pragma_table_info('torrents') WHERE pk = 1`).Scan(&pk); err != nil || pk != "id" {
		t.Fatalf("primary key = %q, %v", pk, err)
	}
	tr := torrent("dup", time.Unix(1_800_000_000, 0))
	s.Insert(ctx, tr)
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO torrents (infohash, name, size, file_count, category, first_seen, last_seen, source)
		VALUES (?, 'x', 1, 1, 'other', 0, 0, 'sample')`, tr.Infohash[:]); err == nil {
		t.Fatal("duplicate infohash accepted")
	}
}

func TestOpenMigratesOldInfohashPrimaryKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	tr := torrent("Legacy Film", t0)
	if _, err := old.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	// Rebuild torrents in the old layout (no id, no top_ext), keeping the
	// stored row and its rowid so the FTS entry still lines up.
	for _, q := range []string{
		`DROP INDEX torrents_last_seen`, `DROP INDEX torrents_first_seen`, `DROP INDEX torrents_category`, `DROP INDEX torrents_seeders`,
		`ALTER TABLE torrents RENAME TO torrents_new`,
		`CREATE TABLE torrents (infohash BLOB PRIMARY KEY, name TEXT NOT NULL, size INTEGER NOT NULL, file_count INTEGER NOT NULL,
		 category TEXT NOT NULL, first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL, source TEXT NOT NULL,
		 seeders INTEGER NOT NULL DEFAULT 0, leechers INTEGER NOT NULL DEFAULT 0, scraped_at INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO torrents (rowid, infohash, name, size, file_count, category, first_seen, last_seen, source, seeders, leechers, scraped_at)
		 SELECT id, infohash, name, size, file_count, category, first_seen, last_seen, source, seeders, leechers, scraped_at FROM torrents_new`,
		`DROP TABLE torrents_new`,
	} {
		if _, err := old.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var pk string
	s.DB().QueryRow(`SELECT name FROM pragma_table_info('torrents') WHERE pk = 1`).Scan(&pk)
	if pk != "id" {
		t.Fatalf("not migrated: pk = %q", pk)
	}
	got, err := s.Search(ctx, "legacy", "", 10)
	if err != nil || len(got) != 1 || got[0].Infohash != tr.Infohash {
		t.Fatalf("search after migration: %v %v", got, err)
	}
	if n, err := s.Prune(ctx, t0.Add(time.Hour), 10); err != nil || n != 1 {
		t.Fatalf("prune after migration: %d %v", n, err)
	}
}

func TestSweepDeletesBlockedAndRecategorisesAdult(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.Now()
	keep, bad, adult := torrent("Keep Me", now), torrent("Bad Row", now), torrent("Old Classifier", now)
	adult.Files[1].Path = "Old Classifier/explicitfile.mkv"
	for _, tr := range []Torrent{keep, bad, adult} {
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	blocked := func(name string, files []metadata.File) bool { return name == "Bad Row" }
	isAdult := func(name string, files []metadata.File) bool {
		for _, f := range files {
			if f.Path == "Old Classifier/explicitfile.mkv" {
				return true
			}
		}
		return false
	}
	res, err := s.Sweep(ctx, blocked, isAdult, keepCategory, "adult", 1)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SweepResult{Checked: 3, Deleted: 1, Recategorized: 1}) {
		t.Fatalf("res = %+v", res)
	}
	if got, _ := s.Get(ctx, bad.Infohash); got != nil {
		t.Fatal("blocked row survived")
	}
	if hits, _ := s.Search(ctx, "Bad", "", 10); len(hits) != 0 {
		t.Fatalf("blocked row still searchable: %+v", hits)
	}
	var n int
	s.DB().QueryRow(`SELECT count(*) FROM files WHERE infohash = ?`, bad.Infohash[:]).Scan(&n)
	if n != 0 {
		t.Fatalf("%d files of blocked row survived", n)
	}
	if got, _ := s.Get(ctx, adult.Infohash); got == nil || got.Category != "adult" {
		t.Fatalf("adult row = %+v", got)
	}
	if got, _ := s.Get(ctx, keep.Infohash); got == nil || got.Category != "video" {
		t.Fatalf("normal row = %+v", got)
	}
	if res, err := s.Sweep(ctx, blocked, isAdult, keepCategory, "adult", 100); err != nil || res != (SweepResult{Checked: 2}) {
		t.Fatalf("second sweep = %+v %v", res, err)
	}
}

// Delete removes a row with its files and search entry.
func TestDelete(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	gone, kept := torrent("Remove Me", now), torrent("Keep Me", now)
	for _, tr := range []Torrent{gone, kept} {
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := s.Delete(ctx, gone.Infohash); err != nil || !ok {
		t.Fatalf("Delete = %v %v", ok, err)
	}
	if ok, err := s.Delete(ctx, gone.Infohash); err != nil || ok {
		t.Fatalf("second Delete = %v %v", ok, err)
	}
	if got, _ := s.Get(ctx, gone.Infohash); got != nil {
		t.Fatal("deleted row survived")
	}
	if hits, _ := s.Search(ctx, "Remove", "", 10); len(hits) != 0 {
		t.Fatalf("deleted row still searchable: %+v", hits)
	}
	var n int
	s.DB().QueryRow(`SELECT count(*) FROM files WHERE infohash = ?`, gone.Infohash[:]).Scan(&n)
	if n != 0 {
		t.Fatalf("%d files of deleted row survived", n)
	}
	if got, _ := s.Get(ctx, kept.Infohash); got == nil {
		t.Fatal("other row deleted")
	}
}

// Reports count per infohash and reason, only for stored torrents, and hold
// nothing about the reporter.
func TestReport(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	tr := torrent("Reported", now)
	if _, err := s.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 2; want++ {
		if n, err := s.Report(ctx, tr.Infohash, "abuse", now); err != nil || n != want {
			t.Fatalf("Report #%d = %d %v", want, n, err)
		}
	}
	if n, err := s.Report(ctx, tr.Infohash, "adult", now); err != nil || n != 1 {
		t.Fatalf("Report other reason = %d %v", n, err)
	}
	if n, err := s.Report(ctx, krpc.RandomID(), "abuse", now); err != nil || n != 0 {
		t.Fatalf("Report of an unknown torrent = %d %v", n, err)
	}
	rows, err := s.DB().Query(`SELECT name FROM pragma_table_info('reports')`)
	if err != nil {
		t.Fatal(err)
	}
	var cols []string
	for rows.Next() {
		var c string
		rows.Scan(&c)
		cols = append(cols, c)
	}
	rows.Close()
	if !reflect.DeepEqual(cols, []string{"infohash", "reason", "count", "first_at", "last_at"}) {
		t.Fatalf("reports columns = %v", cols)
	}
	// Reports outlive the 48-hour window by a week, then go.
	if _, err := s.Prune(ctx, now.Add(7*24*time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	var n int
	s.DB().QueryRow(`SELECT count(*) FROM reports`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d reports after a prune inside the week, want 2", n)
	}
	s.Prune(ctx, now.Add(8*24*time.Hour), 100)
	s.DB().QueryRow(`SELECT count(*) FROM reports`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d reports survived past the week", n)
	}
}

// keepCategory is a classifier for sweeps that must not unmask anything.
func keepCategory(string, []metadata.File) string { return "adult" }

// Rows masked under older, wider rules are unmasked once the rules no longer
// call them adult: the classifier picks their category again.
func TestSweepUnmasksRowsNoLongerAdult(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	stale, still := torrent("Was Masked", now), torrent("Still Adult", now)
	stale.Category, still.Category = "adult", "adult"
	for _, tr := range []Torrent{stale, still} {
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	never := func(string, []metadata.File) bool { return false }
	isAdult := func(name string, _ []metadata.File) bool { return name == "Still Adult" }
	classify := func(name string, _ []metadata.File) string {
		if name == "Still Adult" {
			return "adult"
		}
		return "video"
	}
	res, err := s.Sweep(ctx, never, isAdult, classify, "adult", 10)
	if err != nil || res != (SweepResult{Checked: 2, Unmasked: 1}) {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if got, _ := s.Get(ctx, stale.Infohash); got == nil || got.Category != "video" {
		t.Fatalf("stale adult row = %+v", got)
	}
	if got, _ := s.Get(ctx, still.Infohash); got == nil || got.Category != "adult" {
		t.Fatalf("adult row = %+v", got)
	}
}

func TestSearchCategoryBeforeLimit(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 20; i++ {
		s.Insert(ctx, torrent("delta delta", now)) // category video
	}
	for i := 0; i < 4; i++ {
		tr := torrent("delta handbook with a much longer title", now)
		tr.Category = "books"
		s.Insert(ctx, tr)
	}
	res, err := s.Search(ctx, "delta", "books", 3)
	if err != nil || len(res) != 3 {
		t.Fatalf("got %d results, err %v", len(res), err)
	}
	for _, r := range res {
		if r.Category != "books" {
			t.Fatalf("category %q leaked through", r.Category)
		}
	}
	if res, _ := s.Search(ctx, "delta", "", 100); len(res) != 24 {
		t.Fatalf("unfiltered search returned %d", len(res))
	}
}

// Sweep loads files for a whole batch at once; each row must still get
// exactly its own files, in order, across batch boundaries.
func TestSweepGivesEachRowItsOwnFiles(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Unix(1_800_000_000, 0)
	want := map[string][]metadata.File{}
	for i := 0; i < 7; i++ {
		name := fmt.Sprintf("row%d", i)
		tr := torrent(name, now)
		tr.Files = nil
		for j := 0; j < i; j++ { // row0 has no files
			tr.Files = append(tr.Files, metadata.File{Path: fmt.Sprintf("%s/f%d", name, j), Size: int64(j)})
		}
		want[name] = tr.Files
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string][]metadata.File{}
	record := func(name string, files []metadata.File) bool { got[name] = files; return false }
	if _, err := s.Sweep(ctx, record, func(string, []metadata.File) bool { return false }, keepCategory, "adult", 3); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files per row:\n got %v\nwant %v", got, want)
	}
}

// BenchmarkSweep times a full sweep; run with -bench Sweep -benchtime 1x
// and DHTVIZ_SWEEP_ROWS (default 20000) to check large stores.
func BenchmarkSweep(b *testing.B) {
	rows := 20_000
	if v, err := strconv.Atoi(os.Getenv("DHTVIZ_SWEEP_ROWS")); err == nil && v > 0 {
		rows = v
	}
	s, err := Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	tx, _ := s.DB().Begin()
	for i := 0; i < rows; i++ {
		ih := krpc.RandomID()
		tx.Exec(`INSERT INTO torrents (infohash, name, size, file_count, category, first_seen, last_seen, source)
			VALUES (?, ?, 1, 3, 'video', ?, ?, 'sample')`, ih[:], fmt.Sprintf("row %d", i), now.Unix(), now.Unix())
		for j := 0; j < 3; j++ {
			tx.Exec(`INSERT INTO files (infohash, idx, path, size) VALUES (?, ?, ?, 1)`, ih[:], j, fmt.Sprintf("row %d/f%d", i, j))
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	no := func(string, []metadata.File) bool { return false }
	b.ResetTimer()
	for b.Loop() {
		if res, err := s.Sweep(ctx, no, no, keepCategory, "adult", 1000); err != nil || res.Checked != rows {
			b.Fatalf("%+v %v", res, err)
		}
	}
}

// Words of a masked title must not find the torrent, however it came to be
// masked: stored as adult, recategorised by a sweep, or on the denylist.
func TestSearchNeverMatchesMaskedTitles(t *testing.T) {
	s, ctx := open(t), context.Background()
	t0 := time.Now()
	adult := torrent("Zebrafoo Adultword", t0)
	adult.Category = "adult"
	denied := torrent("Quokkabar Deniedword", t0)
	swept := torrent("Narwhalbaz Sweptword", t0)
	plain := torrent("Pangolin Plainword", t0)
	for _, tr := range []Torrent{adult, denied, swept, plain} {
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{denied.Infohash: denylist.Mask}))
	t.Cleanup(func() { denylist.Use(nil) })

	count := func(q, cat string) int {
		t.Helper()
		got, err := s.Search(ctx, q, cat, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if count("Plainword", "") != 1 {
		t.Fatal("control: an ordinary title must be found")
	}
	for _, q := range []string{"Adultword", "Zebrafoo", "Deniedword", "Quokkabar"} {
		if n := count(q, ""); n != 0 {
			t.Fatalf("masked title found by %q (%d hits)", q, n)
		}
	}
	if count("Adultword", "adult") != 0 {
		t.Fatal("category filter must not unmask adult titles")
	}
	// A hash lookup still finds a masked row; it reveals only what was asked.
	if got, _ := s.Search(ctx, denied.Infohash.String(), "", 10); len(got) != 1 {
		t.Fatalf("hash lookup found %d rows, want 1", len(got))
	}
	// A sweep that turns a row adult removes its search entry...
	if count("Sweptword", "") != 1 {
		t.Fatal("control: swept row searchable before sweep")
	}
	isAdult := func(name string, _ []metadata.File) bool { return strings.Contains(name, "Sweptword") }
	never := func(string, []metadata.File) bool { return false }
	classify := func(string, []metadata.File) string { return "video" }
	if _, err := s.Sweep(ctx, never, isAdult, classify, "adult", 10); err != nil {
		t.Fatal(err)
	}
	if count("Sweptword", "") != 0 {
		t.Fatal("recategorised row is still searchable")
	}
	// ...and a narrowed rule restores it.
	if _, err := s.Sweep(ctx, never, never, classify, "adult", 10); err != nil {
		t.Fatal(err)
	}
	if count("Sweptword", "") != 1 {
		t.Fatal("unmasked row is not searchable again")
	}
}

func TestUnscrapedTorrentStoresZeroScrapedAt(t *testing.T) {
	s, ctx := open(t), context.Background()
	tr := torrent("Never Scraped", time.Now())
	tr.ScrapedAt = time.Time{}
	if _, err := s.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	var raw int64
	s.DB().QueryRow(`SELECT scraped_at FROM torrents WHERE infohash = ?`, tr.Infohash[:]).Scan(&raw)
	if raw != 0 {
		t.Fatalf("scraped_at = %d, want 0", raw)
	}
	got, _ := s.Get(ctx, tr.Infohash)
	if got == nil || !got.ScrapedAt.IsZero() {
		t.Fatalf("round trip: %+v", got)
	}
}

// A hash whose last non-f digit is 9 used to get no upper bound ('9'+1 is
// not a hex digit), so lookups of one in sixteen hashes found nothing.
func TestInfohashPrefixBoundsCarryThroughNine(t *testing.T) {
	lo, hi, ok := infohashPrefixBounds("123459")
	if !ok || hi == nil || hex.EncodeToString(hi) != "12345a"+strings.Repeat("0", 34) || hex.EncodeToString(lo) != "123459"+strings.Repeat("0", 34) {
		t.Fatalf("bounds = %x %x %v", lo, hi, ok)
	}
}

func TestSearchFilteredAndDailyRollupsAndInsights(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Now()
	bigMKV := torrent("Alpha Release", now)
	bigMKV.Size = 5_000_000_000
	bigMKV.TopExt = "mkv"
	bigMKV.Seeders, bigMKV.Leechers = 25, 3
	smallFLAC := torrent("Alpha Audio", now)
	smallFLAC.Category = "audio"
	smallFLAC.Size = 200_000_000
	smallFLAC.TopExt = "flac"
	smallFLAC.ScrapedAt = time.Time{}
	smallFLAC.Seeders, smallFLAC.Leechers = 0, 0
	adultMKV := torrent("Alpha Secret", now)
	adultMKV.Category = "adult"
	adultMKV.TopExt = "mkv"
	adultMKV.Size = 5_000_000_000
	denied := torrent("Alpha Denied", now)
	denied.TopExt = "mkv"
	denied.Size = 5_000_000_000
	for _, tr := range []Torrent{bigMKV, smallFLAC, adultMKV, denied} {
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{denied.Infohash: denylist.Mask}))
	t.Cleanup(func() { denylist.Use(nil) })

	// Filter-only query by extension and size, adult and denylist excluded.
	res, err := s.SearchFiltered(ctx, SearchOpts{Ext: ".mkv", MinSize: 1_000_000_000, Scraped: true, Limit: 10})
	if err != nil || len(res) != 1 || res[0].Infohash != bigMKV.Infohash {
		t.Fatalf("filtered search = %+v, err = %v", res, err)
	}
	// Extension filter on infohash prefix cannot probe adult or denylisted rows.
	for _, ih := range []krpc.ID{adultMKV.Infohash, denied.Infohash} {
		if r, err := s.SearchFiltered(ctx, SearchOpts{Query: ih.String(), Ext: "mkv", Limit: 10}); err != nil || len(r) != 0 {
			t.Fatalf("ext oracle leak on infohash %s: %+v %v", ih, r, err)
		}
	}
	// Combined FTS + extension filter.
	res, err = s.SearchFiltered(ctx, SearchOpts{Query: "alpha", Ext: "flac", Limit: 10})
	if err != nil || len(res) != 1 || res[0].Infohash != smallFLAC.Infohash {
		t.Fatalf("fts+ext search = %+v, err = %v", res, err)
	}
	// Rollups survive 48h Prune.
	if err := s.UpsertDailyRollup(ctx, "2026-01-01", []byte(`{"day":"2026-01-01","nodesAlivePeak":42}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(ctx, now.Add(72*time.Hour), 10); err != nil {
		t.Fatal(err)
	}
	rollups, err := s.DailyRollups(ctx, 30)
	if err != nil || len(rollups) != 1 || !strings.Contains(string(rollups[0].Data), `"nodesAlivePeak":42`) {
		t.Fatalf("rollups after prune = %+v, err = %v", rollups, err)
	}
	// Swarm health & source stats (on fresh row).
	s.Insert(ctx, bigMKV)
	s.Insert(ctx, smallFLAC)
	health, err := s.SwarmHealth(ctx)
	if err != nil || len(health) < 2 {
		t.Fatalf("health = %+v, err = %v", health, err)
	}
	srcs, err := s.SourceStats(ctx, now.Add(-time.Hour))
	if err != nil || len(srcs) != 1 || srcs[0].Count != 2 {
		t.Fatalf("sources = %+v, err = %v", srcs, err)
	}
}
