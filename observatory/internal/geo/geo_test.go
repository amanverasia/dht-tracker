package geo

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

func writeDB(t *testing.T, path, typ string, recs map[string]mmdbtype.Map) {
	t.Helper()
	w, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: typ, IncludeReservedNetworks: true})
	if err != nil {
		t.Fatal(err)
	}
	for cidr, rec := range recs {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Insert(n, rec); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := w.WriteTo(f); err != nil {
		t.Fatal(err)
	}
}

func fixtures(t *testing.T, dir, month, city string) {
	writeDB(t, filepath.Join(dir, "dbip-city-lite-"+month+".mmdb"), "DBIP-City-Lite", map[string]mmdbtype.Map{
		"5.9.0.0/16": {
			"country":  mmdbtype.Map{"iso_code": mmdbtype.String("DE"), "names": mmdbtype.Map{"en": mmdbtype.String("Germany")}},
			"city":     mmdbtype.Map{"names": mmdbtype.Map{"en": mmdbtype.String(city)}},
			"location": mmdbtype.Map{"latitude": mmdbtype.Float64(50.47), "longitude": mmdbtype.Float64(12.37)},
		},
	})
	writeDB(t, filepath.Join(dir, "dbip-asn-lite-"+month+".mmdb"), "DBIP-ASN-Lite", map[string]mmdbtype.Map{
		"5.9.0.0/16": {"autonomous_system_number": mmdbtype.Uint32(24940), "autonomous_system_organization": mmdbtype.String("Hetzner Online GmbH")},
	})
}

func TestLookup(t *testing.T) {
	dir := t.TempDir()
	fixtures(t, dir, "2026-10", "Falkenstein")
	l, err := OpenLive(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := l.Lookup(netip.MustParseAddr("5.9.1.2"))
	want := Info{CountryISO: "DE", Country: "Germany", City: "Falkenstein", Lat: 50.47, Lon: 12.37, ASN: 24940, ASOrg: "Hetzner Online GmbH"}
	if got != want {
		t.Fatalf("got %+v", got)
	}
	if mapped := l.Lookup(netip.MustParseAddr("::ffff:5.9.1.2")); mapped != want {
		t.Fatalf("mapped lookup = %+v", mapped)
	}
	if miss := l.Lookup(netip.MustParseAddr("8.8.8.8")); miss != (Info{}) {
		t.Fatalf("miss = %+v", miss)
	}
}

func TestRefreshPicksNewestMonth(t *testing.T) {
	dir := t.TempDir()
	fixtures(t, dir, "2026-10", "Falkenstein")
	l, err := OpenLive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := l.Refresh(); err != nil || changed {
		t.Fatalf("refresh without new files: changed=%v err=%v", changed, err)
	}
	fixtures(t, dir, "2026-11", "Nuremberg")
	if changed, err := l.Refresh(); err != nil || !changed {
		t.Fatalf("refresh with new files: changed=%v err=%v", changed, err)
	}
	if city := l.Lookup(netip.MustParseAddr("5.9.1.2")).City; city != "Nuremberg" {
		t.Fatalf("city = %q after refresh", city)
	}
}

func TestNewLiveFindsDatabasesThatAppearLater(t *testing.T) {
	dir := t.TempDir()
	l := NewLive(dir)
	ip := netip.MustParseAddr("5.9.1.2")
	if got := l.Lookup(ip); got != (Info{}) {
		t.Fatalf("lookup before any database = %+v", got)
	}
	if changed, err := l.Refresh(); err == nil || changed {
		t.Fatalf("refresh with no databases: changed=%v err=%v", changed, err)
	}
	fixtures(t, dir, "2026-10", "Falkenstein")
	if changed, err := l.Refresh(); err != nil || !changed {
		t.Fatalf("refresh after download: changed=%v err=%v", changed, err)
	}
	if city := l.Lookup(ip).City; city != "Falkenstein" {
		t.Fatalf("city = %q after the databases appeared", city)
	}
}

func TestOpenLiveMissingDir(t *testing.T) {
	if _, err := OpenLive(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("expected error for missing databases")
	}
}

func TestIsHosting(t *testing.T) {
	for org, want := range map[string]bool{
		"Hetzner Online GmbH": true, "Amazon.com, Inc.": true, "OVH SAS": true, "DigitalOcean, LLC": true,
		"Deutsche Telekom AG": false, "Comcast Cable Communications, LLC": false, "": false,
	} {
		if got := IsHosting(org); got != want {
			t.Errorf("IsHosting(%q) = %v", org, got)
		}
	}
}
