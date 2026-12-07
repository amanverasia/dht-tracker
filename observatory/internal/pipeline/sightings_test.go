package pipeline

import (
	"runtime"
	"testing"
	"time"

	"github.com/hashicorp/golang-lru/v2/expirable"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func TestSightingsNeedsDistinctReporters(t *testing.T) {
	s := newSightings(100, time.Hour)
	now := time.Unix(1_800_000_000, 0)
	ih, a, b, c := krpc.RandomID(), krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	first := s.sighted(ih, a, 3, now)
	repeat := s.sighted(ih, a, 3, now) // the same reporter does not count twice
	if first || repeat || s.sighted(ih, b, 3, now) {
		t.Fatal("passed before three distinct reporters")
	}
	if !s.sighted(ih, c, 3, now) {
		t.Fatal("third distinct reporter did not pass")
	}
	if s.Len() != 0 {
		t.Fatalf("passed hash still pending: len %d", s.Len())
	}
}

func TestSightingsExpire(t *testing.T) {
	s := newSightings(100, time.Hour)
	now := time.Unix(1_800_000_000, 0)
	ih := krpc.RandomID()
	s.sighted(ih, krpc.RandomID(), 2, now)
	// Still remembered within the TTL...
	if !s.sighted(ih, krpc.RandomID(), 2, now.Add(40*time.Minute)) {
		t.Fatal("sighting forgotten within the TTL")
	}
	s.sighted(ih, krpc.RandomID(), 2, now.Add(40*time.Minute))
	// ...and gone after twice the TTL.
	if s.sighted(ih, krpc.RandomID(), 2, now.Add(3*time.Hour)) {
		t.Fatal("sighting survived well past the TTL")
	}
}

func TestSightingsBounded(t *testing.T) {
	s := newSightings(1000, time.Hour)
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 10_000; i++ {
		s.sighted(krpc.RandomID(), krpc.RandomID(), 2, now)
	}
	if n := s.Len(); n > 1000 {
		t.Fatalf("len %d exceeds capacity 1000", n)
	}
}

func heapAfter(fill func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	fill()
	runtime.GC()
	runtime.ReadMemStats(&b)
	return b.HeapAlloc - a.HeapAlloc
}

// The pending-sightings set is the pipeline's largest structure; at the
// same capacity it must be at least 3x smaller than the expirable LRU of
// reporter IDs it replaced (#16).
func TestSightingsMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates a few hundred MB")
	}
	const n = 200_000
	ids := make([]krpc.ID, n)
	for i := range ids {
		ids[i] = krpc.RandomID()
	}
	from := krpc.RandomID()
	var keepOld *expirable.LRU[krpc.ID, []krpc.ID]
	old := heapAfter(func() {
		keepOld = expirable.NewLRU[krpc.ID, []krpc.ID](n, nil, time.Hour)
		for _, ih := range ids {
			keepOld.Add(ih, []krpc.ID{from})
		}
	})
	var keepNew *sightings
	now := time.Now()
	cur := heapAfter(func() {
		keepNew = newSightings(n, time.Hour)
		for _, ih := range ids {
			keepNew.sighted(ih, from, 2, now)
		}
	})
	runtime.KeepAlive(keepOld)
	runtime.KeepAlive(keepNew)
	if keepNew.Len() < n/2 {
		t.Fatalf("only %d of %d entries kept", keepNew.Len(), n)
	}
	t.Logf("expirable LRU %d B/entry, sightings %d B/entry", old/n, cur/n)
	if cur*3 > old {
		t.Fatalf("sightings use %d B, old LRU %d B: less than 3x smaller", cur, old)
	}
}

func TestCacheLengths(t *testing.T) {
	p := newTest(10)
	p.Submit(krpc.RandomID(), "sample", krpc.RandomID())
	p.known.Add(krpc.RandomID(), struct{}{})
	p.fail(krpc.RandomID(), "timeout")
	if p.SightingsLen() != 1 || p.KnownLen() != 1 || p.FailedLen() != 1 {
		t.Fatalf("lengths sightings=%d known=%d failed=%d", p.SightingsLen(), p.KnownLen(), p.FailedLen())
	}
}
