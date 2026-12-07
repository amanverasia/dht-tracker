package api

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// AccessConfig names the Cloudflare Access application that guards /admin.
// Both values are public identifiers, not secrets.
type AccessConfig struct {
	// TeamDomain is the Zero Trust team domain, e.g.
	// "example.cloudflareaccess.com".
	TeamDomain string
	// AUD is the application's audience tag (64 hex characters).
	AUD string
}

var (
	teamDomainRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}\.cloudflareaccess\.com$`)
	audRE        = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Validate reports whether the configuration is well formed.
func (c AccessConfig) Validate() error {
	if !teamDomainRE.MatchString(c.TeamDomain) {
		return fmt.Errorf("admin access team domain must look like <team>.cloudflareaccess.com")
	}
	if !audRE.MatchString(c.AUD) {
		return fmt.Errorf("admin access aud must be the application's 64-hex audience tag")
	}
	return nil
}

var errAccessToken = errors.New("invalid Cloudflare Access token")

// accessClockSkew tolerates small clock differences on exp/nbf.
const accessClockSkew = time.Minute

// Cloudflare rotates signing keys about every six weeks and publishes the
// next one ahead of time; refresh daily, and at most every 30 s on an
// unknown key ID.
const (
	accessKeysMaxAge   = 24 * time.Hour
	accessKeysRetryGap = 30 * time.Second
)

// accessVerifier checks the Cf-Access-Jwt-Assertion header Cloudflare adds
// to every request that passed the Access application: an RS256 JWT signed
// by the team's keys, for our audience, from our team, and unexpired.
type accessVerifier struct {
	iss      string
	aud      string
	certsURL string
	client   *http.Client
	now      func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
	tried   time.Time
}

func newAccessVerifier(c AccessConfig) (*accessVerifier, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &accessVerifier{
		iss:      "https://" + c.TeamDomain,
		aud:      c.AUD,
		certsURL: "https://" + c.TeamDomain + "/cdn-cgi/access/certs",
		client:   &http.Client{Timeout: 5 * time.Second},
		now:      time.Now,
	}, nil
}

type accessClaims struct {
	Aud     audience `json:"aud"`
	Iss     string   `json:"iss"`
	Sub     string   `json:"sub"`
	Exp     int64    `json:"exp"`
	Nbf     int64    `json:"nbf"`
	Iat     int64    `json:"iat"`
	Type    string   `json:"type"`
	Subject string   `json:"-"`
}

// audience accepts the JWT "aud" claim as a string or a list.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*a = many
	return nil
}

func b64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

func (v *accessVerifier) verify(ctx context.Context, token string) (accessClaims, error) {
	var c accessClaims
	if len(token) > 8<<10 {
		return c, errAccessToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return c, errAccessToken
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	raw, err := b64(parts[0])
	if err != nil || json.Unmarshal(raw, &hdr) != nil || hdr.Alg != "RS256" || hdr.Kid == "" {
		return c, errAccessToken
	}
	sig, err := b64(parts[2])
	if err != nil {
		return c, errAccessToken
	}
	key := v.key(ctx, hdr.Kid)
	if key == nil {
		return c, errAccessToken
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return c, errAccessToken
	}
	raw, err = b64(parts[1])
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, errAccessToken
	}
	now := v.now()
	switch {
	case c.Iss != v.iss:
		return c, errAccessToken
	case !containsAud(c.Aud, v.aud):
		return c, errAccessToken
	case c.Exp == 0 || now.After(time.Unix(c.Exp, 0).Add(accessClockSkew)):
		return c, errAccessToken
	case c.Nbf != 0 && now.Before(time.Unix(c.Nbf, 0).Add(-accessClockSkew)):
		return c, errAccessToken
	case c.Sub == "":
		return c, errAccessToken
	}
	c.Subject = c.Sub
	return c, nil
}

func containsAud(list audience, want string) bool {
	for _, a := range list {
		if a == want {
			return true
		}
	}
	return false
}

// key returns the signing key for kid, refreshing the key set when it is
// stale or kid is unknown (rate-limited so bad tokens cannot hammer the
// certs endpoint).
func (v *accessVerifier) key(ctx context.Context, kid string) *rsa.PublicKey {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	k := v.keys[kid]
	if k != nil && now.Sub(v.fetched) < accessKeysMaxAge {
		return k
	}
	if now.Sub(v.tried) < accessKeysRetryGap {
		return k
	}
	v.tried = now
	keys, err := v.fetch(ctx)
	if err != nil {
		return k // keep using a known key if the refresh fails
	}
	v.keys, v.fetched = keys, now
	return v.keys[kid]
}

func (v *accessVerifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certsURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("access certs: %s", resp.Status)
	}
	return parseJWKS(io.LimitReader(resp.Body, 64<<10))
}

func parseJWKS(r io.Reader) (map[string]*rsa.PublicKey, error) {
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(r).Decode(&set); err != nil {
		return nil, err
	}
	out := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || (k.Alg != "" && k.Alg != "RS256") || k.Kid == "" {
			continue
		}
		n, err1 := b64(k.N)
		e, err2 := b64(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		var exp int
		for _, b := range e {
			exp = exp<<8 | int(b)
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exp}
		if pub.N.BitLen() < 2048 || exp < 3 {
			continue
		}
		out[k.Kid] = pub
	}
	if len(out) == 0 {
		return nil, errors.New("access certs: no usable RS256 keys")
	}
	return out, nil
}
