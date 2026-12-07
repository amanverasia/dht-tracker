package agg

import (
	"math"
	"math/rand/v2"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

const Slices = krpc.RingSlices

// Slice maps an ID to one of 360 keyspace slices by its top 16 bits.
func Slice(id krpc.ID) int { return krpc.RingSlice(id) }

// sample adds v to buf, keeping a uniform random sample of at most max items.
func sample[T any](buf []T, seen *int, max int, v T, rng *rand.Rand) []T {
	*seen++
	if len(buf) < max {
		return append(buf, v)
	}
	if j := rng.IntN(*seen); j < max {
		buf[j] = v
	}
	return buf
}

type ring struct {
	counts [Slices]float64
	ema    [Slices]float64
	chords [][2]int
	chordN int
	ticks  []int
	tickN  int
}

func (r *ring) hit(s int) { r.counts[s]++ }

// frame folds this second's counts into a moving average, scales it to
// 0–255 against the busiest slice (log scale), and clears per-second data.
func (r *ring) frame() wire.Ring {
	var peak float64
	for i := range r.ema {
		r.ema[i] = 0.7*r.ema[i] + 0.3*r.counts[i]
		r.counts[i] = 0
		peak = max(peak, r.ema[i])
	}
	out := wire.Ring{Slices: make([]int, Slices), Chords: r.chords, Ticks: r.ticks}
	if peak > 0 {
		den := math.Log1p(peak)
		for i, v := range r.ema {
			out.Slices[i] = int(math.Round(255 * math.Log1p(v) / den))
		}
	}
	if out.Chords == nil {
		out.Chords = [][2]int{}
	}
	if out.Ticks == nil {
		out.Ticks = []int{}
	}
	r.chords, r.chordN, r.ticks, r.tickN = nil, 0, nil, 0
	return out
}
