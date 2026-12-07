package api

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the zone list must work on a host without /usr/share/zoneinfo
)

// The operator can pick a local zone to read next to every UTC stamp. It is a
// display preference only: it never touches the database, the logs, the UTC
// text, authorization or CSRF.
const tzCookie = "__Host-dht_tz"
const tzCookieLife = 365 * 24 * time.Hour

// adminZones is the choosable list. A cookie naming anything else is ignored.
var adminZones = []string{
	"UTC", "Asia/Kolkata", "Asia/Dubai", "Asia/Singapore", "Asia/Tokyo", "Australia/Sydney",
	"Europe/London", "Europe/Berlin", "America/New_York", "America/Chicago", "America/Los_Angeles",
}

// adminZone returns the chosen display zone (nil for UTC or no usable choice)
// and the name to mark as selected.
func adminZone(r *http.Request) (*time.Location, string) {
	c, err := r.Cookie(tzCookie)
	if err != nil || c.Value == "UTC" || !slices.Contains(adminZones, c.Value) {
		return nil, "UTC"
	}
	loc, err := time.LoadLocation(c.Value)
	if err != nil {
		return nil, "UTC"
	}
	return loc, c.Value
}

// safeBack only returns to an admin report page on this site.
func safeBack(back string) string {
	u, err := url.Parse(back)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/admin/reports") || strings.ContainsAny(back, "\\\r\n") {
		return "/admin/reports"
	}
	return u.RequestURI()
}

func (s *Server) adminTimezone(w http.ResponseWriter, r *http.Request) {
	if !adminForm(w, r) {
		return
	}
	session, ok := s.admin.session(r)
	if !ok || !validAdminCSRF(r, session) {
		http.Error(w, "Please reload this page and try again.", http.StatusForbidden)
		return
	}
	zone := r.PostForm.Get("zone")
	if !slices.Contains(adminZones, zone) {
		bad(w, "unknown time zone")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: tzCookie, Value: zone, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: int(tzCookieLife.Seconds())})
	http.Redirect(w, r, safeBack(r.PostForm.Get("back")), http.StatusSeeOther)
}
