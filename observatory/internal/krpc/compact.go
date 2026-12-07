package krpc

import (
	"encoding/binary"
	"errors"
	"net/netip"
)

var ErrCompact = errors.New("krpc: malformed compact node info")

// NodeInfo is a DHT node's ID and UDP address.
type NodeInfo struct {
	ID   ID
	Addr netip.AddrPort
}

// EncodeNodes packs IPv4 nodes into BEP 5 compact node info (26 bytes each).
// Non-IPv4 nodes are skipped.
func EncodeNodes(nodes []NodeInfo) string {
	b := make([]byte, 0, 26*len(nodes))
	for _, n := range nodes {
		a := n.Addr.Addr().Unmap()
		if !a.Is4() {
			continue
		}
		ip := a.As4()
		b = append(b, n.ID[:]...)
		b = append(b, ip[:]...)
		b = binary.BigEndian.AppendUint16(b, n.Addr.Port())
	}
	return string(b)
}

// DecodeNodes unpacks compact node info. Entries with port 0 are dropped.
func DecodeNodes(s string) ([]NodeInfo, error) {
	if len(s)%26 != 0 {
		return nil, ErrCompact
	}
	out := make([]NodeInfo, 0, len(s)/26)
	for i := 0; i < len(s); i += 26 {
		port := uint16(s[i+24])<<8 | uint16(s[i+25])
		if port == 0 {
			continue
		}
		var n NodeInfo
		copy(n.ID[:], s[i:i+20])
		n.Addr = netip.AddrPortFrom(netip.AddrFrom4([4]byte{s[i+20], s[i+21], s[i+22], s[i+23]}), port)
		out = append(out, n)
	}
	return out, nil
}

// EncodePeer packs an IPv4 peer into 6-byte compact peer info. ok is false
// for non-IPv4 addresses, which have no 6-byte form.
func EncodePeer(p netip.AddrPort) (s string, ok bool) {
	a := p.Addr().Unmap()
	if !a.Is4() {
		return "", false
	}
	ip := a.As4()
	b := append(ip[:], 0, 0)
	binary.BigEndian.PutUint16(b[4:], p.Port())
	return string(b), true
}

// DecodePeers unpacks a get_peers "values" list, skipping malformed entries.
func DecodePeers(values []any) []netip.AddrPort {
	var out []netip.AddrPort
	for _, v := range values {
		s, ok := v.(string)
		if !ok || len(s) != 6 {
			continue
		}
		port := uint16(s[4])<<8 | uint16(s[5])
		if port == 0 {
			continue
		}
		out = append(out, netip.AddrPortFrom(netip.AddrFrom4([4]byte{s[0], s[1], s[2], s[3]}), port))
	}
	return out
}
