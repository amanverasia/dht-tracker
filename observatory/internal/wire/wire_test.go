package wire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/denylist"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

func TestMask(t *testing.T) {
	if n, m := Mask("adult", "explicit title"); n != MaskedName || !m {
		t.Fatalf("adult not masked: %q %v", n, m)
	}
	if n, m := Mask("video", "Some Movie"); n != "Some Movie" || m {
		t.Fatalf("video masked: %q %v", n, m)
	}
}

func TestFromTorrent(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "Some Movie", Size: 10, FileCount: 1, Category: "video",
		FirstSeen: now, LastSeen: now, Files: []metadata.File{{Path: "a.mkv", Size: 10}}}
	w := FromTorrent(tr, true)
	if w.Name != "Some Movie" || w.Infohash != tr.Infohash.String() || len(w.FileList) != 1 || w.FirstSeen != now.Unix() {
		t.Fatalf("w = %+v", w)
	}
	if FromTorrent(tr, false).FileList != nil {
		t.Fatal("files included without withFiles")
	}
	tr.Category = "adult"
	w = FromTorrent(tr, true)
	if w.Name != MaskedName || !w.Masked || w.FileList != nil {
		t.Fatalf("adult torrent leaked: %+v", w)
	}
}

// Denylisted torrents are masked on every path that builds a public view,
// whatever their category.
func TestDenylistMasks(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	masked, blocked, plain := krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	denylist.Use(denylist.Static(map[krpc.ID]denylist.Action{masked: denylist.Mask, blocked: denylist.Block}))
	t.Cleanup(func() { denylist.Use(nil) })
	for _, ih := range []krpc.ID{masked, blocked} {
		tr := store.Torrent{Infohash: ih, Name: "Leaked title", Size: 10, FileCount: 1, Category: "video",
			FirstSeen: now, LastSeen: now, Files: []metadata.File{{Path: "a.mkv", Size: 10}}}
		if w := FromTorrent(tr, true); w.Name != MaskedName || !w.Masked || w.FileList != nil {
			t.Fatalf("denylisted torrent leaked: %+v", w)
		}
		if n, m := MaskFor(ih.String(), "video", "Leaked title"); n != MaskedName || !m {
			t.Fatalf("MaskFor = %q %v", n, m)
		}
	}
	if n, m := MaskFor(plain.String(), "video", "Some Movie"); n != "Some Movie" || m {
		t.Fatalf("MaskFor masked a torrent not on the list: %q %v", n, m)
	}
}

// No public type may be able to carry an address.
func TestNoAddressFields(t *testing.T) {
	for _, v := range []any{
		Frame{}, Torrent{}, Snapshot{}, Series{}, SnapshotTimes{}, History{},
		ASNs{}, Keyspace{}, SliceAnomaly{}, WireLog{}, Lookups{}, Insights{}, Leaderboards{}, NodeStatus{},
		Countries{}, Ecosystem{}, Referrals{}, Archive{},
	} {
		walk(t, reflect.TypeOf(v), map[reflect.Type]bool{})
	}
}

func walk(t *testing.T, typ reflect.Type, seen map[reflect.Type]bool) {
	switch typ.Kind() {
	case reflect.Slice, reflect.Array, reflect.Pointer:
		walk(t, typ.Elem(), seen)
		return
	case reflect.Struct:
	default:
		return
	}
	if seen[typ] {
		return
	}
	seen[typ] = true
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if p := f.Type.PkgPath(); p == "net" || p == "net/netip" {
			t.Errorf("%s.%s has address type %s", typ.Name(), f.Name, f.Type)
		}
		name := strings.ToLower(f.Name)
		for _, bad := range []string{"addr", "port"} {
			if strings.Contains(name, bad) {
				t.Errorf("%s.%s looks like an address field", typ.Name(), f.Name)
			}
		}
		if looksLikeIP(f.Name) {
			t.Errorf("%s.%s looks like an IP field", typ.Name(), f.Name)
		}
		walk(t, f.Type, seen)
	}
}

// looksLikeIP flags Go field names containing "IP" (PeerIP, IPv6, RemoteIPs)
// or starting with "ip"/"Ip" in any case.
func looksLikeIP(name string) bool {
	return strings.Contains(name, "IP") || strings.HasPrefix(strings.ToLower(name), "ip")
}

