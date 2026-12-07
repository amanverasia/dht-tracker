package bep42

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"net/netip"
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

// Test vectors from BEP 42: IP, rand (last byte), expected first 3 ID bytes.
// Only the top 21 bits of the prefix are fixed by the IP.
var vectors = []struct {
	ip     string
	r      byte
	prefix string
}{
	{"124.31.75.21", 1, "5fbfbf"},
	{"21.75.31.124", 86, "5a3ce9"},
	{"65.23.51.170", 22, "a5d432"},
	{"84.124.73.14", 65, "1b0321"},
	{"43.213.53.83", 90, "e56f6c"},
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		ip := netip.MustParseAddr(v.ip)
		id := withR(ip, krpc.ID{}, v.r)
		want, _ := hex.DecodeString(v.prefix)
		if id[0] != want[0] || id[1] != want[1] || id[2]&0xf8 != want[2]&0xf8 {
			t.Errorf("%s r=%d: prefix %x, want %s", v.ip, v.r, id[:3], v.prefix)
		}
		if id[19] != v.r {
			t.Errorf("%s: last byte %d, want %d", v.ip, id[19], v.r)
		}
		if !Valid(ip, id) {
			t.Errorf("%s: Valid = false for generated id", v.ip)
		}
		id[0] ^= 0xff
		if Valid(ip, id) {
			t.Errorf("%s: Valid = true for corrupted id", v.ip)
		}
	}
}

func TestGenerateIsValidAndRandom(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.10")
	a, err := Generate(ip, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Generate(ip, rand.Reader)
	if !Valid(ip, a) || !Valid(ip, b) {
		t.Fatal("generated id not valid")
	}
	if bytes.Equal(a[3:19], b[3:19]) {
		t.Fatal("random part repeated")
	}
	if _, err := Generate(netip.MustParseAddr("::1"), rand.Reader); err == nil {
		t.Fatal("IPv6 accepted")
	}
}

func TestExempt(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.5.5", "169.254.1.1"} {
		if !Exempt(netip.MustParseAddr(s)) || !Valid(netip.MustParseAddr(s), krpc.RandomID()) {
			t.Errorf("%s should be exempt", s)
		}
	}
	if Exempt(netip.MustParseAddr("8.8.8.8")) {
		t.Error("8.8.8.8 must not be exempt")
	}
}
