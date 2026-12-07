// Package integration runs the whole crawler against an in-process DHT on
// loopback: 50 nodes, 10 torrents, fake peers. No internet access.
package integration

import (
	"context"
	"crypto/sha1"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
	"github.com/amanverasia/dht-tracker/observatory/internal/crawler"
	"github.com/amanverasia/dht-tracker/observatory/internal/dht"
	"github.com/amanverasia/dht-tracker/observatory/internal/events"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata/metadatatest"
	"github.com/amanverasia/dht-tracker/observatory/internal/pipeline"
	"github.com/amanverasia/dht-tracker/observatory/internal/store"
)

const (
	numNodes    = 50
	numTorrents = 10
)

type seeded struct {
	ih   krpc.ID
	name string
	peer netip.AddrPort
}

func makeInfo(t *testing.T, name string) []byte {
	b, err := bencode.Encode(map[string]any{
		"name": name, "length": int64(1 << 30), "piece length": int64(1 << 20),
		"pieces": strings.Repeat("\x00", 20*1024),
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCrawlMiniDHT(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var torrents []seeded
	for i := 0; i < numTorrents; i++ {
		name := fmt.Sprintf("test-torrent-%02d.mkv", i)
		info := makeInfo(t, name)
		torrents = append(torrents, seeded{krpc.ID(sha1.Sum(info)), name, metadatatest.Serve(t, info, metadatatest.Good)})
	}
	peersFor := func(ih krpc.ID) []netip.AddrPort {
		for _, s := range torrents {
			if s.ih == ih {
				return []netip.AddrPort{s.peer}
			}
		}
		return nil
	}

	nodes := make([]*dht.Node, numNodes)
	for i := range nodes {
		mine := []krpc.ID{torrents[i%numTorrents].ih}
		n, err := dht.Listen(dht.Config{Addr: "127.0.0.1:0", ID: krpc.RandomID(), Timeout: time.Second, AllowPrivate: true}, events.NewBus(256), dht.Hooks{
			PeersFor: peersFor,
			Samples:  func(int) ([]krpc.ID, int) { return mine, len(mine) },
		})
		if err != nil {
			t.Fatal(err)
		}
		go n.Run(ctx)
		nodes[i] = n
	}
	// Each node knows the next three, so the whole ring is reachable from node 0.
	for i, n := range nodes {
		for j := 1; j <= 3; j++ {
			m := nodes[(i+j)%numNodes]
			n.Table().Add(krpc.NodeInfo{ID: m.ID(), Addr: m.LocalAddr()}, time.Now())
		}
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "it.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	bus := events.NewBus(65536)
	var crawl *crawler.Crawler
	self, err := dht.Listen(dht.Config{Addr: "127.0.0.1:0", ID: krpc.RandomID(), Timeout: time.Second, AllowPrivate: true}, bus,
		dht.Hooks{OnNode: func(n krpc.NodeInfo) { crawl.Learn(n, nil) }})
	if err != nil {
		t.Fatal(err)
	}
	fetcher := metadata.NewFetcher()
	fetcher.PeerTimeout = 3 * time.Second
	fetcher.AllowPrivate = true
	pcfg := pipeline.DefaultConfig()
	pcfg.Concurrency = 8
	pipe := pipeline.New(pcfg, self, st, fetcher, bus)
	ccfg := crawler.DefaultConfig()
	ccfg.Bootstrap = []string{nodes[0].LocalAddr().String()}
	ccfg.Workers = 16
	ccfg.Cooldown = time.Hour
	crawl = crawler.New(ccfg, self, pipe.Submit)

	go self.Run(ctx)
	go crawl.Run(ctx)
	go pipe.Run(ctx)

	for {
		n, err := st.Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == numTorrents {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("stored %d/%d torrents; frontier=%d table=%d queue=%d",
				n, numTorrents, crawl.FrontierLen(), self.Table().Len(), pipe.QueueLen())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if f := crawl.FrontierLen(); f < numNodes {
		t.Errorf("frontier = %d, want >= %d (every node discovered)", f, numNodes)
	}
	got, err := st.Get(ctx, torrents[3].ih)
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if got.Name != torrents[3].name || got.Category != "video" || got.Size != 1<<30 || got.TopExt != "mkv" {
		t.Fatalf("stored torrent = %+v", got)
	}
}
