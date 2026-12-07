// Package geo looks up country, city and network for an IP using the DB-IP
// Lite databases ("IP geolocation by DB-IP", CC BY 4.0).
package geo

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

type Info struct {
	CountryISO string
	Country    string
	City       string
	Lat, Lon   float64
	ASN        uint32
	ASOrg      string
}

type cityRec struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Country struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
	Location struct {
		Latitude  float64 `maxminddb:"latitude"`
		Longitude float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

type asnRec struct {
	ASN uint32 `maxminddb:"autonomous_system_number"`
	Org string `maxminddb:"autonomous_system_organization"`
}

type DB struct {
	city, asn *maxminddb.Reader
}

func Open(cityPath, asnPath string) (*DB, error) {
	c, err := maxminddb.Open(cityPath)
	if err != nil {
		return nil, err
	}
	a, err := maxminddb.Open(asnPath)
	if err != nil {
		c.Close()
		return nil, err
	}
	return &DB{city: c, asn: a}, nil
}

func (d *DB) Close() error {
	d.asn.Close()
	return d.city.Close()
}

func (d *DB) Lookup(ip netip.Addr) Info {
	ip = ip.Unmap()
	var info Info
	var c cityRec
	if err := d.city.Lookup(ip).Decode(&c); err == nil {
		info.CountryISO = c.Country.ISOCode
		info.Country = c.Country.Names["en"]
		info.City = c.City.Names["en"]
		info.Lat, info.Lon = c.Location.Latitude, c.Location.Longitude
	}
	var a asnRec
	if err := d.asn.Lookup(ip).Decode(&a); err == nil {
		info.ASN, info.ASOrg = a.ASN, a.Org
	}
	return info
}

func newest(dir, prefix string) (string, error) {
	m, _ := filepath.Glob(filepath.Join(dir, prefix+"*.mmdb"))
	if len(m) == 0 {
		return "", fmt.Errorf("geo: no %s*.mmdb in %s", prefix, dir)
	}
	sort.Strings(m) // names embed YYYY-MM, so lexical order is chronological
	return m[len(m)-1], nil
}

// Live serves lookups from the newest databases in a directory and can swap
// to newer ones without a restart.
type Live struct {
	dir string
	cur atomic.Pointer[DB]
	mu  sync.Mutex
	key string
}

// NewLive returns a Live with no databases loaded yet: lookups find nothing
// until a Refresh succeeds, so a process that starts before the first
// download can pick the files up later without a restart.
func NewLive(dir string) *Live { return &Live{dir: dir} }

func OpenLive(dir string) (*Live, error) {
	l := NewLive(dir)
	if _, err := l.Refresh(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Live) Lookup(ip netip.Addr) Info {
	if d := l.cur.Load(); d != nil {
		return d.Lookup(ip)
	}
	return Info{}
}

// Refresh opens newer databases if present. The previous DB is closed after a
// minute so in-flight lookups finish first.
func (l *Live) Refresh() (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cityPath, err := newest(l.dir, "dbip-city-lite-")
	if err != nil {
		return false, err
	}
	asnPath, err := newest(l.dir, "dbip-asn-lite-")
	if err != nil {
		return false, err
	}
	key := cityPath + "|" + asnPath
	if key == l.key {
		return false, nil
	}
	d, err := Open(cityPath, asnPath)
	if err != nil {
		return false, err
	}
	if old := l.cur.Swap(d); old != nil {
		time.AfterFunc(time.Minute, func() { old.Close() })
	}
	l.key = key
	return true, nil
}

var hostingWords = []string{
	"amazon", "google", "microsoft", "azure", "hetzner", "ovh", "digitalocean", "linode", "akamai",
	"oracle", "alibaba", "tencent", "contabo", "vultr", "choopa", "leaseweb", "m247", "datacamp",
	"cloudflare", "scaleway", "hostinger", "online s.a.s", "ionos", "hosting", "datacenter",
	"data center", "server", "cloud", "colocation", "vps",
}

// IsHosting guesses whether an AS belongs to a hosting or cloud provider.
func IsHosting(asOrg string) bool {
	o := strings.ToLower(asOrg)
	if o == "" {
		return false
	}
	for _, w := range hostingWords {
		if strings.Contains(o, w) {
			return true
		}
	}
	return false
}
