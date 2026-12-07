package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

func TestReportStatusUsesCurrentProtection(t *testing.T) {
	for _, tc := range []struct {
		name, reason, category, review, want string
		restriction                          denylist.Action
		count, reviewed                      int
	}{
		{name: "unreviewed", reason: "adult", want: "pending"},
		{name: "current classifier fix", reason: "adult", category: "adult", want: "addressed"},
		{name: "manual fix", reason: "adult", restriction: denylist.Mask, want: "addressed"},
		{name: "repeat already masked", reason: "adult", restriction: denylist.Mask, review: "mask", count: 2, reviewed: 1, want: "addressed"},
		{name: "masked abuse", reason: "abuse", category: "adult", want: "pending"},
		{name: "operator mask is insufficient for abuse", reason: "abuse", restriction: denylist.Mask, review: "mask", count: 1, reviewed: 1, want: "pending"},
		{name: "operator mask is insufficient for other", reason: "other", restriction: denylist.Mask, review: "mask", count: 1, reviewed: 1, want: "pending"},
		{name: "blocked abuse", reason: "abuse", restriction: denylist.Block, want: "addressed"},
		{name: "blocked other", reason: "other", restriction: denylist.Block, want: "addressed"},
		{name: "dismissed", reason: "other", review: "dismiss", count: 1, reviewed: 1, want: "reviewed"},
		{name: "dismissed repeated", reason: "other", review: "dismiss", count: 2, reviewed: 1, want: "pending"},
		{name: "lost mask", reason: "adult", review: "mask", count: 1, reviewed: 1, want: "pending"},
		{name: "lost block", reason: "abuse", review: "block", count: 1, reviewed: 1, want: "pending"},
		{name: "downgraded block", reason: "abuse", review: "block", restriction: denylist.Mask, count: 1, reviewed: 1, want: "pending"},
		{name: "expired is not fixed", reason: "adult", want: "pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ReportRecord{Reason: tc.reason, CurrentCategory: tc.category, ReviewAction: tc.review, Restriction: tc.restriction, Count: tc.count, ReviewedCount: tc.reviewed}
			if got := r.Status(); got != tc.want {
				t.Fatalf("status=%s want %s", got, tc.want)
			}
			if r.Pending() != (tc.want == "pending") {
				t.Fatal("pending disagrees with status")
			}
		})
	}
}

func TestReportsReconcileSourcesAndPaginateAfterStatus(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Now()
	list := denylist.Static(nil)
	manual := map[krpc.ID]denylist.Action{}
	var first Torrent
	for i := 0; i < 112; i++ {
		tr := torrent(fmt.Sprintf("Report %03d", i), now.Add(time.Duration(i)*time.Second))
		if i%2 == 0 {
			manual[tr.Infohash] = denylist.Mask
		}
		if i == 0 {
			first = tr
		}
		if _, err := s.Insert(ctx, tr); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Report(ctx, tr.Infohash, "adult", tr.LastSeen); err != nil {
			t.Fatal(err)
		}
	}
	list.SetOverrides(manual)
	for _, status := range []string{"pending", "addressed"} {
		page, err := s.Reports(ctx, status, "", 0, list)
		if err != nil || len(page.Reports) != 50 || !page.More || page.Pending != 56 || page.Addressed != 56 {
			t.Fatalf("first page=%+v err=%v", page, err)
		}
		next, err := s.Reports(ctx, status, "", 50, list)
		if err != nil || len(next.Reports) != 6 || next.More {
			t.Fatalf("next page size=%d more=%v err=%v", len(next.Reports), next.More, err)
		}
		seen := map[string]bool{}
		for _, r := range append(page.Reports, next.Reports...) {
			if seen[r.Infohash] || r.Status() != status {
				t.Fatal("duplicate or wrong state across pages")
			}
			seen[r.Infohash] = true
			detail, err := s.ReportEvidence(ctx, mustReportID(t, r.Infohash), r.Reason, list)
			if err != nil || detail.Status() != r.Status() || detail.Restriction != r.Restriction {
				t.Fatalf("list/detail disagree: %v", err)
			}
		}
	}
	// A historical adult category must not masquerade as current protection.
	if _, err := s.db.Exec(`UPDATE report_snapshots SET category='adult' WHERE infohash=?`, first.Infohash[:]); err != nil {
		t.Fatal(err)
	}
	list.SetOverrides(nil)
	r, err := s.ReportEvidence(ctx, first.Infohash, "adult", list)
	if err != nil || !r.Pending() || r.Category != "adult" || r.CurrentCategory != "video" {
		t.Fatalf("snapshot confused with live state: %+v %v", r, err)
	}
	if _, err := s.db.Exec(`UPDATE torrents SET category='adult' WHERE infohash=?`, first.Infohash[:]); err != nil {
		t.Fatal(err)
	}
	r, err = s.ReportEvidence(ctx, first.Infohash, "adult", list)
	if err != nil || !r.Addressed() || r.ReviewAction != "" {
		t.Fatalf("classifier fix should address without inventing a review: %+v %v", r, err)
	}
	// Same hash, different allegation: masking must not close it.
	if _, err := s.Report(ctx, first.Infohash, "abuse", now); err != nil {
		t.Fatal(err)
	}
	page, err := s.Reports(ctx, "pending", "abuse", 0, list)
	if err != nil || len(page.Reports) != 1 || page.Pending != 1 || page.Addressed != 0 {
		t.Fatalf("reason filter=%+v %v", page, err)
	}
}

