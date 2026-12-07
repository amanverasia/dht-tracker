package api

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

type adminFixture struct {
	h                                  http.Handler
	st                                 *store.Store
	deny                               *denylist.List
	access                             *testAccess
	token                              string
	ready                              atomic.Bool
	manual, classifier, other, expired krpc.ID
}

func newAdminFixture(t *testing.T) *adminFixture {
	t.Helper()
	f := &adminFixture{}
	var err error
	f.st, err = store.Open(filepath.Join(t.TempDir(), "admin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.st.Close(); denylist.Use(nil) })
	f.manual, f.classifier, f.other, f.expired = krpc.RandomID(), krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	f.deny = denylist.Static(map[krpc.ID]denylist.Action{f.manual: denylist.Mask})
	denylist.Use(f.deny)
	now := time.Now()
	for _, ih := range []krpc.ID{f.manual, f.classifier, f.other, f.expired} {
		category := "video"
		if ih == f.classifier {
			category = "adult"
		}
		tr := store.Torrent{Infohash: ih, Name: "Private <script>title</script>", Category: category, FirstSeen: now, LastSeen: now, Source: "sample", Size: 10, FileCount: 1, Files: []metadata.File{{Path: "private-file.mp4", Size: 10}}}
		if _, err := f.st.Insert(context.Background(), tr); err != nil {
			t.Fatal(err)
		}
		reason := "adult"
		if ih == f.other || ih == f.expired {
			reason = "other"
		}
		if _, err := f.st.Report(context.Background(), ih, reason, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.st.Report(context.Background(), f.classifier, "abuse", now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Delete(context.Background(), f.expired); err != nil {
		t.Fatal(err)
	}
	f.ready.Store(true)
	f.access = newTestAccess(t)
	f.h = f.access.server(t, Config{Denylist: f.deny, Ready: f.ready.Load, SearchPerMinute: 100}, f.st, liveStub{}, NewHub(2)).Handler()
	return f
}

func (f *adminFixture) request(method, path string, values url.Values) *httptest.ResponseRecorder {
	var body strings.Reader
	if values != nil {
		body = *strings.NewReader(values.Encode())
	}
	r := httptest.NewRequest(method, "https://dht-tracker.esdy.cc"+path, &body)
	if f.token != "" {
		r.Header.Set(accessHeader, f.token)
	}
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://dht-tracker.esdy.cc")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

// login signs in through (fake) Cloudflare Access.
func (f *adminFixture) login(t *testing.T) {
	t.Helper()
	f.token = f.access.token(nil)
}
func detailPath(ih krpc.ID, reason string) string {
	return "/admin/reports/" + ih.String() + "/" + reason
}
func formValue(t *testing.T, body, name string) string {
	t.Helper()
	re := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]*)"`)
	match := re.FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatalf("form field %s missing", name)
	}
	return html.UnescapeString(match[1])
}
func (f *adminFixture) reviewForm(t *testing.T, ih krpc.ID, reason, action string) url.Values {
	t.Helper()
	w := f.request(http.MethodGet, detailPath(ih, reason), nil)
	if w.Code != 200 {
		t.Fatalf("detail=%d %s", w.Code, w.Body.String())
	}
	return url.Values{"csrf": {formValue(t, w.Body.String(), "csrf")}, "count": {formValue(t, w.Body.String(), "count")}, "review": {formValue(t, w.Body.String(), "review")}, "action": {action}}
}

func TestAdminInboxAndEvidenceShareLiveStatus(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	w := f.request(http.MethodGet, "/admin/reports", nil)
	if w.Code != 200 {
		t.Fatalf("inbox=%d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, ih := range []krpc.ID{f.manual, f.classifier} {
		if strings.Contains(body, `href="`+detailPath(ih, "adult")+`"`) {
			t.Fatal("fixed adult report remains pending")
		}
	}
	for _, path := range []string{detailPath(f.classifier, "abuse"), detailPath(f.other, "other"), detailPath(f.expired, "other")} {
		if !strings.Contains(body, `href="`+path+`"`) {
			t.Fatalf("unresolved report missing: %s", path)
		}
	}
	if !strings.Contains(body, ">3 need review</a>") || !strings.Contains(body, ">2 already addressed</a>") || !strings.Contains(body, ">0 dismissed</a>") {
		t.Fatalf("inconsistent counts: %s", body)
	}
	if strings.Contains(body, "<script>title</script>") || !strings.Contains(body, "&lt;script&gt;title&lt;/script&gt;") {
		t.Fatal("private evidence is not escaped")
	}
	if w.Header().Get("Cache-Control") != "private, no-store, max-age=0" || w.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("admin privacy/form policy regressed")
	}
	w = f.request(http.MethodGet, "/admin/reports?status=addressed&reason=adult", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ">0 need review</a>") || !strings.Contains(w.Body.String(), ">2 already addressed</a>") || strings.Count(w.Body.String(), ">Already masked</span>") != 2 {
		t.Fatalf("addressed filter incorrect: %d %s", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		ih                    krpc.ID
		reason, label, effect string
	}{
		{f.manual, "adult", "Already masked", "Masked by operator"},
		{f.classifier, "adult", "Already masked", "Masked by classifier"},
		{f.classifier, "abuse", "Needs review", "Masked by classifier"},
		{f.expired, "other", "Needs review", "Outside the current index"},
	} {
		w = f.request(http.MethodGet, detailPath(tc.ih, tc.reason), nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.label) || !strings.Contains(w.Body.String(), tc.effect) || !strings.Contains(w.Body.String(), "No dashboard decision recorded.") {
			t.Fatalf("detail disagrees: %d %s", w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"/admin/reports?status=bogus", "/admin/reports?reason=bogus", "/admin/reports?offset=1", "/admin/reports?offset=-50"} {
		if w = f.request(http.MethodGet, path, nil); w.Code != 400 {
			t.Fatalf("invalid filter accepted: %s %d", path, w.Code)
		}
	}
	w = f.request(http.MethodGet, detailPath(f.manual, "adult")+"?saved=block", nil)
	if strings.Contains(w.Body.String(), "Block decision saved.") {
		t.Fatal("URL notice claimed a decision that was never saved")
	}
	if w = f.request(http.MethodGet, "/admin/", nil); w.Code != 303 || w.Header().Get("Location") != "/admin/reports" {
		t.Fatal("admin root does not lead to inbox")
	}
	f.ready.Store(false)
	if w = f.request(http.MethodGet, "/admin/reports", nil); w.Code != 503 {
		t.Fatal("inbox bypassed safety readiness")
	}
}

func TestAdminReviewSynchronizesPublicProtectionAndRejectsStaleForms(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	path := detailPath(f.other, "other")
	values := f.reviewForm(t, f.other, "other", "mask")
	csrf := values.Get("csrf")
	values.Set("csrf", "wrong")
	if w := f.request(http.MethodPost, path+"/review", values); w.Code != 403 {
		t.Fatalf("bad CSRF accepted: %d", w.Code)
	}
	values.Set("csrf", csrf)
	// A same-origin form without a matching review version must also fail.
	version := values.Get("review")
	values.Del("review")
	if w := f.request(http.MethodPost, path+"/review", values); w.Code != 409 {
		t.Fatalf("missing review version accepted: %d", w.Code)
	}
	values.Set("review", version)
	values.Set("action", "block")
	if w := f.request(http.MethodPost, path+"/review", values); w.Code != 400 {
		t.Fatalf("unconfirmed block accepted: %d", w.Code)
	}
	values.Set("action", "mask")
	if w := f.request(http.MethodPost, path+"/review", values); w.Code != 303 {
		t.Fatalf("mask=%d %s", w.Code, w.Body.String())
	}
	if f.deny.Lookup(f.other) != denylist.Mask {
		t.Fatal("saved mask not published")
	}
	w := f.request(http.MethodGet, path, nil)
	if !strings.Contains(w.Body.String(), ">Needs review</span>") || !strings.Contains(w.Body.String(), "Adult masking is active") {
		t.Fatal("mask incorrectly closed other allegation")
	}
	for _, publicPath := range []string{"/api/torrent/" + f.other.String(), "/api/search?q=" + f.other.String(), "/api/torrents/recent", "/api/torrents/top"} {
		w = f.request(http.MethodGet, publicPath, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-file.mp4") || strings.Contains(w.Body.String(), "Private ") {
			t.Fatalf("public masking failed on %s: %d %s", publicPath, w.Code, w.Body.String())
		}
	}
	values.Set("action", "dismiss")
	if w = f.request(http.MethodPost, path+"/review", values); w.Code != 409 {
		t.Fatal("stale form overwrote another decision")
	}
	values = f.reviewForm(t, f.other, "other", "dismiss")
	if w = f.request(http.MethodPost, path+"/review", values); w.Code != 303 {
		t.Fatal("dismiss failed")
	}
	if f.deny.Lookup(f.other) != denylist.Mask {
		t.Fatal("dismiss lifted mask")
	}
	if _, err := f.st.Report(context.Background(), f.other, "other", time.Now()); err != nil {
		t.Fatal(err)
	}
	if w = f.request(http.MethodPost, path+"/review", values); w.Code != 409 {
		t.Fatal("new report did not invalidate review form")
	}
	values = f.reviewForm(t, f.other, "other", "block")
	values.Set("confirm", "block")
	if w = f.request(http.MethodPost, path+"/review", values); w.Code != 303 {
		t.Fatalf("block=%d %s", w.Code, w.Body.String())
	}
	if f.deny.Lookup(f.other) != denylist.Block {
		t.Fatal("saved block not published")
	}
	if w = f.request(http.MethodGet, "/api/torrent/"+f.other.String(), nil); w.Code != 404 {
		t.Fatal("blocked torrent still public")
	}
	w = f.request(http.MethodGet, path, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ">Already blocked</span>") || !strings.Contains(w.Body.String(), "private-file.mp4") || strings.Contains(w.Body.String(), "<button>Mask adult content") {
		t.Fatal("blocked detail lost history or offered a weaker restriction")
	}
	if !strings.Contains(w.Body.String(), `href="/cdn-cgi/access/logout"`) {
		t.Fatal("sign-out should end the Cloudflare Access session")
	}
	f.token = ""
	if w = f.request(http.MethodGet, "/admin/reports", nil); w.Code != http.StatusForbidden {
		t.Fatal("request without an Access token was allowed")
	}
}

func TestAdminReportsRequireSession(t *testing.T) {
	f := newAdminFixture(t)
	for _, path := range []string{"/admin/reports", "/admin/reports?status=all", detailPath(f.manual, "adult")} {
		w := f.request(http.MethodGet, path, nil)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "Private &lt;script&gt;") {
			t.Fatal("unauthenticated report access")
		}
	}
	if w := f.request(http.MethodPost, detailPath(f.manual, "adult")+"/review", url.Values{}); w.Code != http.StatusForbidden {
		t.Fatal("unauthenticated review accepted")
	}
}

// reviewLocation reviews one report and returns where the operator is sent.
func (f *adminFixture) reviewLocation(t *testing.T, ih krpc.ID, reason, action string) string {
	t.Helper()
	values := f.reviewForm(t, ih, reason, action)
	if action == "block" {
		values.Set("confirm", "block")
	}
	w := f.request(http.MethodPost, detailPath(ih, reason)+"/review", values)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("review %s = %d %s", action, w.Code, w.Body.String())
	}
	return w.Header().Get("Location")
}

func TestAdminReviewAdvancesToNextPendingReport(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	// Pending in the fixture: classifier/abuse (own reason), other (other, stored)
	// and expired/other. manual and classifier/adult are already addressed.
	// Dismissing an "other" report goes to the remaining "other" report, with
	// the notice carried over and the handled report named.
	loc := f.reviewLocation(t, f.other, "other", "dismiss")
	if !strings.HasPrefix(loc, detailPath(f.expired, "other")+"?saved=dismiss&from=") || strings.Contains(loc, f.other.String()+"/other?") {
		t.Fatalf("did not advance to the other pending report of the same reason: %s", loc)
	}
	w := f.request(http.MethodGet, loc, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Previous report: Dismiss decision saved") {
		t.Fatalf("notice not carried to the next report: %d", w.Code)
	}
	// None left of that reason: take the next pending of any reason.
	loc = f.reviewLocation(t, f.expired, "other", "dismiss")
	if !strings.HasPrefix(loc, detailPath(f.classifier, "abuse")+"?saved=dismiss") {
		t.Fatalf("did not fall back to another reason: %s", loc)
	}
	// Last pending report: the queue, with the notice.
	loc = f.reviewLocation(t, f.classifier, "abuse", "block")
	if loc != "/admin/reports?status=pending&saved=block" {
		t.Fatalf("last report did not return to the queue: %s", loc)
	}
	w = f.request(http.MethodGet, loc, nil)
	if !strings.Contains(w.Body.String(), "Block decision saved") {
		t.Fatal("queue lost the saved notice")
	}
}

func TestAdminMaskedAbuseReportIsNotRevisitedAsNext(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	// A mask does not close an "other" allegation, so it stays pending; it must
	// still not be offered straight back as the next report.
	loc := f.reviewLocation(t, f.other, "other", "mask")
	if strings.HasPrefix(loc, detailPath(f.other, "other")) {
		t.Fatalf("advanced onto the report just reviewed: %s", loc)
	}
}

func TestAdminConflictingReviewDoesNotAdvance(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	values := f.reviewForm(t, f.other, "other", "mask")
	values.Set("review", "999")
	w := f.request(http.MethodPost, detailPath(f.other, "other")+"/review", values)
	if w.Code != http.StatusConflict || w.Header().Get("Location") != "" {
		t.Fatalf("conflict = %d, Location %q", w.Code, w.Header().Get("Location"))
	}
	values = f.reviewForm(t, f.other, "other", "block")
	if w = f.request(http.MethodPost, detailPath(f.other, "other")+"/review", values); w.Code != http.StatusBadRequest {
		t.Fatalf("block without confirm = %d", w.Code)
	}
}

func TestAdminTimezoneShownBesideUTC(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	utc := regexp.MustCompile(`\d{2} \w{3} \d{4}, \d{2}:\d{2}:\d{2} UTC`)
	path := detailPath(f.other, "other")
	body := f.request(http.MethodGet, path, nil).Body.String()
	if !utc.MatchString(body) || strings.Contains(body, "UTC · ") {
		t.Fatal("without a cookie the page should show UTC only")
	}
	// Choosing a zone sets a hardened, host-only cookie and returns to the page.
	form := url.Values{"csrf": {formValue(t, body, "csrf")}, "zone": {"Asia/Kolkata"}, "back": {path}}
	w := f.request(http.MethodPost, "/admin/timezone", form)
	cookies := w.Result().Cookies()
	if w.Code != 303 || w.Header().Get("Location") != path || len(cookies) != 1 {
		t.Fatalf("timezone = %d %v", w.Code, w.Header())
	}
	c := cookies[0]
	if c.Name != tzCookie || c.Value != "Asia/Kolkata" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Domain != "" || c.MaxAge < 86400 {
		t.Fatalf("weak cookie: %+v", c)
	}
	r := httptest.NewRequest(http.MethodGet, "https://dht-tracker.esdy.cc"+path, nil)
	r.Header.Set(accessHeader, f.token)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, r)
	got := rec.Body.String()
	zoned := regexp.MustCompile(`UTC · \d{2} \w{3} \d{4}, \d{2}:\d{2}:\d{2} Asia/Kolkata`)
	if !zoned.MatchString(got) || !utc.MatchString(got) {
		t.Fatal("expected the UTC stamp and the Kolkata stamp together")
	}
	// A bogus zone shows UTC only and does not change who may sign in.
	r = httptest.NewRequest(http.MethodGet, "https://dht-tracker.esdy.cc"+path, nil)
	r.Header.Set(accessHeader, f.token)
	r.AddCookie(&http.Cookie{Name: tzCookie, Value: "Mars/Olympus"})
	rec = httptest.NewRecorder()
	f.h.ServeHTTP(rec, r)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "UTC · ") || !utc.MatchString(rec.Body.String()) {
		t.Fatal("bogus zone should fall back to UTC only")
	}
	// Unknown zone, wrong CSRF and an off-site back target are all refused.
	bad := url.Values{"csrf": {form.Get("csrf")}, "zone": {"Mars/Olympus"}}
	if w = f.request(http.MethodPost, "/admin/timezone", bad); w.Code != 400 {
		t.Fatalf("unknown zone = %d", w.Code)
	}
	bad = url.Values{"csrf": {"wrong"}, "zone": {"UTC"}}
	if w = f.request(http.MethodPost, "/admin/timezone", bad); w.Code != 403 {
		t.Fatalf("bad csrf = %d", w.Code)
	}
	form.Set("back", "https://evil.example/admin/reports")
	if w = f.request(http.MethodPost, "/admin/timezone", form); w.Header().Get("Location") != "/admin/reports" {
		t.Fatalf("off-site back followed: %s", w.Header().Get("Location"))
	}
}

func TestAdminStatusCountsLinkToFiltersKeepingReason(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	body := f.request(http.MethodGet, "/admin/reports?status=pending&reason=other", nil).Body.String()
	for _, status := range []string{"pending", "addressed", "reviewed"} {
		if !strings.Contains(body, `href="/admin/reports?status=`+status+`&amp;reason=other"`) {
			t.Fatalf("no %s link that keeps reason=other: %s", status, regexp.MustCompile(`<p class="count-note".*`).FindString(body))
		}
	}
}

func TestAdminCanRemoveAMaskButNeverABlock(t *testing.T) {
	f := newAdminFixture(t)
	f.login(t)
	path := detailPath(f.other, "other")
	// No mask yet: no undo offered.
	if body := f.request(http.MethodGet, path, nil).Body.String(); strings.Contains(body, "/unmask") {
		t.Fatal("unmask offered with no operator mask")
	}
	f.reviewLocation(t, f.other, "other", "mask")
	if f.deny.Lookup(f.other) != denylist.Mask {
		t.Fatal("mask not published")
	}
	body := f.request(http.MethodGet, path, nil).Body.String()
	form := url.Values{"csrf": {formValue(t, body, "csrf")}, "review": {formValue(t, body, "review")}}
	if !strings.Contains(body, path+"/unmask") {
		t.Fatal("no unmask form after a dashboard mask")
	}
	// Needs confirmation, a valid CSRF token and a current review version.
	if w := f.request(http.MethodPost, path+"/unmask", form); w.Code != 400 {
		t.Fatalf("unconfirmed unmask = %d", w.Code)
	}
	form.Set("confirm", "unmask")
	stale := url.Values{"csrf": {form.Get("csrf")}, "review": {"999"}, "confirm": {"unmask"}}
	if w := f.request(http.MethodPost, path+"/unmask", stale); w.Code != 409 {
		t.Fatalf("stale unmask = %d", w.Code)
	}
	bad := url.Values{"csrf": {"wrong"}, "review": {form.Get("review")}, "confirm": {"unmask"}}
	if w := f.request(http.MethodPost, path+"/unmask", bad); w.Code != 403 {
		t.Fatalf("bad csrf = %d", w.Code)
	}
	w := f.request(http.MethodPost, path+"/unmask", form)
	if w.Code != 303 || w.Header().Get("Location") != path+"?saved=unmask" {
		t.Fatalf("unmask = %d %s", w.Code, w.Header().Get("Location"))
	}
	if f.deny.Lookup(f.other) != denylist.None {
		t.Fatal("mask still live after removal")
	}
	body = f.request(http.MethodGet, path+"?saved=unmask", nil).Body.String()
	if !strings.Contains(body, "Mask removed") || !strings.Contains(body, ">Needs review</span>") {
		t.Fatal("report did not reopen with a notice")
	}
	if w := f.request(http.MethodPost, path+"/unmask", form); w.Code != 409 {
		t.Fatalf("second unmask with the old form = %d", w.Code)
	}
	// A block stays: it deleted the metadata, so there is no undo.
	f.reviewLocation(t, f.other, "other", "block")
	if f.deny.Lookup(f.other) != denylist.Block {
		t.Fatal("block not published")
	}
	body = f.request(http.MethodGet, path, nil).Body.String()
	if strings.Contains(body, "/unmask") {
		t.Fatal("unmask offered for a block")
	}
	form = url.Values{"csrf": {formValue(t, body, "csrf")}, "review": {formValue(t, body, "review")}, "confirm": {"unmask"}}
	if w := f.request(http.MethodPost, path+"/unmask", form); w.Code != 409 || f.deny.Lookup(f.other) != denylist.Block {
		t.Fatalf("a block was lifted: %d", w.Code)
	}
}
