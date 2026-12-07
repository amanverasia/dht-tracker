// Package krpc holds the Mainline DHT's KRPC message model (BEP 5) and its
// compact encodings.
package krpc

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/bits"
)

// ID is a 160-bit node ID or infohash.
type ID [20]byte

func RandomID() ID {
	var id ID
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return id
}

// IDFromString converts a 20-byte raw string into an ID.
func IDFromString(s string) (ID, bool) {
	var id ID
	if len(s) != 20 {
		return id, false
	}
	copy(id[:], s)
	return id, true
}

func ParseHexID(s string) (ID, error) {
	var id ID
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 20 {
		return id, fmt.Errorf("krpc: invalid hex id %q", s)
	}
	copy(id[:], b)
	return id, nil
}

func (id ID) String() string { return hex.EncodeToString(id[:]) }

// Raw returns the 20 raw bytes as a string, the form bencode uses.
func (id ID) Raw() string { return string(id[:]) }

// Closer reports whether a is strictly closer to target than b by XOR distance.
func Closer(target, a, b ID) bool {
	for i := range target {
		da, db := a[i]^target[i], b[i]^target[i]
		if da != db {
			return da < db
		}
	}
	return false
}

// CommonPrefixLen returns the number of leading bits a and b share.
func CommonPrefixLen(a, b ID) int {
	for i := range a {
		if x := a[i] ^ b[i]; x != 0 {
			return i*8 + bits.LeadingZeros8(x)
		}
	}
	return 160
}

// RingSlices is how many slices the public ring divides the keyspace into.
const RingSlices = 360

// RingSlice maps an ID to one of RingSlices keyspace slices by its top 16
// bits. It is the only way an ID is ever shown publicly: a slice is 1/360 of
// the keyspace, far too coarse to identify a node or narrow an address.
func RingSlice(id ID) int {
	return int((uint32(id[0])<<8 | uint32(id[1])) * RingSlices >> 16)
}
