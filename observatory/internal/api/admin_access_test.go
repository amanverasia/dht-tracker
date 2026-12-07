package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

// testAccess stands in for a Cloudflare Access team: it signs tokens with a
// throwaway RSA key and serves the matching JWKS like /cdn-cgi/access/certs.
type testAccess struct {
	key    *rsa.PrivateKey
	kid    string
	cfg    AccessConfig
	certs  *httptest.Server
	served atomic.Int64
}

func newTestAccess(t *testing.T) *testAccess {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ta := &testAccess{key: key, kid: "test-kid-1",
		cfg: AccessConfig{TeamDomain: "test-team.cloudflareaccess.com", AUD: strings.Repeat("ab", 32)}}
	ta.certs = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ta.served.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{jwk(ta.kid, &key.PublicKey)}})
	}))
	t.Cleanup(ta.certs.Close)
	return ta
}

func jwk(kid string, pub *rsa.PublicKey) map[string]string {
	return map[string]string{"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())}
}

// point aims a server's verifier at the fake certs endpoint.
func (ta *testAccess) point(t *testing.T, s *Server) *Server {
	t.Helper()
	if s.admin == nil {
		t.Fatal("admin disabled: AdminAccess not set")
	}
	s.admin.verifier.certsURL = ta.certs.URL
	s.admin.verifier.client = ta.certs.Client()
	return s
}

// server builds a Server with Access enabled and pointed at the fake team.
func (ta *testAccess) server(t *testing.T, cfg Config, st *store.Store, live LiveSource, hub *Hub) *Server {
	t.Helper()
	cfg.AdminAccess = &ta.cfg
	return ta.point(t, New(cfg, st, live, hub, staticFS))
}

// token signs claims (defaults: valid for this app, subject "operator").
func (ta *testAccess) token(mutate func(h, c map[string]any)) string {
	now := time.Now()
	hdr := map[string]any{"alg": "RS256", "kid": ta.kid, "typ": "JWT"}
	claims := map[string]any{"aud": []string{ta.cfg.AUD}, "iss": "https://" + ta.cfg.TeamDomain, "sub": "operator-uuid",
		"email": "operator@example.com", "type": "app", "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	if mutate != nil {
		mutate(hdr, claims)
	}
	return signJWT(ta.key, hdr, claims)
}

func signJWT(key *rsa.PrivateKey, hdr, claims map[string]any) string {
	h, _ := json.Marshal(hdr)
	c, _ := json.Marshal(claims)
	unsigned := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	sum := sha256.Sum256([]byte(unsigned))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestAccessConfigValidate(t *testing.T) {
	good := AccessConfig{TeamDomain: "team.cloudflareaccess.com", AUD: strings.Repeat("0a", 32)}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []AccessConfig{
		{TeamDomain: "evil.example", AUD: good.AUD},
		{TeamDomain: "team.cloudflareaccess.com.evil.example", AUD: good.AUD},
		{TeamDomain: "https://team.cloudflareaccess.com", AUD: good.AUD},
		{TeamDomain: good.TeamDomain, AUD: "short"},
		{TeamDomain: good.TeamDomain, AUD: strings.Repeat("ZZ", 32)},
	} {
		if bad.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestAccessVerifierClaims(t *testing.T) {
	ta := newTestAccess(t)
	v, err := newAccessVerifier(ta.cfg)
	if err != nil {
		t.Fatal(err)
	}
	v.certsURL, v.client = ta.certs.URL, ta.certs.Client()
	ctx := t.Context()
	if c, err := v.verify(ctx, ta.token(nil)); err != nil || c.Subject != "operator-uuid" {
		t.Fatalf("valid token rejected: %v", err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, tok := range map[string]string{
		"wrong aud":      ta.token(func(_, c map[string]any) { c["aud"] = []string{strings.Repeat("cd", 32)} }),
		"aud as string":  ta.token(func(_, c map[string]any) { c["aud"] = strings.Repeat("cd", 32) }),
		"wrong issuer":   ta.token(func(_, c map[string]any) { c["iss"] = "https://other.cloudflareaccess.com" }),
		"expired":        ta.token(func(_, c map[string]any) { c["exp"] = time.Now().Add(-2 * time.Hour).Unix() }),
		"no expiry":      ta.token(func(_, c map[string]any) { delete(c, "exp") }),
		"not yet valid":  ta.token(func(_, c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() }),
		"no subject":     ta.token(func(_, c map[string]any) { c["sub"] = "" }),
		"alg none":       ta.token(func(h, _ map[string]any) { h["alg"] = "none" }),
		"alg HS256":      ta.token(func(h, _ map[string]any) { h["alg"] = "HS256" }),
		"unknown kid":    ta.token(func(h, _ map[string]any) { h["kid"] = "nope" }),
		"foreign key":    signJWT(other, map[string]any{"alg": "RS256", "kid": ta.kid}, map[string]any{"aud": ta.cfg.AUD, "iss": "https://" + ta.cfg.TeamDomain, "sub": "x", "exp": time.Now().Add(time.Hour).Unix()}),
		"garbage":        "not.a.jwt",
		"two parts":      "abc.def",
		"tampered claim": tamper(ta.token(nil)),
	} {
		if _, err := v.verify(ctx, tok); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A plain string aud for our app is fine.
	if _, err := v.verify(ctx, ta.token(func(_, c map[string]any) { c["aud"] = ta.cfg.AUD })); err != nil {
		t.Errorf("string aud rejected: %v", err)
	}
	// Unknown kids cannot hammer the certs endpoint.
	before := ta.served.Load()
	for i := 0; i < 20; i++ {
		v.verify(ctx, ta.token(func(h, _ map[string]any) { h["kid"] = "nope" }))
	}
	if n := ta.served.Load() - before; n > 1 {
		t.Fatalf("certs fetched %d times for unknown kids", n)
	}
}

func tamper(tok string) string {
	parts := strings.Split(tok, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	raw = []byte(strings.Replace(string(raw), "operator-uuid", "attacker-uuid", 1))
	parts[1] = base64.RawURLEncoding.EncodeToString(raw)
	return strings.Join(parts, ".")
}

func TestParseJWKSRejectsWeakKeys(t *testing.T) {
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	body, _ := json.Marshal(map[string]any{"keys": []map[string]string{jwk("weak", &weak.PublicKey)}})
	if _, err := parseJWKS(strings.NewReader(string(body))); err == nil {
		t.Fatal("1024-bit key accepted")
	}
}

func adminGet(h http.Handler, path, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "https://dht-tracker.esdy.cc"+path, nil)
	if token != "" {
		r.Header.Set(accessHeader, token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAdminRequiresAccessToken(t *testing.T) {
	ta := newTestAccess(t)
	h := ta.server(t, Config{}, nil, nil, nil).Handler()
	for name, tok := range map[string]string{
		"no token":      "",
		"bad token":     "x.y.z",
		"other app aud": ta.token(func(_, c map[string]any) { c["aud"] = []string{strings.Repeat("cd", 32)} }),
	} {
		w := adminGet(h, "/admin/reports", tok)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "Reports</h2>") {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	// The old password routes are gone.
	if w := adminGet(h, "/admin/login", ta.token(nil)); w.Code != http.StatusNotFound {
		t.Errorf("/admin/login = %d, want 404", w.Code)
	}
	w := adminGet(h, "/admin/traffic", ta.token(nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/cdn-cgi/access/logout"`) {
		t.Fatalf("/admin/traffic with token = %d", w.Code)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("admin Referrer-Policy = %q; browser form POSTs need a same-origin Origin", got)
	}
}

// Admin is off entirely without an Access configuration.
func TestAdminDisabledWithoutAccess(t *testing.T) {
	h := New(Config{}, nil, nil, nil, staticFS).Handler()
	if w := adminGet(h, "/admin/reports", "anything"); w.Code != http.StatusNotFound {
		t.Fatalf("admin without Access config = %d, want 404", w.Code)
	}
	bad := AccessConfig{TeamDomain: "evil.example", AUD: "x"}
	h = New(Config{AdminAccess: &bad}, nil, nil, nil, staticFS).Handler()
	if w := adminGet(h, "/admin/reports", "anything"); w.Code != http.StatusNotFound {
		t.Fatalf("admin with invalid Access config = %d, want 404", w.Code)
	}
}

func TestAdminFormOriginGuard(t *testing.T) {
	ta := newTestAccess(t)
	h := ta.server(t, Config{}, nil, nil, nil).Handler()
	tok := ta.token(nil)
	csrf := formValue(t, adminGet(h, "/admin/traffic", tok).Body.String(), "csrf")
	post := func(origin, site, token, csrf string) int {
		r := httptest.NewRequest(http.MethodPost, "https://dht-tracker.esdy.cc/admin/timezone",
			strings.NewReader(url.Values{"csrf": {csrf}, "zone": {"UTC"}, "back": {"/admin/traffic"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set(accessHeader, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		name, origin, site string
		want               int
	}{
		{"same origin", "https://dht-tracker.esdy.cc", "same-origin", http.StatusSeeOther},
		{"null origin", "null", "same-origin", http.StatusForbidden},
		{"missing origin", "", "same-origin", http.StatusForbidden},
		{"cross origin", "https://other.example", "cross-site", http.StatusForbidden},
		{"origin mismatch despite fetch metadata", "https://other.example", "same-origin", http.StatusForbidden},
		{"cross-site fetch despite matching origin", "https://dht-tracker.esdy.cc", "cross-site", http.StatusForbidden},
		{"same-site sibling", "https://other.esdy.cc", "same-site", http.StatusForbidden},
		{"insecure origin", "http://dht-tracker.esdy.cc", "same-origin", http.StatusForbidden},
	} {
		if got := post(tc.origin, tc.site, tok, csrf); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
	// The CSRF token is bound to the Access user.
	otherUser := ta.token(func(_, c map[string]any) { c["sub"] = "someone-else" })
	if got := post("https://dht-tracker.esdy.cc", "same-origin", otherUser, csrf); got != http.StatusForbidden {
		t.Errorf("CSRF token accepted for another Access user: %d", got)
	}
	if got := post("https://dht-tracker.esdy.cc", "same-origin", tok, "forged"); got != http.StatusForbidden {
		t.Errorf("forged CSRF accepted: %d", got)
	}
}
