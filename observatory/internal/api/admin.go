package api

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

//go:embed admin.html
var adminHTML string
var adminTemplate = template.Must(template.New("admin").Funcs(template.FuncMap{
	// date always prints the UTC record; with a chosen display zone it adds
	// the same instant in that zone, labelled with the zone name.
	"date": func(loc *time.Location, n int64) string {
		if n == 0 {
			return "Unavailable"
		}
		t := time.Unix(n, 0)
		utc := t.UTC().Format("02 Jan 2006, 15:04:05 UTC")
		if loc == nil {
			return utc
		}
		return utc + " · " + t.In(loc).Format("02 Jan 2006, 15:04:05") + " " + loc.String()
	},
	"zones": func() []string { return adminZones },
	// n prints a count with thousands separators.
	"n": func(v int64) string {
		s := strconv.FormatInt(max(v, -v), 10)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
		if v < 0 {
			return "-" + s
		}
		return s
	},
	"bytes": func(n int64) string {
		for _, u := range []struct {
			n int64
			s string
		}{{1 << 40, "TiB"}, {1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
			if n >= u.n {
				return fmt.Sprintf("%.1f %s", float64(n)/float64(u.n), u.s)
			}
		}
		return fmt.Sprintf("%d bytes", n)
	},
	"reason": func(s string) string {
		switch s {
		case "adult":
			return "Adult content not masked"
		case "abuse":
			return "Suspected child abuse"
		default:
			return "Other"
		}
	},
	"decision": func(s string) string {
		switch s {
		case "mask":
			return "Masked"
		case "block":
			return "Blocked"
		case "dismiss":
			return "Dismissed"
		default:
			return "Pending review"
		}
	},
}).Parse(adminHTML))

type privateReport struct {
	store.ReportRecord
}

func (r privateReport) Effect() string {
	switch r.Restriction {
	case denylist.Block:
		return "Blocked by operator"
	case denylist.Mask:
		if r.CurrentCategory == "adult" {
			return "Masked by operator and classifier"
		}
		return "Masked by operator"
	}
	if r.CurrentCategory == "adult" {
		return "Masked by classifier"
	}
	if !r.Stored {
		return "Outside the current index; no operator restriction"
	}
	return "No current restriction"
}

func (r privateReport) StatusLabel() string {
	if r.Addressed() {
		if r.Restriction == denylist.Block {
			return "Already blocked"
		}
		return "Already masked"
	}
	if r.Pending() {
		return "Needs review"
	}
	if r.ReviewAction == "dismiss" {
		return "Dismissed"
	}
	return "Reviewed"
}

func (r privateReport) StatusNote() string {
	if r.Addressed() {
		return "Current protection addresses this report. It is kept in Already addressed, with its saved evidence and review history."
	}
	if r.Pending() {
		if r.ReviewAction == "mask" && r.Reason != "adult" && r.Masked() {
			return "Adult masking is active, but this allegation still needs review. Dismiss it after review or block the hash if warranted."
		}
		if r.ReviewAction != "" && r.Count > r.ReviewedCount {
			return "New submissions arrived after the latest review. This report needs review again."
		}
		if r.ReviewAction != "" {
			return "The previous restriction is no longer active. This report needs review again."
		}
		return "This allegation still needs review. Masking alone does not resolve abuse or other reports; leaving the index does not prevent collection again."
	}
	return "The latest operator decision covers all current submissions."
}

func (r privateReport) Blocked() bool { return r.Restriction == denylist.Block }

func (r privateReport) URL() string       { return "/admin/reports/" + r.Infohash + "/" + r.Reason }
func (r privateReport) ReviewURL() string { return r.URL() + "/review" }

type adminPage struct {
	Title, Notice, CSRF, Status, Reason, Prev, Next string
	Reports                                         []privateReport
	Detail                                          *privateReport
	Pending, Addressed, Reviewed                    int
	// Display-only time zone (see admin_tz.go): Zone is nil for UTC.
	Zone     *time.Location
	ZoneName string
	Back     string
	Traffic  *trafficPage
	Fonts    adminFonts
}

var reviewNotices = map[string]string{
	"mask":    "Mask decision saved. Public caches can take up to a minute to update.",
	"block":   "Block decision saved. Indexed metadata was removed and future collection is blocked. Public caches can take up to a minute to update.",
	"dismiss": "Dismiss decision saved. Existing restrictions remain in place.",
	"unmask":  "Mask removed. The title and file paths are public again unless the classifier or denylist.txt still masks them. The report needs review again. Public caches can take up to a minute to update.",
}

// display fills in the operator's chosen display zone for a page.
func display(r *http.Request, page adminPage) adminPage {
	page.Zone, page.ZoneName = adminZone(r)
	page.Back = r.URL.RequestURI()
	return page
}

func (s *Server) renderAdmin(w http.ResponseWriter, status int, page adminPage) {
	page.Fonts = s.adminFonts
	var b bytes.Buffer
	if err := adminTemplate.Execute(&b, page); err != nil {
		slog.Error("admin template failed", "err", err)
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(b.Bytes())
}
func (s *Server) adminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/reports", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /admin/reports", s.adminReports)
	mux.HandleFunc("GET /admin/reports/{infohash}/{reason}", s.adminEvidence)
	mux.HandleFunc("POST /admin/reports/{infohash}/{reason}/review", s.adminReview)
	mux.HandleFunc("POST /admin/reports/{infohash}/{reason}/unmask", s.adminUnmask)
	mux.HandleFunc("POST /admin/timezone", s.adminTimezone)
	mux.HandleFunc("GET /admin/traffic", s.adminTraffic)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store, max-age=0")
		w.Header().Set("Vary", "Cookie, "+accessHeader)
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		// no-referrer makes browser HTML form POSTs send Origin: null, which
		// our same-origin guard correctly rejects. Keep the origin on our own
		// forms while still withholding referrers from other sites.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src 'self'; img-src 'self'; script-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		if s.admin == nil {
			http.NotFound(w, r)
			return
		}
		// Cloudflare Access normally stops unauthenticated requests at the
		// edge; this check refuses any that reach the origin another way.
		if _, ok := s.admin.session(r); !ok {
			http.Error(w, "Sign in through Cloudflare Access to use this page.", http.StatusForbidden)
			return
		}
		if s.cfg.Ready != nil && !s.cfg.Ready() {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "The safety scan is running. Please try again shortly.", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *Server) adminReports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status == "" {
		status = "pending"
	}
	reason := q.Get("reason")
	if (status != "all" && status != "pending" && status != "addressed" && status != "reviewed") || (reason != "" && !reportReasons[reason]) {
		bad(w, "invalid filter")
		return
	}
	offset := 0
	if raw := q.Get("offset"); raw != "" {
		var err error
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > 1_000_000 || offset%50 != 0 {
			bad(w, "invalid page")
			return
		}
	}
	reports, err := s.st.Reports(r.Context(), status, reason, offset, s.cfg.Denylist)
	if err != nil {
		slog.Error("list reports failed", "err", err)
		serverError(w)
		return
	}
	session, _ := s.admin.session(r)
	page := display(r, adminPage{Title: "Report inbox", CSRF: session.CSRF, Status: status, Reason: reason,
		Pending: reports.Pending, Addressed: reports.Addressed, Reviewed: reports.Reviewed})
	// Landing here after the last pending report was reviewed.
	page.Notice = reviewNotices[q.Get("saved")]
	for _, record := range reports.Reports {
		page.Reports = append(page.Reports, privateReport{ReportRecord: record})
	}
	pageURL := func(offset int) string {
		v := url.Values{"status": {status}, "reason": {reason}, "offset": {strconv.Itoa(offset)}}
		return "/admin/reports?" + v.Encode()
	}
	if offset > 0 {
		page.Prev = pageURL(offset - 50)
	}
	if reports.More {
		page.Next = pageURL(offset + 50)
	}
	s.renderAdmin(w, http.StatusOK, page)
}
func adminReportID(w http.ResponseWriter, r *http.Request) (krpc.ID, string, bool) {
	ih, err := krpc.ParseHexID(r.PathValue("infohash"))
	reason := r.PathValue("reason")
	if err != nil || !reportReasons[reason] {
		http.NotFound(w, r)
		return ih, reason, false
	}
	return ih, reason, true
}
func (s *Server) adminEvidence(w http.ResponseWriter, r *http.Request) {
	ih, reason, ok := adminReportID(w, r)
	if !ok {
		return
	}
	record, err := s.st.ReportEvidence(r.Context(), ih, reason, s.cfg.Denylist)
	if err != nil {
		slog.Error("read report failed", "err", err)
		serverError(w)
		return
	}
	if record == nil {
		http.NotFound(w, r)
		return
	}
	detail := &privateReport{ReportRecord: *record}
	session, _ := s.admin.session(r)
	var notice string
	saved := r.URL.Query().Get("saved")
	if from := r.URL.Query().Get("from"); from != "" {
		// Redirected here after reviewing another report: say so, so the
		// stored decision is not mistaken for one on this report.
		if validReportRef(from) {
			if msg := reviewNotices[saved]; msg != "" {
				notice = "Previous report: " + msg
			}
		}
	} else if saved == record.ReviewAction || saved == "unmask" {
		notice = reviewNotices[saved]
	}
	s.renderAdmin(w, http.StatusOK, display(r, adminPage{Title: "Review report", CSRF: session.CSRF, Detail: detail, Notice: notice}))
}
func (s *Server) adminReview(w http.ResponseWriter, r *http.Request) {
	if !adminForm(w, r) {
		return
	}
	session, ok := s.admin.session(r)
	if !ok || !validAdminCSRF(r, session) {
		http.Error(w, "Please reload this page and try again.", http.StatusForbidden)
		return
	}
	ih, reason, ok := adminReportID(w, r)
	if !ok {
		return
	}
	action := r.PostForm.Get("action")
	count, err := strconv.Atoi(r.PostForm.Get("count"))
	if err != nil || count < 1 || (action != "mask" && action != "block" && action != "dismiss") {
		bad(w, "invalid review")
		return
	}
	if action == "block" && r.PostForm.Get("confirm") != "block" {
		bad(w, "confirm the permanent block before submitting")
		return
	}
	if s.cfg.Denylist == nil {
		http.Error(w, "Moderation is unavailable.", http.StatusServiceUnavailable)
		return
	}
	s.adminMu.Lock()
	defer s.adminMu.Unlock()
	overrides, err := s.st.ReviewReport(r.Context(), ih, reason, action, count, r.PostForm.Get("review"), time.Now())
	if errors.Is(err, store.ErrReportChanged) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		slog.Error("review report failed", "err", err)
		serverError(w)
		return
	}
	s.cfg.Denylist.SetOverrides(overrides)
	s.InvalidateCaches()
	slog.Info("report reviewed", "infohash", ih.String(), "reason", reason, "action", action, "count", count)
	http.Redirect(w, r, s.afterReview(r.Context(), ih, reason, action), http.StatusSeeOther)
}

