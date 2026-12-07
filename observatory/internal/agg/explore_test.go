package agg

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/netip"
	"testing"
	"time"
	"unsafe"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep42"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/geo"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
	"github.com/amanverasia/dht-tracker/observatory/internal/wire"
)

// The node table holds millions of entries: packing the slice into the
// existing padding keeps a node at 32 bytes.
func TestNodeStateStaysCompact(t *testing.T) {
	if sz := unsafe.Sizeof(nodeState{}); sz != 32 {
		t.Fatalf("nodeState is %d bytes, want 32", sz)
	}
}

func TestKeyspaceCountsAliveNodesPerSlice(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, nil, nil)
	for i := 0; i < 3; i++ {
		respond(a, idWithPrefix(0x80, byte(i)), "", now)
	}
	respond(a, idWithPrefix(0x00, 1), "", now)
	respond(a, idWithPrefix(0x40, 1), "", now.Add(-time.Hour)) // not alive
	a.countAlive(now)
	var ks wire.Keyspace
	if err := json.Unmarshal(a.KeyspaceJSON(), &ks); err != nil {
		t.Fatal(err)
	}
	if len(ks.Nodes) != Slices || ks.Nodes[180] != 3 || ks.Nodes[0] != 1 || ks.Nodes[90] != 0 {
		t.Fatalf("keyspace = slice0 %d slice90 %d slice180 %d (len %d)", ks.Nodes[0], ks.Nodes[90], ks.Nodes[180], len(ks.Nodes))
	}
	var sum int
	for _, n := range ks.Nodes {
		sum += n
	}
	if sum != 4 {
		t.Fatalf("total %d, want 4 alive", sum)
	}
}

// Slices are not saved to disk; a restored node regains its slice when it is
// next seen, so counts refill within the alive window.
func TestRestoredNodesRegainTheirSlice(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, nil, nil)
	id := idWithPrefix(0x80, 0)
	respond(a, id, "", now)
	var buf bytes.Buffer
	if err := a.SaveNodes(&buf); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(buf.Bytes(), id[:]) {
		t.Fatal("the node snapshot holds a raw node ID")
	}
	b := New(DefaultConfig(), nil, fakeGeo{}, nil, nil, nil)
	if err := b.LoadNodes(&buf, now); err != nil {
		t.Fatal(err)
	}
	b.countAlive(now)
	var ks wire.Keyspace
	json.Unmarshal(b.KeyspaceJSON(), &ks)
	if ks.Nodes[180] != 0 {
		t.Fatal("a restored node was placed without being seen again")
	}
	respond(b, id, "", now.Add(time.Second))
	b.countAlive(now.Add(time.Second))
	json.Unmarshal(b.KeyspaceJSON(), &ks)
	if ks.Nodes[180] != 1 {
		t.Fatal("a re-seen node did not regain its slice")
	}
}

type multiGeo struct{ n int }

func (g *multiGeo) Lookup(netip.Addr) geo.Info {
	g.n++
	switch {
	case g.n <= 12:
		return geo.Info{CountryISO: "DE", Country: "Germany", ASN: 24940, ASOrg: "Hetzner Online GmbH"}
	case g.n <= 18:
		return geo.Info{CountryISO: "FI", Country: "Finland", ASN: 24940, ASOrg: "Hetzner Online GmbH"}
	case g.n <= 21:
		return geo.Info{CountryISO: "NL", Country: "Netherlands", ASN: 1136, ASOrg: "KPN B.V."}
	}
	return geo.Info{CountryISO: "US", Country: "United States"} // no network
}

