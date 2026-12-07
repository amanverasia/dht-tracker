package pipeline

import (
	"slices"
	"time"
)

// Fetch jobs wait in one bounded queue per source, so a backlog of sampled
// hashes can never crowd out announce_peer and get_peers hashes, which are
// evidence of a swarm that is live right now. Each queue serves its newest
// job first and, when full, drops its oldest: a hash seen just now is far
// more likely to still have reachable peers than one that has waited for
// minutes. Jobs older than MaxQueueAge are discarded unprocessed.

const (
	qAnnounce = iota
	qGetPeers
	qSample
	numQueues
)

func queueFor(source string) int {
	switch source {
	case "announce":
		return qAnnounce
	case "get_peers":
		return qGetPeers
	}
	return qSample
}

// maxWaitSamples bounds the queue-wait samples kept between WaitP50 reads.
const maxWaitSamples = 8192

// deque is a fixed-capacity ring of jobs.
type deque struct {
	buf     []job
	head, n int
}

func newDeque(capacity int) *deque { return &deque{buf: make([]job, max(1, capacity))} }

func (d *deque) full() bool { return d.n == len(d.buf) }

func (d *deque) pushBack(j job) {
	d.buf[(d.head+d.n)%len(d.buf)] = j
	d.n++
}

func (d *deque) front() *job { return &d.buf[d.head] }

func (d *deque) popFront() job {
	j := d.buf[d.head]
	d.buf[d.head] = job{}
	d.head = (d.head + 1) % len(d.buf)
	d.n--
	return j
}

func (d *deque) popBack() job {
	i := (d.head + d.n - 1) % len(d.buf)
	j := d.buf[i]
	d.buf[i] = job{}
	d.n--
	return j
}

// enqueue adds j to its source's queue, dropping that queue's oldest job when
// it is full. It never blocks.
func (p *Pipeline) enqueue(j job) {
	p.qmu.Lock()
	q := p.queues[queueFor(j.source)]
	p.pruneLocked(q, j.queued)
	var dropped *job
	if q.full() {
		old := q.popFront()
		dropped = &old
	}
	q.pushBack(j)
	p.qmu.Unlock()
	if dropped != nil {
		p.dropped.Add(1)
		p.done(dropped.ih)
		return
	}
	select { // wake a worker; the token count never falls below the job count
	case p.avail <- struct{}{}:
	default:
	}
}

// pruneLocked discards q's jobs older than MaxQueueAge, oldest first.
func (p *Pipeline) pruneLocked(q *deque, now time.Time) {
	if p.cfg.MaxQueueAge <= 0 {
		return
	}
	for q.n > 0 && now.Sub(q.front().queued) > p.cfg.MaxQueueAge {
		j := q.popFront()
		p.stale.Add(1)
		p.done(j.ih)
	}
}

// take returns the next job to process: announce first, then get_peers and
// sample in turn, newest first within a queue. ok is false when every queue
// is empty once stale jobs are discarded.
func (p *Pipeline) take(now time.Time) (j job, ok bool) {
	p.qmu.Lock()
	defer p.qmu.Unlock()
	order := [numQueues]int{qAnnounce, qGetPeers, qSample}
	if p.turn {
		order[1], order[2] = qSample, qGetPeers
	}
	for _, i := range order {
		q := p.queues[i]
		p.pruneLocked(q, now)
		if q.n == 0 {
			continue
		}
		j = q.popBack()
		if i != qAnnounce {
			p.turn = i == qGetPeers
		}
		if len(p.waits) < maxWaitSamples {
			p.waits = append(p.waits, now.Sub(j.queued).Seconds())
		}
		return j, true
	}
	return job{}, false
}

// QueueLen is the number of jobs waiting in all queues.
func (p *Pipeline) QueueLen() int {
	p.qmu.Lock()
	defer p.qmu.Unlock()
	n := 0
	for _, q := range p.queues {
		n += q.n
	}
	return n
}

// Stale counts jobs discarded because they waited longer than MaxQueueAge.
func (p *Pipeline) Stale() uint64 { return p.stale.Load() }

// WaitP50 returns the median time, in seconds, that jobs taken since the last
// call spent queued (0 if none), and starts a new sample.
func (p *Pipeline) WaitP50() float64 {
	p.qmu.Lock()
	w := p.waits
	p.waits = nil
	p.qmu.Unlock()
	if len(w) == 0 {
		return 0
	}
	slices.Sort(w)
	return w[(len(w)-1)/2]
}