// adminUnmask lifts a dashboard mask. A block cannot be lifted here: it
// deleted the metadata and stays a server-side maintenance matter.
func (s *Server) adminUnmask(w http.ResponseWriter, r *http.Request) {
	if !adminForm(w, r) {
		return
	}
	session, ok := s.admin.session(r)
	if !ok || !validAdminCSRF(r, session) {
		http.Error(w, "Please reload this page and try again.", http.StatusForbidden)
		return
	}
	ih, reason, ok := adminReportID(w, r)
	if !ok {
		return
	}
	if r.PostForm.Get("confirm") != "unmask" {
		bad(w, "confirm removing the mask before submitting")
		return
	}
	if s.cfg.Denylist == nil {
		http.Error(w, "Moderation is unavailable.", http.StatusServiceUnavailable)
		return
	}
	s.adminMu.Lock()
	defer s.adminMu.Unlock()
	overrides, err := s.st.RemoveMask(r.Context(), ih, reason, r.PostForm.Get("review"))
	if errors.Is(err, store.ErrReportChanged) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		slog.Error("remove mask failed", "err", err)
		serverError(w)
		return
	}
	s.cfg.Denylist.SetOverrides(overrides)
	s.InvalidateCaches()
	slog.Info("mask removed", "infohash", ih.String(), "reason", reason)
	http.Redirect(w, r, "/admin/reports/"+ih.String()+"/"+reason+"?saved=unmask", http.StatusSeeOther)
}

