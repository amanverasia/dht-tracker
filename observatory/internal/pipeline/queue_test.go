package pipeline

import (
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

func takeAll(p *Pipeline, now time.Time) []job {
	var out []job
	for {
		j, ok := p.take(now)
		if !ok {
			if p.QueueLen() == 0 {
				return out
			}
			continue
		}
		out = append(out, j)
		p.done(j.ih)
	}
}

func TestLiveHashesNotDroppedWhileSampleQueueIsFull(t *testing.T) {
	p := newTest(2, noGate)
	for i := 0; i < 10; i++ {
		p.Submit(krpc.RandomID(), "sample", krpc.ID{})
	}
	ann, gp := krpc.RandomID(), krpc.RandomID()
	p.Submit(ann, "announce", krpc.ID{})
	p.Submit(gp, "get_peers", krpc.ID{})
	if p.QueueLen() != 4 || p.Dropped() != 8 {
		t.Fatalf("queue=%d dropped=%d, want both live hashes queued beside 2 samples", p.QueueLen(), p.Dropped())
	}
	got := takeAll(p, time.Now())
	if len(got) != 4 || got[0].ih != ann {
		t.Fatalf("announce not served first: %+v", got)
	}
	if got[1].source == got[2].source {
		t.Fatalf("get_peers and sample should alternate: %s then %s", got[1].source, got[2].source)
	}
}

func TestFullQueueKeepsNewestAndServesNewestFirst(t *testing.T) {
	p := newTest(2, noGate)
	a, b, c := krpc.RandomID(), krpc.RandomID(), krpc.RandomID()
	for _, ih := range []krpc.ID{a, b, c} {
		p.Submit(ih, "sample", krpc.ID{})
	}
	if p.QueueLen() != 2 || p.Dropped() != 1 {
		t.Fatalf("queue=%d dropped=%d", p.QueueLen(), p.Dropped())
	}
	// The dropped (oldest) hash is no longer in flight, so it can come back.
	p.Submit(a, "sample", krpc.ID{})
	got := takeAll(p, time.Now())
	if len(got) != 2 || got[0].ih != a || got[1].ih != c {
		t.Fatalf("want newest first [a c], got %d jobs", len(got))
	}
}

func TestStaleJobsAreSkipped(t *testing.T) {
	p := newTest(10, noGate, func(c *Config) { c.MaxQueueAge = time.Minute })
	old := krpc.RandomID()
	p.Submit(old, "get_peers", krpc.ID{})
	if got := takeAll(p, time.Now().Add(2*time.Minute)); len(got) != 0 {
		t.Fatalf("stale job processed: %+v", got)
	}
	if p.Stale() != 1 || p.QueueLen() != 0 {
		t.Fatalf("stale=%d queue=%d", p.Stale(), p.QueueLen())
	}
	p.Submit(old, "get_peers", krpc.ID{})
	if p.QueueLen() != 1 {
		t.Fatal("a skipped stale hash should be submittable again")
	}
}

func TestQueueWaitMedian(t *testing.T) {
	p := newTest(10, noGate)
	now := time.Now()
	for i := 0; i < 3; i++ {
		p.Submit(krpc.RandomID(), "sample", krpc.ID{})
	}
	takeAll(p, now.Add(30*time.Second))
	if w := p.WaitP50(); w < 29 || w > 31 {
		t.Fatalf("wait p50 = %v s, want about 30", w)
	}
	if w := p.WaitP50(); w != 0 {
		t.Fatalf("wait p50 = %v after reset, want 0", w)
	}
}
