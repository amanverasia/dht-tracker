package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	cfg, err := Load("")
	if err != nil || cfg != Defaults() {
		t.Fatalf("empty path: %+v %v", cfg, err)
	}
	p := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(p, []byte("port = 7000\npublic_ip = \"203.0.113.10\"\n"), 0o644)
	cfg, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 7000 || cfg.PublicIP != "203.0.113.10" || cfg.PacketsPerSecond != Defaults().PacketsPerSecond {
		t.Fatalf("cfg = %+v", cfg)
	}
	os.WriteFile(p, []byte("port = \"nope\""), 0o644)
	if _, err := Load(p); err == nil {
		t.Fatal("bad toml accepted")
	}
}

func TestLoadRejectsNonPositiveSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.toml")
	for _, body := range []string{
		"crawl_workers = 0", "crawl_workers = -1", "fetch_concurrency = 0", "packets_per_second = 0",
		"packets_per_second = -5", "port = 0", "port = 70000", "data_dir = \"\"",
		"min_sightings = 0", "min_sightings = -1",
	} {
		os.WriteFile(p, []byte(body+"\n"), 0o644)
		if _, err := Load(p); err == nil {
			t.Errorf("%q accepted", body)
		}
	}
	if err := Defaults().Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
}

// Keys from older configs that are no longer used must still load.
func TestLoadIgnoresRetiredKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(p, []byte("log_every_seconds = 30\n"), 0o644)
	if cfg, err := Load(p); err != nil || cfg != Defaults() {
		t.Fatalf("retired key: %+v %v", cfg, err)
	}
}

func TestFetchDefaults(t *testing.T) {
	d := Defaults()
	if d.FetchConcurrency != 800 || d.MinSightings != 2 {
		t.Fatalf("fetch_concurrency = %d, min_sightings = %d; want 800, 2", d.FetchConcurrency, d.MinSightings)
	}
	p := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(p, []byte("min_sightings = 1\n"), 0o644)
	cfg, err := Load(p)
	if err != nil || cfg.MinSightings != 1 {
		t.Fatalf("min_sightings override: %+v %v", cfg, err)
	}
}

func TestServingDefaultsAndValidation(t *testing.T) {
	d := Defaults()
	if d.APIPerMinute != 120 {
		t.Fatalf("api_per_minute default = %d, want 120", d.APIPerMinute)
	}
	if d.HTTPAddr != "127.0.0.1:8090" || d.GeoIPDir != "data/geoip" || d.WSMax != 500 || d.SearchPerMinute != 30 {
		t.Fatalf("serving defaults = %q %q %d %d", d.HTTPAddr, d.GeoIPDir, d.WSMax, d.SearchPerMinute)
	}
	p := filepath.Join(t.TempDir(), "c.toml")
	for _, body := range []string{
		"ws_max = 0", "ws_max = -1", "search_per_minute = 0", "search_per_minute = -3",
		"api_per_minute = 0", "api_per_minute = -1",
		"http_addr = \"\"", "geoip_dir = \"\"",
	} {
		os.WriteFile(p, []byte(body+"\n"), 0o644)
		if _, err := Load(p); err == nil {
			t.Errorf("%q accepted", body)
		}
	}
	os.WriteFile(p, []byte("http_addr = \"127.0.0.1:9000\"\nws_max = 10\n"), 0o644)
	cfg, err := Load(p)
	if err != nil || cfg.HTTPAddr != "127.0.0.1:9000" || cfg.WSMax != 10 || cfg.SearchPerMinute != 30 {
		t.Fatalf("override: %+v %v", cfg, err)
	}
}

func TestInboundDefaultsAndValidation(t *testing.T) {
	if d := Defaults(); d.InboundPerSecond != 5000 {
		t.Fatalf("inbound_per_second = %d, want 5000", d.InboundPerSecond)
	}
	p := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(p, []byte("inbound_per_second = 0\n"), 0o644)
	if _, err := Load(p); err == nil {
		t.Error("inbound_per_second = 0 accepted")
	}
	os.WriteFile(p, []byte("inbound_per_second = 800\n"), 0o644)
	if cfg, err := Load(p); err != nil || cfg.InboundPerSecond != 800 {
		t.Fatalf("inbound_per_second override: %+v %v", cfg, err)
	}
}

func TestMinSightingsCapped(t *testing.T) {
	c := Defaults()
	c.MinSightings = 5
	if err := c.Validate(); err == nil {
		t.Fatal("min_sightings above 4 accepted")
	}
	c.MinSightings = 4
	if err := c.Validate(); err != nil {
		t.Fatalf("min_sightings 4 rejected: %v", err)
	}
}

// Without GOMEMLIMIT the GC lets the heap reach about twice the live size,
// which can hit MemoryMax (#16).
func TestServiceSetsGOMEMLIMIT(t *testing.T) {
	b, err := os.ReadFile("../../deploy/start-observatory.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "--setenv=GOMEMLIMIT=") {
		t.Fatal("deploy/start-observatory.sh does not set GOMEMLIMIT")
	}
}

func TestMetadataBudgetConfig(t *testing.T) {
	c := Defaults()
	if c.MetadataBudgetMB <= 0 {
		t.Fatalf("default metadata_budget_mb = %d", c.MetadataBudgetMB)
	}
	// The budget must fit at least one maximum-size info dict.
	c.MetadataBudgetMB = 3
	if err := c.Validate(); err == nil {
		t.Fatal("metadata_budget_mb below the 4 MiB metadata cap accepted")
	}
	p := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(p, []byte("metadata_budget_mb = 256\n"), 0o644)
	if c, err := Load(p); err != nil || c.MetadataBudgetMB != 256 {
		t.Fatalf("load: %+v %v", c, err)
	}
}
