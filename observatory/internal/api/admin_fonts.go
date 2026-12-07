package api

import (
	"io/fs"
	"path"
	"strings"
)

// adminFonts are the site's own self-hosted font files (hashed by the Vite
// build), so the private admin pages use the same type as the public site.
// Empty fields fall back to the CSS font stacks.
type adminFonts struct {
	Mono400, Mono500, Mono400Ext, Mono500Ext, Serif, SerifExt string
}

// findAdminFonts looks up the built font assets by their stable prefixes.
func findAdminFonts(static fs.FS) adminFonts {
	var f adminFonts
	if static == nil {
		return f
	}
	entries, err := fs.ReadDir(static, "assets")
	if err != nil {
		return f
	}
	want := map[string]*string{
		"ibm-plex-mono-latin-400-normal-":       &f.Mono400,
		"ibm-plex-mono-latin-500-normal-":       &f.Mono500,
		"ibm-plex-mono-latin-ext-400-normal-":   &f.Mono400Ext,
		"ibm-plex-mono-latin-ext-500-normal-":   &f.Mono500Ext,
		"source-serif-4-latin-opsz-normal-":     &f.Serif,
		"source-serif-4-latin-ext-opsz-normal-": &f.SerifExt,
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".woff2") {
			continue
		}
		// Prefixes are unambiguous: "latin-400-" never matches "latin-ext-400-".
		for prefix, dst := range want {
			if strings.HasPrefix(name, prefix) {
				*dst = "/" + path.Join("assets", name)
			}
		}
	}
	return f
}
