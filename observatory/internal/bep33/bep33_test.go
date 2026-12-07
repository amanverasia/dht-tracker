package bep33

import (
	"encoding/hex"
	"math"
	"net/netip"
	"strings"
	"testing"
)

// From BEP 33: 192.0.2.0–192.0.2.255 and 2001:DB8::–2001:DB8::3E7 (inclusive).
const vectorHex = "F6C3F5EAA07FFD91BDE89F777F26FB2BFF37BDB8FB2BBAA2FD3DDDE7BACFFF75EE7CCBAE" +
	"FE5EEDB1FBFAFF67F6ABFF5E43DDBCA3FD9B9FFDF4FFD3E9DFF12D1BDF59DB53DBE9FA5B" +
	"7FF3B8FDFCDE1AFB8BEDD7BE2F3EE71EBBBFE93BCDEEFE148246C2BC5DBFF7E7EFDCF24F" +
	"D8DC7ADFFD8FFFDFDDFFF7A4BBEEDF5CB95CE81FC7FCFF1FF4FFFFDFE5F7FDCBB7FD79B3" +
	"FA1FC77BFE07FFF905B7B7FFC7FEFEFFE0B8370BB0CD3F5B7F2BD93FEB4386CFDD6F7FD5" +
	"BFAF2E9EBFFFFEECD67ADBF7C67F17EFD5D75EBA6FFEBA7FFF47A91EB1BFBB53E8ABFB57" +
	"62ABE8FF237279BFEFBFEEF5FFC5FEBFDFE5ADFFADFEE1FB737FFFFBFD9F6AEFFEEE76B6" +
	"FD8F72EF"

func TestBEP33Vector(t *testing.T) {
	var b Bloom
	for i := 0; i <= 255; i++ {
		b.Insert(netip.AddrFrom4([4]byte{192, 0, 2, byte(i)}))
	}
	base := netip.MustParseAddr("2001:db8::").As16()
	for i := 0; i <= 0x3e7; i++ {
		a := base
		a[14], a[15] = byte(i>>8), byte(i)
		b.Insert(netip.AddrFrom16(a))
	}
	if got := strings.ToUpper(hex.EncodeToString(b[:])); got != vectorHex {
		t.Fatalf("filter mismatch:\n got %s\nwant %s", got, vectorHex)
	}
	if est := b.Estimate(); math.Abs(est-1224.9308) > 0.001 {
		t.Fatalf("estimate = %v, want 1224.9308", est)
	}
}

func TestSmallCountsAndUnion(t *testing.T) {
	var empty Bloom
	if int(empty.Estimate()) != 0 {
		t.Fatalf("empty estimate = %v", empty.Estimate())
	}
	var a, b Bloom
	a.Insert(netip.MustParseAddr("10.0.0.1"))
	a.Insert(netip.MustParseAddr("10.0.0.2"))
	b.Insert(netip.MustParseAddr("10.0.0.3"))
	b.Insert(netip.MustParseAddr("::ffff:10.0.0.2")) // mapped form counts as the IPv4 address
	a.Union(&b)
	if got := int(a.Estimate()); got != 3 {
		t.Fatalf("union estimate = %d, want 3", got)
	}
}

func TestFromString(t *testing.T) {
	if _, ok := FromString("short"); ok {
		t.Fatal("short filter accepted")
	}
	if _, ok := FromString(strings.Repeat("\xff", 256)); !ok {
		t.Fatal("256-byte filter rejected")
	}
}

// A saturated filter (all bits set) must give a finite, capped estimate.
func TestSaturatedFilterIsCapped(t *testing.T) {
	var b Bloom
	for i := range b {
		b[i] = 0xff
	}
	est := b.Estimate()
	if math.IsInf(est, 0) || math.IsNaN(est) || est > MaxEstimate {
		t.Fatalf("saturated estimate = %v, want finite and <= %v", est, MaxEstimate)
	}
}
