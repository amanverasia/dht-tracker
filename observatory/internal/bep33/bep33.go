// Package bep33 implements the bloom filters used by DHT scrapes (BEP 33).
package bep33

import (
	"crypto/sha1"
	"math"
	"math/bits"
	"net/netip"
)

const m = 256 * 8

// Bloom is a 2048-bit BEP 33 bloom filter.
type Bloom [256]byte

func (b *Bloom) Insert(ip netip.Addr) {
	h := sha1.Sum(ip.Unmap().AsSlice())
	for _, idx := range [2]int{int(h[0]) | int(h[1])<<8, int(h[2]) | int(h[3])<<8} {
		idx %= m
		b[idx/8] |= 1 << (idx % 8)
	}
}

func (b *Bloom) Union(o *Bloom) {
	for i := range b {
		b[i] |= o[i]
	}
}

// Estimate returns the approximate number of distinct IPs in the filter.
func (b *Bloom) Estimate() float64 {
	zeros := 0
	for _, x := range b {
		zeros += 8 - bits.OnesCount8(x)
	}
	// A saturated filter (no zero bits) would give log(0) = -Inf; BEP 33's
	// estimate breaks down near 8000 entries anyway, so cap at one zero bit.
	c := max(1, min(m-1, zeros))
	return math.Log(float64(c)/m) / (2 * math.Log(1-1.0/m))
}

// MaxEstimate is the largest value Estimate returns (one zero bit left).
var MaxEstimate = math.Log(1.0/m) / (2 * math.Log(1-1.0/m))

func FromString(s string) (Bloom, bool) {
	var b Bloom
	if len(s) != len(b) {
		return b, false
	}
	copy(b[:], s)
	return b, true
}
