package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Regression tests for the external assessment of 2026-11-26.

// Finding 7: control characters in a search term were passed to the index
// and produced a 500. They are now refused with 400 everywhere a term is
// accepted.
func TestSearchRejectsControlCharacters(t *testing.T) {
	srv, _, _ := setup(t)
	for _, path := range []string{
		"/api/search?q=a%00b", "/api/search?q=%00a", "/api/search?q=%00", "/api/search?q=a%1b%5b31m",
		"/api/search?q=a%0d%0ab", "/api/search?q=%ff%fe",
		"/feeds/recent.xml?q=a%00b", "/feeds/recent.json?q=a%1bb",
		"/search/a%1b%5b31mRED",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", path, resp.StatusCode)
		}
	}
	// Ordinary terms, including non-ASCII ones, still work. The fixture
	// allows a burst of one search, so each gets a fresh server.
	for _, path := range []string{"/api/search?q=ubuntu", "/api/search?q=%E6%97%A5%E5%8A%87", "/search/ubuntu"} {
		srv, _, _ := setup(t)
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s = %d, want 200", path, resp.StatusCode)
		}
	}
}

// Finding 2: the static handler listed /assets/. Directories are now 404.
func TestStaticDirectoriesAreNotListed(t *testing.T) {
	srv, _, _ := setup(t)
	for _, path := range []string{"/assets/", "/assets"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || strings.Contains(string(body), "app-abc1.js") {
			t.Errorf("%s = %d, body lists files: %q", path, resp.StatusCode, body)
		}
	}
	// Files in the directory are still served.
	resp, err := http.Get(srv.URL + "/assets/app-abc1.js")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("asset = %d", resp.StatusCode)
	}
}

// Finding 6: HSTS covers subdomains of dht-tracker.esdy.cc (there are none today).
func TestHSTSIncludesSubdomains(t *testing.T) {
	srv, _, _ := setup(t)
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Fatalf("HSTS = %q", got)
	}
}

// /.well-known/security.txt follows RFC 9116 and has not expired.
func TestSecurityTxt(t *testing.T) {
	srv, _, _ := setup(t)
	resp, err := http.Get(srv.URL + "/.well-known/security.txt")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("security.txt = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, want := range []string{"Contact: mailto:", "Expires: ", "Canonical: https://dht-tracker.esdy.cc/.well-known/security.txt"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("security.txt missing %q:\n%s", want, body)
		}
	}
	exp, err := time.Parse(time.RFC3339, securityTxtExpires)
	if err != nil {
		t.Fatal(err)
	}
	if time.Now().After(exp) {
		t.Fatalf("security.txt expired on %s: review the contact and move Expires forward (under a year)", securityTxtExpires)
	}
	if time.Until(exp) > 366*24*time.Hour {
		t.Fatalf("security.txt Expires %s is more than a year ahead (RFC 9116)", securityTxtExpires)
	}
}