func TestASNsHoldAggregatesOnly(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := New(DefaultConfig(), nil, &multiGeo{}, nil, nil, nil)
	for i := 0; i < 24; i++ {
		client := "LT\x02\x00"
		if i%3 == 0 {
			client = "UT\x03\x05"
		}
		respond(a, idWithPrefix(byte(i*10), byte(i)), client, now)
	}
	a.networkSnapshot(now)
	var out wire.ASNs
	if err := json.Unmarshal(a.ASNsJSON(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.ASNs) != 2 || out.Total != 21 {
		t.Fatalf("asns = %+v total %d", out.ASNs, out.Total)
	}
	het := out.ASNs[0]
	if het.Key != "AS24940" || het.Count != 18 || !het.Hosting {
		t.Fatalf("hetzner = %+v", het)
	}
	if len(het.Countries) != 2 || het.Countries[0].Key != "DE" || het.Countries[0].Count != 12 || het.Countries[1].Key != "FI" {
		t.Fatalf("countries = %+v", het.Countries)
	}
	var clients int64
	for _, c := range het.Clients {
		clients += c.Count
	}
	if len(het.Clients) == 0 || clients != 18 {
		t.Fatalf("client mix = %+v (sum %d, want 18)", het.Clients, clients)
	}
	// KPN has only 3 nodes: below the floor its breakdown rows are left out,
	// so a tiny row can never single out one machine.
	kpn := out.ASNs[1]
	if kpn.Key != "AS1136" || kpn.Count != 3 || len(kpn.Countries) != 0 || len(kpn.Clients) != 0 {
		t.Fatalf("kpn = %+v", kpn)
	}
	// And a snapshot with nothing to count still serves valid, empty JSON.
	empty := New(DefaultConfig(), nil, fakeGeo{}, nil, nil, nil)
	var none wire.ASNs
	if err := json.Unmarshal(empty.ASNsJSON(), &none); err != nil || none.ASNs == nil {
		t.Fatalf("empty = %s", empty.ASNsJSON())
	}
	_ = context.Background
	_ = krpc.RandomID
}

type countryGeo struct{ n int }

func (g *countryGeo) Lookup(netip.Addr) geo.Info {
	g.n++
	if g.n <= 8 {
		return geo.Info{CountryISO: "DE", Country: "Germany", City: "Falkenstein", Lat: 50.47, Lon: 12.37, ASN: 24940, ASOrg: "Hetzner Online GmbH"}
	}
	if g.n <= 14 {
		return geo.Info{CountryISO: "JP", Country: "Japan", City: "Tokyo", Lat: 35.68, Lon: 139.69, ASN: 2516, ASOrg: "KDDI CORPORATION"}
	}
	return geo.Info{CountryISO: "NL", Country: "Netherlands", City: "Amsterdam", Lat: 52.37, Lon: 4.89, ASN: 1136, ASOrg: "KPN B.V."}
}

func TestCountriesEcosystemReferralsAndScripts(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cfg := DefaultConfig()
	cfg.OwnID = idWithPrefix(0x00, 0)
	cfg.HasOwnID = true
	a := New(cfg, nil, &countryGeo{}, nil, nil, nil)

	refID := idWithPrefix(0x10, 1)
	addrDE := netip.MustParseAddrPort("203.0.113.10:6881")
	validID, _ := bep42.Generate(addrDE.Addr(), rand.Reader)
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: refID, Addr: addrDE, Client: "LT\x02\x00", Latency: 40 * time.Millisecond})
	var knownDE krpc.ID
	for i := 0; i < 7; i++ {
		id := idWithPrefix(0x80, byte(i))
		if i == 0 {
			id = validID
		}
		if i == 1 {
			knownDE = id
		}
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: id, Addr: addrDE, Client: "LT\x02\x00", BEP51: true, Latency: 30 * time.Millisecond, HasReferrer: true, Referrer: refID})
	}
	for i := 0; i < 6; i++ {
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: idWithPrefix(0x80, byte(20+i)), Addr: netip.MustParseAddrPort("203.0.113.20:6881"), Client: "UT\x03\x05", Latency: 80 * time.Millisecond, HasReferrer: true, Referrer: refID})
	}
	// NL has only 3 nodes: omitted under 5-node privacy floor.
	var knownNL krpc.ID
	for i := 0; i < 3; i++ {
		id := idWithPrefix(0x20, byte(i))
		if i == 0 {
			knownNL = id
		}
		a.Apply(events.Event{Kind: events.ResponseReceived, At: now, NodeID: id, Addr: netip.MustParseAddrPort("203.0.113.30:6881"), Client: "DE\x01\x00", Latency: 50 * time.Millisecond})
	}
	a.countAlive(now)
	var ks wire.Keyspace
	if err := json.Unmarshal(a.KeyspaceJSON(), &ks); err != nil || ks.Total != 17 || ks.SkewScore == 0 || len(ks.HotSlices) == 0 {
		t.Fatalf("keyspace = %+v, err = %v", ks, err)
	}
	if len(ks.Anomalies) == 0 || ks.Weather == "" {
		t.Fatalf("expected anomalies and weather string in keyspace = %+v", ks)
	}
	frames := a.WireFrames("", 10)
	if len(frames) == 0 {
		t.Fatal("expected recorded anonymised wire frames")
	}
	for _, f := range frames {
		if f.Prefix == "" || f.Bencode == "" {
			t.Fatalf("incomplete wire frame = %+v", f)
		}
		if f.Slice%angleWidth != 0 {
			t.Fatalf("wire slice %d not quantized to %d degrees", f.Slice, angleWidth)
		}
		if len(f.Prefix) != 6 || f.Prefix[:2] != "0x" || f.Prefix[3:] != "..." {
			t.Fatalf("wire prefix %q not quantized to 4 bits", f.Prefix)
		}
		if f.RTTMs > 0 && f.RTTMs%10 != 0 {
			t.Fatalf("wire rtt %d not bucketed to 10ms", f.RTTMs)
		}
	}
	// After countAlive builds the >=5 country floor, NL (<5 nodes) stays hidden
	// while an already-placed DE node (>=5) shows its country.
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now.Add(time.Second), NodeID: knownNL, Addr: netip.MustParseAddrPort("203.0.113.30:6881"), Client: "DE\x01\x00", Latency: 47 * time.Millisecond})
	a.Apply(events.Event{Kind: events.ResponseReceived, At: now.Add(2 * time.Second), NodeID: knownDE, Addr: netip.MustParseAddrPort("203.0.113.10:6881"), Client: "LT\x02\x00", Latency: 12 * time.Millisecond})
	afterFloor := a.WireFrames("", 2)
	if len(afterFloor) < 2 || afterFloor[0].Country != "DE" || afterFloor[1].Country != "" {
		t.Fatalf("wire country floor violated: %+v", afterFloor)
	}
	ch, unsub := a.SubscribeWire()
	defer unsub()
	a.CloseWire()
	if _, ok := <-ch; ok {
		t.Fatal("CloseWire did not close subscriber channel")
	}
	a.networkSnapshot(now)

	var co wire.Countries
	if err := json.Unmarshal(a.CountriesJSON(), &co); err != nil {
		t.Fatal(err)
	}
	if len(co.Countries) != 2 || co.Countries[0].Key != "DE" || co.Countries[0].Hosting != 8 || co.Countries[1].Key != "JP" {
		t.Fatalf("countries = %+v", co.Countries)
	}
	var eco wire.Ecosystem
	if err := json.Unmarshal(a.EcosystemJSON(), &eco); err != nil {
		t.Fatal(err)
	}
	if len(eco.Clients) < 2 || len(eco.Compliance) != 2 || len(eco.PrefixLatency) == 0 {
		t.Fatalf("ecosystem = %+v", eco)
	}
	var ref wire.Referrals
	if err := json.Unmarshal(a.ReferralsJSON(), &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Flows) != 2 || len(ref.Nodes) != 2 || len(ref.Hosting) == 0 {
		t.Fatalf("referrals = %+v", ref)
	}

	scripts := ScriptCounts([]store.NameRow{
		{Name: "Ubuntu ISO"}, {Name: "Debian"}, {Name: "Кино"}, {Name: "東京"},
	})
	if len(scripts) != 3 || scripts[0].Key != "Latin" || scripts[0].Count != 2 {
		t.Fatalf("scripts = %+v", scripts)
	}
}