func mustReportID(t *testing.T, hash string) krpc.ID {
	t.Helper()
	ih, err := krpc.ParseHexID(hash)
	if err != nil {
		t.Fatal(err)
	}
	return ih
}

func TestReportReviewLifecycle(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	path := filepath.Join(t.TempDir(), "lifecycle.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	list := denylist.Static(nil)
	tr := torrent("Retained evidence", now)
	if _, err := s.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"adult", "abuse", "other"} {
		if _, err := s.Report(ctx, tr.Infohash, reason, now); err != nil {
			t.Fatal(err)
		}
	}
	evidence := func(reason string) *ReportRecord {
		t.Helper()
		r, err := s.ReportEvidence(ctx, tr.Infohash, reason, list)
		if err != nil || r == nil {
			t.Fatalf("evidence %v %v", r, err)
		}
		return r
	}
	review := func(reason, action string) {
		t.Helper()
		r := evidence(reason)
		m, err := s.ReviewReport(ctx, tr.Infohash, reason, action, r.Count, r.ReviewVersion(), now)
		if err != nil {
			t.Fatal(err)
		}
		list.SetOverrides(m)
	}
	before := evidence("adult")
	review("adult", "mask")
	if !evidence("adult").Addressed() || !evidence("abuse").Pending() {
		t.Fatal("mask did not reconcile by reason")
	}
	if _, err := s.ReviewReport(ctx, tr.Infohash, "adult", "dismiss", before.Count, before.ReviewVersion(), now); !errors.Is(err, ErrReportChanged) {
		t.Fatalf("stale decision accepted: %v", err)
	}
	// Dismissal cannot lift an existing mask, and a new submission reopens it.
	review("other", "dismiss")
	old := evidence("other")
	if old.Status() != "reviewed" || list.Lookup(tr.Infohash) != denylist.Mask {
		t.Fatal("dismissal changed protection")
	}
	if _, err := s.Report(ctx, tr.Infohash, "other", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !evidence("other").Pending() {
		t.Fatal("repeat did not reopen dismissed report")
	}
	if _, err := s.ReviewReport(ctx, tr.Infohash, "other", "block", old.Count, old.ReviewVersion(), now); !errors.Is(err, ErrReportChanged) {
		t.Fatalf("stale count accepted: %v", err)
	}
	if _, err := s.Report(ctx, tr.Infohash, "adult", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !evidence("adult").Addressed() {
		t.Fatal("repeat report reopened an effective adult mask")
	}
	review("abuse", "mask")
	if !evidence("abuse").Pending() {
		t.Fatal("mask prematurely closed abuse allegation")
	}
	review("abuse", "block")
	for _, reason := range []string{"adult", "abuse", "other"} {
		r := evidence(reason)
		if !r.Addressed() || r.Stored || !r.HasSnapshot || len(r.Files) != 2 || r.Name != tr.Name {
			t.Fatalf("block lost evidence or disagreed across reasons: %+v", r)
		}
	}
	if got, err := s.Search(ctx, "retained", "", 10); err != nil || len(got) != 0 {
		t.Fatalf("blocked hash remains in search: %v %v", got, err)
	}
	if added, err := s.Insert(ctx, tr); err != nil || added {
		t.Fatalf("blocked hash reinserted: %v %v", added, err)
	}
	// A later mask/dismiss decision cannot weaken the existing block.
	review("adult", "mask")
	review("other", "dismiss")
	if list.Lookup(tr.Infohash) != denylist.Block {
		t.Fatal("stronger block was weakened")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.ModerationOverrides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list.SetOverrides(m)
	if !evidence("adult").Addressed() || list.Lookup(tr.Infohash) != denylist.Block {
		t.Fatal("restart lost protection")
	}
	// Expiry removes report history and snapshots, but not the durable restriction.
	if _, err := s.Prune(ctx, now.Add(ReportRetention+2*time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	if r, err := s.ReportEvidence(ctx, tr.Infohash, "adult", list); err != nil || r != nil {
		t.Fatalf("expired evidence remains: %v %v", r, err)
	}
	for _, table := range []string{"reports", "report_snapshots", "report_reviews"} {
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("orphaned %s: %d %v", table, count, err)
		}
	}
	m, err = s.ModerationOverrides(ctx)
	if err != nil || m[tr.Infohash] != denylist.Block {
		t.Fatalf("expiry removed block: %v %v", m, err)
	}
}

func TestReviewRevisionMigratesAndRejectsSameSecondStaleForms(t *testing.T) {
	ctx, now := context.Background(), time.Now().Truncate(time.Second)
	path := filepath.Join(t.TempDir(), "legacy-reviews.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	tr := torrent("Legacy reviewed report", now)
	if _, err := s.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Report(ctx, tr.Infohash, "adult", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewReport(ctx, tr.Infohash, "adult", "mask", 1, "0", now); err != nil {
		t.Fatal(err)
	}
	// Match the previous production schema while retaining the existing review.
	if _, err := s.db.Exec(`ALTER TABLE report_reviews DROP COLUMN revision`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.ReportEvidence(ctx, tr.Infohash, "adult", nil)
	if err != nil || old.ReviewRevision != 1 || old.ReviewAction != "mask" || old.ReviewedCount != 1 {
		t.Fatalf("migration lost review: %+v %v", old, err)
	}
	if _, err := s.ReviewReport(ctx, tr.Infohash, "adult", "dismiss", 1, old.ReviewVersion(), now); err != nil {
		t.Fatal(err)
	}
	latest, err := s.ReportEvidence(ctx, tr.Infohash, "adult", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewReport(ctx, tr.Infohash, "adult", "mask", 1, latest.ReviewVersion(), now); err != nil {
		t.Fatal(err)
	}
	// Action/count/timestamp now match the old form again, but the revision differs.
	if _, err := s.ReviewReport(ctx, tr.Infohash, "adult", "dismiss", 1, old.ReviewVersion(), now); !errors.Is(err, ErrReportChanged) {
		t.Fatalf("same-second stale form accepted: %v", err)
	}
}

func TestReportSnapshotCapsFilesAndPathLength(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Now()
	tr := torrent("Huge listing", now)
	tr.Files = nil
	for i := 0; i < 500; i++ {
		tr.Files = append(tr.Files, metadata.File{Path: strings.Repeat("p", 2000), Size: 1})
	}
	if _, err := s.Insert(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Report(ctx, tr.Infohash, "other", now); err != nil || n != 1 {
		t.Fatalf("report: %d %v", n, err)
	}
	r, err := s.ReportEvidence(ctx, tr.Infohash, "other", denylist.Static(nil))
	if err != nil || r == nil {
		t.Fatalf("evidence: %v %v", r, err)
	}
	if len(r.Files) != 200 || len(r.Files[0].Path) != 512 {
		t.Fatalf("snapshot has %d files, first path %d long; want 200 and 512", len(r.Files), len(r.Files[0].Path))
	}
}
