package main

import (
	"net/netip"
	"path/filepath"
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep42"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func TestIdentityPersistsAndFollowsIP(t *testing.T) {
	p := filepath.Join(t.TempDir(), "node_id")
	ip := netip.MustParseAddr("203.0.113.10")
	a, err := LoadIdentity(p, ip)
	if err != nil || !bep42.Valid(ip, a) {
		t.Fatalf("a = %v err = %v", a, err)
	}
	b, _ := LoadIdentity(p, ip)
	if a != b {
		t.Fatal("identity not persisted")
	}
	other := netip.MustParseAddr("8.8.8.8")
	c, _ := LoadIdentity(p, other)
	if c == a || !bep42.Valid(other, c) {
		t.Fatal("identity not regenerated for a new public IP")
	}
	d, _ := LoadIdentity(filepath.Join(t.TempDir(), "node_id"), netip.Addr{})
	if d == (krpc.ID{}) {
		t.Fatal("no identity without public IP")
	}
}
