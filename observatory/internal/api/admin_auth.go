package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
)

// Admin sign-in is Cloudflare Access only: there is no password, login page
// or session store here. Cloudflare authenticates the operator at the edge
// and adds a signed Cf-Access-Jwt-Assertion header; every admin request
// verifies it (see accessVerifier), so a request that reaches the origin
// some other way (a new hostname on the tunnel, a local shell) is refused.

// accessHeader is the header Cloudflare adds to requests that passed Access.
const accessHeader = "Cf-Access-Jwt-Assertion"

type adminSession struct {
	// Subject is Access's opaque user ID. It is never logged or shown.
	Subject string
	CSRF    string
}

type adminAuth struct {
	verifier *accessVerifier
	// csrfKey binds form tokens to the Access user and this process.
	csrfKey [32]byte
}

func newAdminAuth(v *accessVerifier) *adminAuth {
	if v == nil {
		return nil
	}
	a := &adminAuth{verifier: v}
	rand.Read(a.csrfKey[:])
	return a
}

// session verifies the request's Access token. The CSRF token is derived
// from the Access subject, so forms need no server-side session state.
func (a *adminAuth) session(r *http.Request) (adminSession, bool) {
	token := r.Header.Get(accessHeader)
	if token == "" {
		return adminSession{}, false
	}
	claims, err := a.verifier.verify(r.Context(), token)
	if err != nil {
		return adminSession{}, false
	}
	mac := hmac.New(sha256.New, a.csrfKey[:])
	mac.Write([]byte(claims.Subject))
	return adminSession{Subject: claims.Subject, CSRF: base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}, true
}

// Browser POSTs must originate on this host. Never trust forwarded host
// headers; the Access token and form token authenticate us.
func adminSameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	u, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, r.Host) && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == ""
}
func adminForm(w http.ResponseWriter, r *http.Request) bool {
	if !adminSameOrigin(r) {
		http.Error(w, "This form must be submitted from this site.", http.StatusForbidden)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form.", http.StatusBadRequest)
		return false
	}
	return true
}
func validAdminCSRF(r *http.Request, session adminSession) bool {
	return subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(session.CSRF)) == 1
}
