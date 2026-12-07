package api

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestFindAdminFonts(t *testing.T) {
	fsys := fstest.MapFS{
		"assets/ibm-plex-mono-latin-400-normal-AAA.woff2":       {},
		"assets/ibm-plex-mono-latin-ext-400-normal-BBB.woff2":   {},
		"assets/ibm-plex-mono-latin-500-normal-C-c.woff2":       {},
		"assets/source-serif-4-latin-opsz-normal-DDD.woff2":     {},
		"assets/source-serif-4-latin-ext-opsz-normal-EEE.woff2": {},
		"assets/ibm-plex-mono-cyrillic-400-normal-FFF.woff2":    {},
		"assets/ibm-plex-mono-latin-400-normal-AAA.woff":        {},
	}
	f := findAdminFonts(fsys)
	want := adminFonts{Mono400: "/assets/ibm-plex-mono-latin-400-normal-AAA.woff2", Mono500: "/assets/ibm-plex-mono-latin-500-normal-C-c.woff2",
		Mono400Ext: "/assets/ibm-plex-mono-latin-ext-400-normal-BBB.woff2", Serif: "/assets/source-serif-4-latin-opsz-normal-DDD.woff2",
		SerifExt: "/assets/source-serif-4-latin-ext-opsz-normal-EEE.woff2"}
	if f != want {
		t.Fatalf("fonts = %+v\nwant   %+v", f, want)
	}
	if (findAdminFonts(nil) != adminFonts{}) {
		t.Fatal("nil FS should give no fonts")
	}
}

// The admin pages load only same-origin fonts, images and the theme script.
func TestAdminCSPAllowsOnlySameOriginAssets(t *testing.T) {
	ta := newTestAccess(t)
	w := adminGet(ta.server(t, Config{}, nil, nil, nil).Handler(), "/admin/traffic", ta.token(nil))
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "font-src 'self'", "script-src 'self'", "img-src 'self'", "frame-ancestors 'none'", "form-action 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("admin CSP %q missing %q", csp, want)
		}
	}
	body := w.Body.String()
	if !strings.Contains(body, `<script src="/theme-init.js"></script>`) || strings.Contains(body, "https://fonts.") || strings.Contains(body, "<script>") {
		t.Fatal("admin page must load only the site's own theme script and no external resources")
	}
}
