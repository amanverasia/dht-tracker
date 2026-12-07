package routing

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"net/netip"
	"sync"
	"time"
)

const tokenRotation = 5 * time.Minute

// Tokens issues get_peers tokens bound to the requester's IP. Secrets rotate
// every 5 minutes; tokens from the previous secret remain valid.
type Tokens struct {
	mu        sync.Mutex
	cur, prev [16]byte
	rotated   time.Time
}

func NewTokens(now time.Time) *Tokens {
	t := &Tokens{rotated: now}
	rand.Read(t.cur[:])
	t.prev = t.cur
	return t
}

func (t *Tokens) rotate(now time.Time) {
	for now.Sub(t.rotated) >= tokenRotation {
		t.prev = t.cur
		rand.Read(t.cur[:])
		t.rotated = t.rotated.Add(tokenRotation)
	}
}

func mac(secret [16]byte, ip netip.Addr) string {
	h := hmac.New(sha1.New, secret[:])
	h.Write(ip.Unmap().AsSlice())
	return string(h.Sum(nil)[:8])
}

func (t *Tokens) Make(ip netip.Addr, now time.Time) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rotate(now)
	return mac(t.cur, ip)
}

func (t *Tokens) Valid(tok string, ip netip.Addr, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rotate(now)
	return hmac.Equal([]byte(tok), []byte(mac(t.cur, ip))) || hmac.Equal([]byte(tok), []byte(mac(t.prev, ip)))
}