// validReportRef accepts "<40 hex>/<reason>", the form of the from= parameter.
func validReportRef(v string) bool {
	hash, reason, ok := strings.Cut(v, "/")
	if !ok || !reportReasons[reason] {
		return false
	}
	_, err := krpc.ParseHexID(hash)
	return err == nil
}

// afterReview picks where to send the operator once a decision is saved: the
// next report that still needs review (same reason first), else the pending
// queue. The report just handled is skipped even if it is still pending (a
// mask does not close abuse allegations). If the lookup fails the decision is
// already stored, so fall back to the report just reviewed.
func (s *Server) afterReview(ctx context.Context, ih krpc.ID, reason, action string) string {
	same := "/admin/reports/" + ih.String() + "/" + reason + "?saved=" + action
	for _, want := range []string{reason, ""} {
		page, err := s.st.Reports(ctx, "pending", want, 0, s.cfg.Denylist)
		if err != nil {
			slog.Error("next report lookup failed", "err", err)
			return same
		}
		for _, next := range page.Reports {
			if next.Infohash == ih.String() && next.Reason == reason {
				continue
			}
			return "/admin/reports/" + next.Infohash + "/" + next.Reason + "?saved=" + action + "&from=" + url.QueryEscape(ih.String()+"/"+reason)
		}
	}
	return "/admin/reports?status=pending&saved=" + action
}