func TestLooksLikeIP(t *testing.T) {
	for _, n := range []string{"IP", "PeerIP", "IPv6", "RemoteIPs", "Ip", "ipAddr"} {
		if !looksLikeIP(n) {
			t.Errorf("%s not flagged", n)
		}
	}
	for _, n := range []string{"Ship", "Description", "Zip", "Skipped", "Tips"} {
		if looksLikeIP(n) {
			t.Errorf("%s flagged", n)
		}
	}
}

// Rows stored before names were capped are truncated when served (#39).
func TestFromTorrentCapsLegacyLengths(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: strings.Repeat("n", 1<<20), Size: 10, FileCount: 1, Category: "video",
		FirstSeen: now, LastSeen: now, Files: []metadata.File{{Path: strings.Repeat("p", 1<<20), Size: 10}}}
	w := FromTorrent(tr, true)
	if n := len([]rune(w.Name)); n > metadata.MaxNameRunes {
		t.Fatalf("served name has %d runes", n)
	}
	if n := len([]rune(w.FileList[0].Path)); n > metadata.MaxPathRunes {
		t.Fatalf("served path has %d runes", n)
	}
}

// Graph nodes go out packed: one table of AS organisations and clients per
// frame, and each node as [id, angle, country, orgIndex, clientIndex].
func TestGraphPackedRoundTrip(t *testing.T) {
	in := Graph{
		Nodes: []GraphNode{
			{ID: "0a0b0c0d", Angle: 12, Country: "DE", ASOrg: "Hetzner Online GmbH", Client: "libtorrent", Hosting: true},
			{ID: "1a1b1c1d", Angle: 300, Country: "US", ASOrg: "Hetzner Online GmbH", Client: "unknown"},
			{ID: "2a2b2c2d", Angle: 0, Country: "", ASOrg: "", Client: "libtorrent"},
		},
		Edges:   [][2]string{{"0a0b0c0d", "1a1b1c1d"}},
		Expired: []string{"ffffffff"},
	}
	// A delta's edge may point at a node sent in an earlier frame.
	mixed := Graph{Nodes: in.Nodes[:1], Edges: [][2]string{{"0a0b0c0d", "99999999"}}}
	mb, _ := json.Marshal(mixed)
	var mout Graph
	if err := json.Unmarshal(mb, &mout); err != nil || !reflect.DeepEqual(mixed, mout) || !strings.Contains(string(mb), `[0,"99999999"]`) {
		t.Fatalf("mixed edges: %s -> %+v err %v", mb, mout, err)
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "Hetzner Online GmbH") != 1 || strings.Count(string(b), "libtorrent") != 1 {
		t.Fatalf("strings repeated per node: %s", b)
	}
	if strings.Contains(string(b), `"asOrg"`) {
		t.Fatalf("nodes still sent as objects: %s", b)
	}
	if !strings.Contains(string(b), `"edges":[[0,1]]`) {
		t.Fatalf("edge between nodes in the frame not sent as indexes: %s", b)
	}
	var out Graph
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip:\n in  %+v\n out %+v\n json %s", in, out, b)
	}
	empty, _ := json.Marshal(Graph{})
	if string(empty) != `{"nodes":[],"orgs":[],"clients":[],"edges":[]}` {
		t.Fatalf("empty graph = %s", empty)
	}
}

// Scraped tells "swarm size unknown" from "zero": the zero ScrapedAt means no
// BEP 33 scrape happened.
func TestFromTorrentScraped(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tr := store.Torrent{Infohash: krpc.RandomID(), Name: "X", FirstSeen: now, LastSeen: now}
	if FromTorrent(tr, false).Scraped {
		t.Fatal("unscraped torrent reported as scraped")
	}
	tr.ScrapedAt = now
	w := FromTorrent(tr, false)
	if !w.Scraped {
		t.Fatal("scraped torrent reported as unknown")
	}
	if b, _ := json.Marshal(w); !strings.Contains(string(b), `"scraped":true`) {
		t.Fatalf("json: %s", b)
	}
}
