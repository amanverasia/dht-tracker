package agg

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func respond(a *Aggregator, id krpc.ID, client string, at time.Time) {
	a.Apply(events.Event{Kind: events.ResponseReceived, At: at, NodeID: id, Addr: addr, Client: client, BEP51: true})
}

// The node table survives a restart, so nodes_seen_48h and the lifetime
// buckets continue instead of starting from zero (#15).
func TestNodeSnapshotRoundTrip(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cfg := DefaultConfig()
	a := New(cfg, nil, fakeGeo{}, nil, nil, nil)
	fresh, old, stale := krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	respond(a, stale, "", now.Add(-cfg.NodeTTL-time.Hour))
	respond(a, old, "UT\x03\x05", now.Add(-30*time.Hour))
	respond(a, old, "UT\x03\x05", now.Add(-time.Minute))
	respond(a, fresh, "", now)
	var buf bytes.Buffer
	if err := a.SaveNodes(&buf); err != nil {
		t.Fatal(err)
	}

	b := New(cfg, nil, fakeGeo{}, nil, nil, nil)
	b.internClient("something else") // indexes need not line up across runs
	if err := b.LoadNodes(&buf, now); err != nil {
		t.Fatal(err)
	}
	if len(b.nodes) != 2 {
		t.Fatalf("restored %d nodes, want 2 (stale one dropped)", len(b.nodes))
	}
	b.Refresh(context.TODO(), now)
	if b.alive != 2 || b.bep51Alive != 2 {
		t.Fatalf("alive = %d bep51 = %d, want 2 and 2", b.alive, b.bep51Alive)
	}
	if d := b.describe(old); d.Country != "DE" || d.ASOrg != "Hetzner Online GmbH" || d.Client != a.describe(old).Client || d.Client == "unknown" {
		t.Fatalf("restored node = %+v, want %+v", d, a.describe(old))
	}
	snap := b.networkSnapshot(now)
	if snap.Lifetime[5].Key != ">24h" || snap.Lifetime[5].Count != 1 {
		t.Fatalf("lifetime = %+v, want one node over 24h", snap.Lifetime)
	}
	// Seeing a restored node again is not a new node.
	respond(b, old, "", now)
	if len(b.nodes) != 2 || b.newNodes != 0 {
		t.Fatalf("re-seen node counted again: nodes = %d new = %d", len(b.nodes), b.newNodes)
	}
}

// BEP 42 node IDs carry bits derived from the node's IP, so the snapshot
// keeps only a one-way hash of each ID, and never an address.
func TestNodeSnapshotHoldsNoIDsOrAddresses(t *testing.T) {
	a := New(DefaultConfig(), nil, fakeGeo{}, nil, nil, nil)
	now := time.Unix(1_800_000_000, 0)
	var ids []krpc.ID
	for i := 0; i < 50; i++ {
		id := krpc.RandomID()
		ids = append(ids, id)
		respond(a, id, "", now)
	}
	var buf bytes.Buffer
	if err := a.SaveNodes(&buf); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	for _, id := range ids {
		if bytes.Contains(data, id[:4]) {
			t.Fatalf("snapshot contains node ID bytes %x", id[:4])
		}
	}
	ip := addr.Addr().As4()
	if bytes.Contains(data, ip[:]) || bytes.Contains(data, []byte(addr.Addr().String())) {
		t.Fatal("snapshot contains an IP address")
	}
}

func TestLoadNodesRejectsGarbage(t *testing.T) {
	a := New(DefaultConfig(), nil, nil, nil, nil, nil)
	if err := a.LoadNodes(bytes.NewReader([]byte("not a snapshot")), time.Now()); err == nil {
		t.Fatal("garbage accepted")
	}
	if len(a.nodes) != 0 {
		t.Fatal("garbage left nodes behind")
	}
}

// Run writes the node table on stop and reads it back on start.
func TestRunPersistsNodesAcrossRestart(t *testing.T) {
	cfg := DefaultConfig()
	cfg.NodesFile = filepath.Join(t.TempDir(), "nodes.snap")
	run := func(a *Aggregator, during func()) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { a.Run(ctx); close(done) }()
		deadline := time.Now().Add(5 * time.Second)
		for a.LastTick().IsZero() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		during()
		cancel()
		<-done
	}
	id := krpc.RandomID()
	a := New(cfg, events.NewBus(8), fakeGeo{}, nil, nil, nil)
	run(a, func() {
		a.bus.Emit(events.Event{Kind: events.ResponseReceived, At: time.Now(), NodeID: id, Addr: addr})
		time.Sleep(50 * time.Millisecond)
	})
	fi, err := os.Stat(cfg.NodesFile)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("snapshot mode %v is readable by others", fi.Mode().Perm())
	}
	b := New(cfg, events.NewBus(8), fakeGeo{}, nil, nil, nil)
	run(b, func() {})
	if len(b.nodes) != 1 {
		t.Fatalf("restored %d nodes, want 1", len(b.nodes))
	}
}
