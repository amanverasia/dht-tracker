package pipeline

import (
	"hash/maphash"
	"sync"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

// MaxMinSightings is the largest MinSightings the sightings set supports:
// each pending hash remembers at most MaxMinSightings-1 earlier reporters.
const MaxMinSightings = 4

// sightEntry holds 32-bit fingerprints of the distinct nodes that reported a
// hash so far; 0 marks an empty slot.
type sightEntry [MaxMinSightings - 1]uint32

// sightings remembers which nodes sampled each pending hash, for the
// distinct-reporters gate. It keeps two generations of plain maps and drops
// the older one when the newer reaches half the capacity or is ttl/2 old, so
// at most capacity entries are held and, while sightings keep arriving, an
// entry lives between ttl/2 and ttl (less when the set fills up early).
// At about 40 bytes an entry it is several times smaller than an expirable
// LRU of reporter IDs. Fingerprints are seeded per process; a collision only
// makes two reporters count as one.
type sightings struct {
	mu      sync.Mutex
	seed    maphash.Seed
	cur     map[krpc.ID]sightEntry
	prev    map[krpc.ID]sightEntry
	half    int
	ttl     time.Duration
	rotated time.Time // when cur was started
}

func newSightings(capacity int, ttl time.Duration) *sightings {
	return &sightings{
		seed: maphash.MakeSeed(),
		cur:  map[krpc.ID]sightEntry{},
		prev: map[krpc.ID]sightEntry{},
		half: max(1, capacity/2),
		ttl:  ttl,
	}
}

func (s *sightings) fingerprint(id krpc.ID) uint32 {
	if fp := uint32(maphash.Bytes(s.seed, id[:])); fp != 0 {
		return fp
	}
	return 1
}

// rotate starts a new generation, dropping the older one, when the newer
// one is full or ttl/2 old. After a gap longer than ttl both are dropped.
func (s *sightings) rotate(now time.Time) {
	if s.rotated.IsZero() {
		s.rotated = now
	}
	switch age := now.Sub(s.rotated); {
	case age >= s.ttl:
		s.prev, s.cur = map[krpc.ID]sightEntry{}, map[krpc.ID]sightEntry{}
	case age >= s.ttl/2 || len(s.cur) >= s.half:
		s.prev, s.cur = s.cur, map[krpc.ID]sightEntry{}
	default:
		return
	}
	s.rotated = now
}

// sighted records that node from sampled ih and reports whether need
// distinct nodes have now done so, forgetting the hash once they have.
// need is clamped to [1, MaxMinSightings].
func (s *sightings) sighted(ih, from krpc.ID, need int, now time.Time) bool {
	need = max(1, min(need, MaxMinSightings))
	fp := s.fingerprint(from)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rotate(now)
	e, ok := s.cur[ih]
	if !ok {
		e = s.prev[ih]
	}
	n := 0
	for _, x := range e {
		if x == 0 {
			break
		}
		if x == fp {
			return false // this node already counted
		}
		n++
	}
	if n+1 >= need {
		delete(s.cur, ih)
		delete(s.prev, ih)
		return true
	}
	e[n] = fp
	delete(s.prev, ih)
	s.cur[ih] = e
	return false
}

// Len is the number of pending hashes held, including ones about to expire.
func (s *sightings) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cur) + len(s.prev)
}
