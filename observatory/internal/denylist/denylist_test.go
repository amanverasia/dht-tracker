package denylist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

const (
	ihA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	ihB = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	ihC = "cccccccccccccccccccccccccccccccccccccccc"
)

func id(t *testing.T, s string) krpc.ID {
	t.Helper()
	ih, err := krpc.ParseHexID(strings.ToLower(s))
	if err != nil {
		t.Fatal(err)
	}
	return ih
}

func TestParse(t *testing.T) {
	m, bad := Parse(strings.NewReader("# operator denylist\n\n" + ihA + " block\n" + ihB + "   mask  # spotted 2026-10-09\n" +
		"not-a-hash block\n" + ihC + " delete\n"))
	if bad != 2 {
		t.Errorf("bad lines = %d, want 2", bad)
	}
	if len(m) != 2 || m[id(t, ihA)] != Block || m[id(t, ihB)] != Mask {
		t.Fatalf("entries = %v", m)
	}
}

func TestReloadPicksUpChanges(t *testing.T) {
	p := filepath.Join(t.TempDir(), "denylist.txt")
	l := New(p)
	if changed, err := l.Reload(); err != nil || changed || l.Lookup(id(t, ihA)) != None {
		t.Fatalf("missing file: changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(p, []byte(ihA+" mask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := l.Reload(); err != nil || !changed || l.Lookup(id(t, ihA)) != Mask {
		t.Fatalf("after write: changed=%v err=%v action=%v", changed, err, l.Lookup(id(t, ihA)))
	}
	if changed, _ := l.Reload(); changed {
		t.Fatal("unchanged file reported as changed")
	}
	later := time.Now().Add(time.Second)
	if err := os.WriteFile(p, []byte(ihA+" block\n"+ihB+" mask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, later, later)
	if changed, _ := l.Reload(); !changed || l.Lookup(id(t, ihA)) != Block || l.LookupHex(strings.ToLower(ihB)) != Mask {
		t.Fatal("rewrite not picked up")
	}
	if got := l.Blocked(); len(got) != 1 || got[0] != id(t, ihA) {
		t.Fatalf("Blocked() = %v", got)
	}
	os.Remove(p)
	if changed, err := l.Reload(); changed || err != nil || l.Lookup(id(t, ihA)) != Block {
		t.Fatal("a missing file must keep the previous entries")
	}
}

// A line longer than the scanner buffer is a read error, not a silently
// shortened list: the previous entries survive it, and ordinary long lines
// (comments) still parse.
func TestReloadKeepsListOnReadError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "denylist.txt")
	if err := os.WriteFile(p, []byte("# "+strings.Repeat("x", 200_000)+"\n"+ihA+" block\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := New(p)
	if _, err := l.Reload(); err != nil || l.Lookup(id(t, ihA)) != Block {
		t.Fatalf("long comment line should parse: err=%v", err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("y", maxLine+10)+"\n"+ihB+" mask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	os.Chtimes(p, later, later)
	if changed, err := l.Reload(); err == nil || changed {
		t.Fatalf("over-long line: changed=%v err=%v, want an error", changed, err)
	}
	if l.Lookup(id(t, ihA)) != Block || l.LookupHex(strings.ToLower(ihB)) != None {
		t.Fatal("previous list must survive a read error")
	}
}

func TestNilAndDefault(t *testing.T) {
	var l *List
	if l.Lookup(id(t, ihA)) != None || l.LookupHex(ihA) != None {
		t.Fatal("nil list must deny nothing")
	}
	if LookupHex("zz") != None {
		t.Fatal("malformed infohash must be None")
	}
}

func TestSnapshotMergesSourcesAndIsIndependent(t *testing.T) {
	a, b := id(t, ihA), id(t, ihB)
	list := Static(map[krpc.ID]Action{a: Block, b: Mask})
	list.SetOverrides(map[krpc.ID]Action{a: Mask, b: Block})
	snapshot := list.Snapshot()
	if snapshot[a] != Block || snapshot[b] != Block {
		t.Fatal("snapshot weakened stronger restriction")
	}
	snapshot[a] = None
	if list.Lookup(a) != Block {
		t.Fatal("caller mutated live restrictions")
	}
	list.SetOverrides(nil)
	if snapshot[b] != Block || list.Lookup(b) != Mask {
		t.Fatal("snapshot changed after live update")
	}
	var absent *List
	if len(absent.Snapshot()) != 0 {
		t.Fatal("nil snapshot is not empty")
	}
}
