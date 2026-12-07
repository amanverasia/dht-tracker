// Package probe performs a bounded, read-only Mainline DHT lookup.
package probe

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/amanverasia/dht-tracker/internal/krpc"
)

const MaxQueries = 16
const maxCandidates = 128
const replyTimeout = 850 * time.Millisecond

var routers = []string{"router.bittorrent.com", "router.utorrent.com", "dht.transmissionbt.com"}

type Event struct {
	Slice     *int   `json:"slice,omitempty"`
	Status    string `json:"status"`
	Prefix    int    `json:"sharedPrefixBits"`
	Referrals int    `json:"newReferrals"`
	RTT       int64  `json:"rttMs"`
}

type Chord struct {
	From int `json:"a"`
	To   int `json:"b"`
}

type Ring struct {
	Samples  int                  `json:"samples"`
	Activity [krpc.RingSlices]int `json:"activity"`
	Chords   []Chord              `json:"chords"`
}

type Report struct {
	Ring        Ring      `json:"ring"`
	CollectedAt time.Time `json:"collectedAt"`
	Target      string    `json:"target"`
	Events      []Event   `json:"events"`
	Replies     int       `json:"replies"`
	Discovered  int       `json:"discovered"`
	ClosestBits int       `json:"closestBits"`
	QueryLimit  int       `json:"queryLimit"`
}

func Run(ctx context.Context) (Report, error) {
	var seeds []krpc.NodeInfo
	for _, host := range routers {
		dnsContext, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		addresses, err := net.DefaultResolver.LookupNetIP(dnsContext, "ip4", host)
		cancel()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			endpoint := netip.AddrPortFrom(address.Unmap(), 6881)
			if krpc.Allowed(endpoint, false) {
				seeds = append(seeds, krpc.NodeInfo{Addr: endpoint})
				break
			}
		}
	}
	if len(seeds) == 0 {
		return Report{}, errors.New("no public bootstrap addresses resolved")
	}
	return walk(ctx, seeds, krpc.RandomID(), false, MaxQueries)
}

func walk(ctx context.Context, seeds []krpc.NodeInfo, target krpc.ID, localTest bool, limit int) (Report, error) {
	report := Report{Target: target.String(), Events: []Event{}, QueryLimit: limit, Ring: Ring{Samples: 1, Chords: []Chord{}}}
	socket, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return report, err
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()

	type candidate struct {
		krpc.NodeInfo
		hasID bool
	}
	queue := make([]candidate, 0, maxCandidates)
	known := make(map[netip.AddrPort]bool)
	add := func(node krpc.NodeInfo, hasID bool) bool {
		if known[node.Addr] || len(known) >= maxCandidates || !krpc.Allowed(node.Addr, localTest) {
			return false
		}
		known[node.Addr] = true
		queue = append(queue, candidate{NodeInfo: node, hasID: hasID})
		return true
	}
	for _, seed := range seeds {
		add(seed, false)
	}

	self := krpc.RandomID()
	for len(queue) > 0 && len(report.Events) < limit && ctx.Err() == nil {
		slices.SortStableFunc(queue, func(a, b candidate) int {
			if krpc.Closer(target, a.ID, b.ID) {
				return -1
			}
			if krpc.Closer(target, b.ID, a.ID) {
				return 1
			}
			return 0
		})
		node := queue[0]
		queue = queue[1:]
		started := time.Now()
		reply, err := query(socket, node.Addr, self, target)
		if err != nil {
			status := "query_error"
			var opErr *net.OpError
			if errors.As(err, &opErr) && opErr.Timeout() {
				status = "timeout"
			}
			if ctx.Err() == nil {
				event := Event{Status: status}
				if node.hasID {
					slice := krpc.RingSlice(node.ID)
					event.Slice = &slice
					report.Ring.Activity[slice]++
				}
				report.Events = append(report.Events, event)
			}
			continue
		}
		id, _ := reply.SenderID()
		bits := krpc.CommonPrefixLen(id, target)
		slice := krpc.RingSlice(id)
		report.Ring.Activity[slice]++
		report.ClosestBits = max(bits, report.ClosestBits)
		report.Replies++
		compact, _ := krpc.Str(reply.R, "nodes")
		referrals, _ := krpc.DecodeNodes(compact)
		added := 0
		for _, referral := range referrals {
			if add(referral, true) {
				referralSlice := krpc.RingSlice(referral.ID)
				report.Ring.Activity[referralSlice]++
				report.Ring.Chords = append(report.Ring.Chords, Chord{From: slice, To: referralSlice})
				added++
			}
		}
		report.Discovered += added
		report.Events = append(report.Events, Event{Status: "reply", Slice: &slice, Prefix: bits, Referrals: added, RTT: time.Since(started).Milliseconds()})
	}
	if len(report.Events) == 0 && ctx.Err() != nil {
		return report, ctx.Err()
	}
	report.CollectedAt = time.Now().UTC()
	return report, nil
}

func query(socket *net.UDPConn, to netip.AddrPort, self, target krpc.ID) (*krpc.Msg, error) {
	var transaction [4]byte
	if _, err := rand.Read(transaction[:]); err != nil {
		return nil, err
	}
	request := krpc.Msg{T: string(transaction[:]), Y: "q", Q: "find_node", RO: true,
		A: map[string]any{"id": self.Raw(), "target": target.Raw()}}
	wire, err := request.Encode()
	if err != nil {
		return nil, err
	}
	if err := socket.SetDeadline(time.Now().Add(replyTimeout)); err != nil {
		return nil, err
	}
	if _, err := socket.WriteToUDPAddrPort(wire, to); err != nil {
		return nil, err
	}
	var buffer [2048]byte
	for {
		n, source, err := socket.ReadFromUDPAddrPort(buffer[:])
		if err != nil {
			return nil, err
		}
		if source != to {
			continue
		}
		reply, err := krpc.Parse(buffer[:n])
		if err != nil || reply.T != request.T {
			continue
		}
		if reply.Y == "e" {
			return nil, fmt.Errorf("KRPC reply code %d", reply.Err().Code)
		}
		if _, valid := reply.SenderID(); reply.Y == "r" && valid {
			return reply, nil
		}
	}
}
