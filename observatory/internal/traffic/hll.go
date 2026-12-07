package traffic

import (
	"math"
	"math/bits"
)

// hll is a HyperLogLog cardinality sketch. It estimates how many distinct
// 64-bit hashes it has seen in fixed memory (2^p bytes), and cannot be turned
// back into the hashes, let alone the inputs behind them.
type hll struct {
	p   uint8
	reg []uint8
}

func newHLL(p uint8) *hll { return &hll{p: p, reg: make([]uint8, 1<<p)} }

func (h *hll) add(x uint64) {
	idx := x >> (64 - h.p)
	w := x<<h.p | 1<<(h.p-1) // the guard bit bounds the run length
	if r := uint8(bits.LeadingZeros64(w) + 1); r > h.reg[idx] {
		h.reg[idx] = r
	}
}

func (h *hll) estimate() float64 {
	m := float64(len(h.reg))
	var sum float64
	zeros := 0
	for _, r := range h.reg {
		sum += math.Ldexp(1, -int(r))
		if r == 0 {
			zeros++
		}
	}
	alpha := 0.7213 / (1 + 1.079/m)
	e := alpha * m * m / sum
	if e <= 2.5*m && zeros > 0 {
		// Small-range correction: linear counting.
		e = m * math.Log(m/float64(zeros))
	}
	return e
}
