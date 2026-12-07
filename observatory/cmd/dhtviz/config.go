package main

import (
	"fmt"

	"github.com/BurntSushi/toml"

	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/pipeline"
)

type Config struct {
	DataDir          string `toml:"data_dir"`
	Port             int    `toml:"port"`
	PublicIP         string `toml:"public_ip"`
	PacketsPerSecond int    `toml:"packets_per_second"`
	CrawlWorkers     int    `toml:"crawl_workers"`
	FetchConcurrency int    `toml:"fetch_concurrency"`
	MinSightings     int    `toml:"min_sightings"`
	HTTPAddr         string `toml:"http_addr"`
	GeoIPDir         string `toml:"geoip_dir"`
	WSMax            int    `toml:"ws_max"`
	SearchPerMinute  int    `toml:"search_per_minute"`
	APIPerMinute     int    `toml:"api_per_minute"`
	InboundPerSecond int    `toml:"inbound_per_second"` // cap on inbound KRPC queries handled, all sources together
	MetadataBudgetMB int    `toml:"metadata_budget_mb"` // cap on metadata piece buffers held across all fetches
	PublicURL        string `toml:"public_url"`         // the site's origin, for links inside feeds
	// The Cloudflare Access application guarding /admin (both public IDs);
	// unset leaves every admin route off.
	AdminAccessTeam string `toml:"admin_access_team"` // e.g. "example.cloudflareaccess.com"
	AdminAccessAUD  string `toml:"admin_access_aud"`  // the application's audience tag
}

func Defaults() Config {
	return Config{
		DataDir:          "data",
		Port:             6900,
		PacketsPerSecond: 1000,
		CrawlWorkers:     256,
		FetchConcurrency: 800,
		MinSightings:     2,
		HTTPAddr:         "127.0.0.1:8090",
		GeoIPDir:         "data/geoip",
		WSMax:            500,
		SearchPerMinute:  30,
		APIPerMinute:     120,
		InboundPerSecond: 5000,
		MetadataBudgetMB: 512,
		PublicURL:        "https://dht-tracker.esdy.cc",
	}
}

// Load reads a TOML config over the defaults. An empty path means defaults.
func Load(path string) (Config, error) {
	cfg := Defaults()
	if path == "" {
		return cfg, nil
	}
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}

// Validate rejects settings that would crash or silently stall the crawler.
func (c Config) Validate() error {
	if c.DataDir == "" {
		return fmt.Errorf("config: data_dir must not be empty")
	}
	if c.HTTPAddr == "" {
		return fmt.Errorf("config: http_addr must not be empty")
	}
	if c.GeoIPDir == "" {
		return fmt.Errorf("config: geoip_dir must not be empty")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("config: port %d out of range 1-65535", c.Port)
	}
	for _, f := range []struct {
		name string
		v    int
	}{
		{"packets_per_second", c.PacketsPerSecond},
		{"crawl_workers", c.CrawlWorkers},
		{"fetch_concurrency", c.FetchConcurrency},
		{"min_sightings", c.MinSightings},
		{"ws_max", c.WSMax},
		{"search_per_minute", c.SearchPerMinute},
		{"api_per_minute", c.APIPerMinute},
		{"inbound_per_second", c.InboundPerSecond},
	} {
		if f.v <= 0 {
			return fmt.Errorf("config: %s must be positive, got %d", f.name, f.v)
		}
	}
	if c.MetadataBudgetMB < metadata.MaxMetadataSize>>20 {
		return fmt.Errorf("config: metadata_budget_mb must be at least %d, got %d", metadata.MaxMetadataSize>>20, c.MetadataBudgetMB)
	}
	if c.MinSightings > pipeline.MaxMinSightings {
		return fmt.Errorf("config: min_sightings must be at most %d, got %d", pipeline.MaxMinSightings, c.MinSightings)
	}
	return nil
}
