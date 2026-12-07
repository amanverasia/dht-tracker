package events

import "testing"

func TestEmitNeverBlocksAndCountsDrops(t *testing.T) {
	b := NewBus(2)
	for i := 0; i < 5; i++ {
		b.Emit(Event{Kind: QuerySent})
	}
	if b.Dropped() != 3 {
		t.Fatalf("dropped = %d, want 3", b.Dropped())
	}
	if (<-b.C()).Kind != QuerySent {
		t.Fatal("wrong event")
	}
}

func TestKindString(t *testing.T) {
	if TorrentFetched.String() != "torrent_fetched" || Kind(200).String() != "unknown" {
		t.Fatal("String wrong")
	}
}
