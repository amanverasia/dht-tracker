package metadata_test

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata/metadatatest"
)

// bigInfo is ~800 KiB, so it spans ~49 metadata pieces.
func bigInfo(t *testing.T) ([]byte, krpc.ID) {
	b, err := bencode.Encode(map[string]any{
		"name": "ubuntu-26.04-desktop-amd64.iso", "length": int64(5_800_000_000),
		"piece length": int64(262144), "pieces": strings.Repeat("x", 20*40000),
	})
	if err != nil {
		t.Fatal(err)
	}
	return b, krpc.ID(sha1.Sum(b))
}

var peerID = [20]byte{'-', 'D', 'V', '0', '0', '0', '1', '-'}

func fetch(addr netip.AddrPort, ih krpc.ID, timeout time.Duration) ([]byte, error) {
	return metadata.FetchPeer(context.Background(), addr, ih, peerID, timeout)
}

func TestFetchGood(t *testing.T) {
	info, ih := bigInfo(t)
	got, err := fetch(metadatatest.Serve(t, info, metadatatest.Good), ih, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, info) {
		t.Fatal("info mismatch")
	}
}

func TestFetchRejectsCorruptData(t *testing.T) {
	info, ih := bigInfo(t)
	_, err := fetch(metadatatest.Serve(t, info, metadatatest.Corrupt), ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestFetchRejectsHugeMetadataSize(t *testing.T) {
	info, ih := bigInfo(t)
	_, err := fetch(metadatatest.Serve(t, info, metadatatest.HugeSize), ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestFetchRejectsOversizedMessage(t *testing.T) {
	info, ih := bigInfo(t)
	_, err := fetch(metadatatest.Serve(t, info, metadatatest.Oversized), ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}

func TestFetchReject(t *testing.T) {
	info, ih := bigInfo(t)
	_, err := fetch(metadatatest.Serve(t, info, metadatatest.Reject), ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}

func TestFetchSilentTimesOut(t *testing.T) {
	info, ih := bigInfo(t)
	start := time.Now()
	_, err := fetch(metadatatest.Serve(t, info, metadatatest.Silent), ih, 300*time.Millisecond)
	if !errors.Is(err, metadata.ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout not honoured")
	}
}

func TestFetchConnectionRefused(t *testing.T) {
	ln, _ := net.Listen("tcp4", "127.0.0.1:0")
	ap := ln.Addr().(*net.TCPAddr).AddrPort()
	ln.Close()
	_, ih := bigInfo(t)
	_, err := fetch(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()), ih, time.Second)
	if !errors.Is(err, metadata.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}

func TestFetcherFirstSuccessWins(t *testing.T) {
	info, ih := bigInfo(t)
	f := metadata.NewFetcher()
	f.AllowPrivate = true
	f.PeerTimeout = 2 * time.Second
	peers := []netip.AddrPort{
		metadatatest.Serve(t, info, metadatatest.Silent),
		metadatatest.Serve(t, info, metadatatest.Good),
	}
	got, err := f.Fetch(context.Background(), ih, peers)
	if err != nil || !bytes.Equal(got, info) {
		t.Fatalf("err = %v", err)
	}
}

func TestFetcherReportsWorstFailure(t *testing.T) {
	info, ih := bigInfo(t)
	f := metadata.NewFetcher()
	f.AllowPrivate = true
	_, err := f.Fetch(context.Background(), ih, []netip.AddrPort{
		metadatatest.Serve(t, info, metadatatest.Reject),
		metadatatest.Serve(t, info, metadatatest.Corrupt),
	})
	if !errors.Is(err, metadata.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if _, err := f.Fetch(context.Background(), ih, nil); !errors.Is(err, metadata.ErrNoPeers) {
		t.Fatalf("err = %v, want ErrNoPeers", err)
	}
}

func TestFetcherSkipsPrivatePeersByDefault(t *testing.T) {
	info, ih := bigInfo(t)
	f := metadata.NewFetcher()
	_, err := f.Fetch(context.Background(), ih, []netip.AddrPort{metadatatest.Serve(t, info, metadatatest.Good)})
	if !errors.Is(err, metadata.ErrNoPeers) {
		t.Fatalf("loopback peer contacted: err = %v, want ErrNoPeers", err)
	}
}

func TestFetcherNonPositiveMaxPeersUsesDefault(t *testing.T) {
	info, ih := bigInfo(t)
	for _, max := range []int{0, -3} {
		f := metadata.NewFetcher()
		f.AllowPrivate = true
		f.MaxPeers = max
		got, err := f.Fetch(context.Background(), ih, []netip.AddrPort{metadatatest.Serve(t, info, metadatatest.Good)})
		if err != nil || !bytes.Equal(got, info) {
			t.Fatalf("MaxPeers=%d: err = %v", max, err)
		}
	}
	var zero metadata.Fetcher // zero value: no limits configured at all
	zero.AllowPrivate = true
	if _, err := zero.Fetch(context.Background(), ih, nil); !errors.Is(err, metadata.ErrNoPeers) {
		t.Fatalf("err = %v", err)
	}
}

// A claimed size just over the cap is refused before any buffer is
// allocated (#38).
func TestFetchRejectsSizeOverCap(t *testing.T) {
	info, ih := bigInfo(t)
	_, err := fetch(metadatatest.ServeSize(t, info, metadata.MaxMetadataSize+1), ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if metadata.MaxMetadataSize > 4<<20 {
		t.Fatalf("MaxMetadataSize = %d, want at most 4 MiB", metadata.MaxMetadataSize)
	}
}

func TestByteBudget(t *testing.T) {
	b := metadata.NewByteBudget(100)
	ctx := context.Background()
	if err := b.Acquire(ctx, 60); err != nil {
		t.Fatal(err)
	}
	if err := b.Acquire(ctx, 101); err == nil {
		t.Fatal("acquired more than the whole budget")
	}
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if err := b.Acquire(short, 50); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("over-budget acquire: %v, want a deadline error", err)
	}
	got := make(chan error, 1)
	go func() { got <- b.Acquire(ctx, 50) }()
	select {
	case <-got:
		t.Fatal("acquire did not wait for room")
	case <-time.After(30 * time.Millisecond):
	}
	b.Release(60)
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	if b.InUse() != 50 {
		t.Fatalf("in use = %d, want 50", b.InUse())
	}
}

// Piece buffers count against the fetcher's budget while held and are
// returned afterwards; with the budget used up a fetch waits, then times out.
func TestFetcherHonoursByteBudget(t *testing.T) {
	info, ih := bigInfo(t)
	addr := metadatatest.Serve(t, info, metadatatest.Good)
	f := metadata.NewFetcher()
	f.AllowPrivate = true
	f.Budget = metadata.NewByteBudget(int64(len(info)))
	got, err := f.Fetch(context.Background(), ih, []netip.AddrPort{addr})
	if err != nil || !bytes.Equal(got, info) {
		t.Fatalf("fetch with budget: %v", err)
	}
	if f.Budget.InUse() != 0 {
		t.Fatalf("budget not released: %d in use", f.Budget.InUse())
	}
	if err := f.Budget.Acquire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	f.Total = 300 * time.Millisecond
	if _, err := f.Fetch(context.Background(), ih, []netip.AddrPort{addr}); !errors.Is(err, metadata.ErrTimeout) {
		t.Fatalf("fetch over budget: %v, want ErrTimeout", err)
	}
}

func TestFetcherRefusesLowPortsAndCounts(t *testing.T) {
	_, ih := bigInfo(t)
	f := metadata.NewFetcher()
	f.AllowPrivate = true
	_, err := f.Fetch(context.Background(), ih, []netip.AddrPort{netip.MustParseAddrPort("1.2.3.4:22"), netip.MustParseAddrPort("1.2.3.5:80")})
	if !errors.Is(err, metadata.ErrNoPeers) {
		t.Fatalf("err = %v, want ErrNoPeers", err)
	}
	if f.DialsRefused() != 2 {
		t.Fatalf("DialsRefused = %d, want 2", f.DialsRefused())
	}
}

func TestDialLimiter(t *testing.T) {
	l := metadata.NewDialLimiter(2, 3)
	t0 := time.Unix(1_800_000_000, 0)
	a := netip.MustParseAddr("8.8.8.8")
	var got []bool
	for i := 0; i < 3; i++ {
		got = append(got, l.Allow(a, t0))
	}
	if !got[0] || !got[1] || got[2] {
		t.Fatalf("per-IP limit of 2 not enforced: %v", got)
	}
	// a's two dials used 2 of the /24's 3; one neighbour fits.
	if !l.Allow(netip.MustParseAddr("8.8.8.9"), t0) {
		t.Fatal("neighbour refused early")
	}
	if l.Allow(netip.MustParseAddr("8.8.8.11"), t0) {
		t.Fatal("per-/24 limit not enforced")
	}
	if !l.Allow(netip.MustParseAddr("8.8.9.1"), t0) {
		t.Fatal("other /24 refused")
	}
	if !l.Allow(a, t0.Add(time.Minute)) {
		t.Fatal("new window refused")
	}
	var nilL *metadata.DialLimiter
	if !nilL.Allow(a, t0) {
		t.Fatal("nil limiter refused")
	}
	v6 := metadata.NewDialLimiter(10, 1)
	if !v6.Allow(netip.MustParseAddr("2001:db8:1::1"), t0) || v6.Allow(netip.MustParseAddr("2001:db8:1:ffff::2"), t0) {
		t.Fatal("per-/48 limit not enforced")
	}
}

func TestFetcherHoldForParse(t *testing.T) {
	f := metadata.NewFetcher()
	rel, err := f.HoldForParse(context.Background(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	rel()
	f.Budget = metadata.NewByteBudget(1000)
	rel, err = f.HoldForParse(context.Background(), 1<<20) // clamped to the budget
	if err != nil || f.Budget.InUse() != 1000 {
		t.Fatalf("err=%v in use=%d", err, f.Budget.InUse())
	}
	rel()
	if f.Budget.InUse() != 0 {
		t.Fatal("not released")
	}
}

func TestByteBudgetIsFIFO(t *testing.T) {
	b := metadata.NewByteBudget(100)
	ctx := context.Background()
	if err := b.Acquire(ctx, 60); err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 2)
	go func() { b.Acquire(ctx, 80); order <- "big" }()
	time.Sleep(50 * time.Millisecond)
	go func() { b.Acquire(ctx, 30); order <- "small" }() // fits now, but the big one is first
	time.Sleep(50 * time.Millisecond)
	if b.InUse() != 60 {
		t.Fatalf("small request jumped the queue: in use %d", b.InUse())
	}
	b.Release(60)
	if got := <-order; got != "big" {
		t.Fatalf("first served = %s, want big", got)
	}
	b.Release(80)
	if got := <-order; got != "small" || b.InUse() != 30 {
		t.Fatalf("second = %s in use %d", got, b.InUse())
	}
}

func TestByteBudgetCancelledWaiterLeavesQueue(t *testing.T) {
	b := metadata.NewByteBudget(100)
	if err := b.Acquire(context.Background(), 90); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Acquire(ctx, 50) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if err := b.Acquire(context.Background(), 10); err != nil || b.InUse() != 100 {
		t.Fatalf("queue blocked by a cancelled waiter: %v in use %d", err, b.InUse())
	}
}

func TestReadMessageRejectsKeepAliveFlood(t *testing.T) {
	var buf bytes.Buffer
	var zero [4]byte
	for i := 0; i < 65; i++ {
		buf.Write(zero[:])
	}
	if _, _, err := metadata.ReadMessage(&buf); err == nil {
		t.Fatal("expected error after >64 keep-alives")
	}
}

func serveCustomPeer(t *testing.T, fn func(net.Conn)) netip.AddrPort {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go fn(c)
		}
	}()
	ap := ln.Addr().(*net.TCPAddr).AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func doTestHandshake(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var hs [68]byte
	if _, err := io.ReadFull(c, hs[:]); err != nil {
		return
	}
	reply := hs
	reply[25] |= 0x10
	copy(reply[48:], "-FAKE0-000000000000")
	_, _ = c.Write(reply[:])
}

func TestFetchRejectsPaddedUTMetadataHeader(t *testing.T) {
	info, ih := bigInfo(t)
	addr := serveCustomPeer(t, func(c net.Conn) {
		defer c.Close()
		doTestHandshake(t, c)
		_ = metadata.WriteExtended(c, 0, map[string]any{
			"m":             map[string]any{"ut_metadata": int64(3)},
			"metadata_size": int64(len(info)),
		}, nil)
		id, payload, err := metadata.ReadMessage(c)
		if err != nil || id != 20 || len(payload) == 0 {
			return
		}
		// Send a piece message with a >1 KiB padded bencode header.
		_ = metadata.WriteExtended(c, 1, map[string]any{
			"msg_type": int64(1),
			"piece":    int64(0),
			"pad":      strings.Repeat("a", 2048),
		}, info[:16384])
		// Keep reading until the fetcher hangs up, so its outstanding piece
		// requests never hit a closed socket (which would read as ErrRefused).
		_, _ = io.Copy(io.Discard, c)
	})
	_, err := fetch(addr, ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestFetchRejectsExcessiveMessageFlood(t *testing.T) {
	_, ih := bigInfo(t)
	addr := serveCustomPeer(t, func(c net.Conn) {
		defer c.Close()
		doTestHandshake(t, c)
		var msg [5]byte
		binary.BigEndian.PutUint32(msg[:4], 1)
		msg[4] = 1 // choke
		for i := 0; i < 1100; i++ {
			if _, err := c.Write(msg[:]); err != nil {
				return
			}
		}
	})
	_, err := fetch(addr, ih, 5*time.Second)
	if !errors.Is(err, metadata.ErrRefused) {
		t.Fatalf("err = %v, want ErrRefused", err)
	}
}
