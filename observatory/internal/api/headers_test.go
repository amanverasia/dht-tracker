package api

import (
	"strings"
	"testing"
)

// Every response, HTML or API, carries the security headers (#36).
func TestSecurityHeaders(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{"/", "/some/client/route", "/assets/app-abc1.js", "/api/live", "/api/torrents/recent",
		"/api/series?metric=nope", "/healthz"} {
		resp, _ := get(t, srv.URL+p)
		h := resp.Header
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "object-src 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", p, csp, want)
			}
		}
		// Scripts come from the site itself plus the Cloudflare Web Analytics
		// beacon; connections go to the site plus the beacon's endpoint. Nothing
		// else third-party (fonts are self-hosted, #41), and no inline or eval'd code.
		directives := map[string]string{}
		for _, d := range strings.Split(csp, ";") {
			if d = strings.TrimSpace(d); d != "" {
				name, _, _ := strings.Cut(d, " ")
				directives[name] = d
			}
		}
		if got, want := directives["script-src"], "script-src 'self' https://static.cloudflareinsights.com"; got != want {
			t.Errorf("%s: script-src = %q, want %q", p, got, want)
		}
		if got, want := directives["connect-src"], "connect-src 'self' https://cloudflareinsights.com"; got != want {
			t.Errorf("%s: connect-src = %q, want %q", p, got, want)
		}
		if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "google") || strings.Count(csp, "https:") != 2 {
			t.Errorf("%s: CSP allows more than the analytics origins: %q", p, csp)
		}
		for k, want := range map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Referrer-Policy":        "strict-origin-when-cross-origin",
			"X-Frame-Options":        "DENY",
		} {
			if got := h.Get(k); got != want {
				t.Errorf("%s: %s = %q, want %q", p, k, got, want)
			}
		}
		if h.Get("Permissions-Policy") == "" {
			t.Errorf("%s: no Permissions-Policy", p)
		}
		if !strings.HasPrefix(h.Get("Strict-Transport-Security"), "max-age=") {
			t.Errorf("%s: no HSTS", p)
		}
	}
}
