// Package bep42 implements BEP 42 node-ID restrictions for IPv4.
package bep42

import (
	"errors"
	"hash/crc32"
	"io"
	"net/netip"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

var v4mask = [4]byte{0x03, 0x0f, 0x3f, 0xff}

func prefix(ip [4]byte, r byte) uint32 {
	for i := range ip {
		ip[i] &= v4mask[i]
	}
	ip[0] |= (r & 0x07) << 5
	return crc32.Checksum(ip[:], castagnoli)
}

// withR fixes id's first 21 bits and last byte for ip and random byte r.
func withR(ip netip.Addr, id krpc.ID, r byte) krpc.ID {
	c := prefix(ip.Unmap().As4(), r)
	id[0] = byte(c >> 24)
	id[1] = byte(c >> 16)
	id[2] = byte(c>>8)&0xf8 | id[2]&0x07
	id[19] = r
	return id
}

// Generate returns a random BEP 42-compliant node ID for an IPv4 address.
func Generate(ip netip.Addr, rnd io.Reader) (krpc.ID, error) {
	var id krpc.ID
	if !ip.Unmap().Is4() {
		return id, errors.New("bep42: only IPv4 is supported")
	}
	if _, err := io.ReadFull(rnd, id[:]); err != nil {
		return id, err
	}
	return withR(ip, id, id[19]), nil
}

// Exempt reports whether ip is a local address that BEP 42 does not restrict.
func Exempt(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// Valid reports whether id is acceptable for ip. Non-IPv4 and exempt
// addresses are always valid.
func Valid(ip netip.Addr, id krpc.ID) bool {
	ip = ip.Unmap()
	if !ip.Is4() || Exempt(ip) {
		return true
	}
	c := prefix(ip.As4(), id[19])
	return id[0] == byte(c>>24) && id[1] == byte(c>>16) && id[2]&0xf8 == byte(c>>8)&0xf8
}
