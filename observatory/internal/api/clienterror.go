package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/time/rate"
)

// A visitor's browser can tell us when the page itself breaks (a script
// error, a failed lens, a live socket that gave up). The report is a log line
// and nothing else: no IP, no URL query, no user agent and no stack are kept,
// and the message is cut short and stripped of anything that could carry
// personal data. It exists so the operator learns a visitor-facing part of the
// site is broken; it is not analytics.
const (
	clientErrorsPerMinute = 6 // per visitor (key held in memory, never logged)
	clientErrorMaxBody    = 2 << 10
	clientErrorMaxMsg     = 200 // runes
)

var (
	clientErrorKinds  = map[string]bool{"error": true, "rejection": true, "ws": true, "lens": true}
	clientErrorRoutes = map[string]bool{"ring": true, "graph": true, "stats": true, "other": true}
	// A URL's query and fragment can hold a search term or an infohash.
	queryOrFragment = regexp.MustCompile(`[?#]\S*`)
	addrV4          = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	addrV6          = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}\b|\b[0-9a-f]{1,4}(?::[0-9a-f]{1,4})*::(?:[0-9a-f]{1,4}(?::[0-9a-f]{1,4})*)?`)
	hex40           = regexp.MustCompile(`(?i)\b[0-9a-f]{40}\b`)
)

// cleanClientMessage makes a browser-supplied message safe to log: printable
// text only, single spaces, no URL queries, addresses or infohashes, bounded.
func cleanClientMessage(s string) string {
	s = queryOrFragment.ReplaceAllString(s, "")
	s = addrV6.ReplaceAllString(s, "[addr]")
	s = addrV4.ReplaceAllString(s, "[addr]")
	s = hex40.ReplaceAllString(s, "[hash]")
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r) || r == ' ' || r == ' ':
			space = true
			continue
		case !unicode.IsPrint(r):
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	out := []rune(b.String())
	if len(out) > clientErrorMaxMsg {
		out = append(out[:clientErrorMaxMsg], '…')
	}
	return string(out)
}

// newClientErrorBudget caps the whole site's reports, so a buggy page loaded
// by many visitors cannot flood the journal.
func newClientErrorBudget() *rate.Limiter { return rate.NewLimiter(rate.Every(3*time.Second), 20) }

func (s *Server) handleClientError(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOriginIfPresent(r) {
		http.Error(w, "reports must come from this site", http.StatusForbidden)
		return
	}
	if !s.clientErrors.allow(visitorKey(r), time.Now()) || !s.clientBudget.Allow() {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "too many reports; slow down", http.StatusTooManyRequests)
		return
	}
	var in struct{ Kind, Route, Msg string }
	r.Body = http.MaxBytesReader(w, r.Body, clientErrorMaxBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !clientErrorKinds[in.Kind] {
		bad(w, "kind must be one of error, rejection, ws, lens")
		return
	}
	if !clientErrorRoutes[in.Route] {
		in.Route = "other"
	}
	slog.Warn("client error", "kind", in.Kind, "route", in.Route, "msg", cleanClientMessage(in.Msg))
	w.WriteHeader(http.StatusNoContent)
}
