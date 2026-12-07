package metadata

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

var (
	ErrRefused = errors.New("metadata: peer refused")
	ErrTimeout = errors.New("metadata: timeout")
	ErrInvalid = errors.New("metadata: invalid metadata")
	ErrNoPeers = errors.New("metadata: no peers")
)

const (
	// MaxMetadataSize caps the info dictionary size a peer may claim. Real
	// info dicts rarely exceed 1 MiB.
	MaxMetadataSize     = 4 << 20
	pieceSize           = 16 << 10
	ourUTMetadata       = 1
	maxUTMetadataHeader = 1024
	maxExchangeMessages = 1024
)

// FetchPeer downloads infohash's info dictionary from one peer and verifies
// that it hashes to infohash.
func FetchPeer(ctx context.Context, addr netip.AddrPort, ih krpc.ID, peerID [20]byte, timeout time.Duration) ([]byte, error) {
	return fetchPeer(ctx, addr, ih, peerID, timeout, nil)
}

// fetchPeer is FetchPeer with the piece buffers counted against budget
// (nil means unlimited).
func fetchPeer(ctx context.Context, addr netip.AddrPort, ih krpc.ID, peerID [20]byte, timeout time.Duration, budget *ByteBudget) ([]byte, error) {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		if isTimeout(err) {
			return nil, ErrTimeout
		}
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()

	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	info, err := exchange(ctx, conn, ih, peerID, budget)
	if err != nil && (isTimeout(err) || errors.Is(err, context.DeadlineExceeded)) {
		return nil, ErrTimeout
	}
	return info, err
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func refused(err error) error { return fmt.Errorf("%w: %w", ErrRefused, err) }

func exchange(ctx context.Context, rw io.ReadWriter, ih krpc.ID, peerID [20]byte, budget *ByteBudget) ([]byte, error) {
	hs := make([]byte, 0, 68)
	hs = append(hs, 19)
	hs = append(hs, "BitTorrent protocol"...)
	var reserved [8]byte
	reserved[5] = 0x10 // extension protocol
	hs = append(hs, reserved[:]...)
	hs = append(hs, ih[:]...)
	hs = append(hs, peerID[:]...)
	if _, err := rw.Write(hs); err != nil {
		return nil, refused(err)
	}
	var resp [68]byte
	if _, err := io.ReadFull(rw, resp[:]); err != nil {
		return nil, refused(err)
	}
	if resp[0] != 19 || string(resp[1:20]) != "BitTorrent protocol" {
		return nil, fmt.Errorf("%w: bad handshake", ErrRefused)
	}
	if resp[25]&0x10 == 0 {
		return nil, fmt.Errorf("%w: no extension protocol", ErrRefused)
	}
	if !bytes.Equal(resp[28:48], ih[:]) {
		return nil, fmt.Errorf("%w: infohash mismatch", ErrRefused)
	}
	if err := WriteExtended(rw, 0, map[string]any{"m": map[string]any{"ut_metadata": int64(ourUTMetadata)}, "v": "dhtviz"}, nil); err != nil {
		return nil, refused(err)
	}

	var (
		size   int
		pieces [][]byte
		got    int
		msgs   int
	)
	for {
		msgs++
		if msgs > maxExchangeMessages {
			return nil, fmt.Errorf("%w: too many peer messages", ErrRefused)
		}
		id, payload, err := ReadMessage(rw)
		if err != nil {
			return nil, refused(err)
		}
		if id != msgExtended || len(payload) == 0 {
			continue
		}
		switch payload[0] {
		case 0: // their extension handshake
			if pieces != nil {
				continue
			}
			v, err := bencode.Decode(payload[1:])
			d, ok := v.(map[string]any)
			if err != nil || !ok {
				return nil, fmt.Errorf("%w: bad extension handshake", ErrRefused)
			}
			m, _ := d["m"].(map[string]any)
			utid, ok := m["ut_metadata"].(int64)
			if !ok || utid <= 0 || utid > 255 {
				return nil, fmt.Errorf("%w: no ut_metadata", ErrRefused)
			}
			sz, _ := d["metadata_size"].(int64)
			if sz <= 0 || sz > MaxMetadataSize {
				return nil, fmt.Errorf("%w: metadata_size %d", ErrInvalid, sz)
			}
			if budget != nil {
				if err := budget.Acquire(ctx, sz); err != nil {
					if ctx.Err() != nil {
						return nil, fmt.Errorf("%w: waiting for buffer budget", ErrTimeout)
					}
					return nil, refused(err)
				}
				defer budget.Release(sz)
			}
			size = int(sz)
			pieces = make([][]byte, (size+pieceSize-1)/pieceSize)
			for i := range pieces {
				if err := WriteExtended(rw, byte(utid), map[string]any{"msg_type": int64(0), "piece": int64(i)}, nil); err != nil {
					return nil, refused(err)
				}
			}
		case ourUTMetadata:
			if pieces == nil {
				continue
			}
			if len(payload[1:]) > maxUTMetadataHeader+pieceSize {
				return nil, fmt.Errorf("%w: oversized ut_metadata message", ErrInvalid)
			}
			v, n, err := bencode.DecodePrefix(payload[1:])
			d, ok := v.(map[string]any)
			if err != nil || !ok {
				return nil, fmt.Errorf("%w: bad ut_metadata message", ErrInvalid)
			}
			if n > maxUTMetadataHeader {
				return nil, fmt.Errorf("%w: oversized ut_metadata header", ErrInvalid)
			}
			mt, _ := d["msg_type"].(int64)
			pi, _ := d["piece"].(int64)
			switch mt {
			case 1:
				if pi < 0 || int(pi) >= len(pieces) {
					return nil, fmt.Errorf("%w: piece %d out of range", ErrInvalid, pi)
				}
				data := payload[1+n:]
				want := pieceSize
				if int(pi) == len(pieces)-1 {
					want = size - pieceSize*(len(pieces)-1)
				}
				if len(data) != want {
					return nil, fmt.Errorf("%w: piece %d is %d bytes, want %d", ErrInvalid, pi, len(data), want)
				}
				if pieces[pi] == nil {
					cp := make([]byte, len(data))
					copy(cp, data)
					pieces[pi] = cp
					got++
				}
				if got == len(pieces) {
					info := bytes.Join(pieces, nil)
					if sha1.Sum(info) != [20]byte(ih) {
						return nil, fmt.Errorf("%w: hash mismatch", ErrInvalid)
					}
					return info, nil
				}
			case 2:
				return nil, fmt.Errorf("%w: peer rejected piece %d", ErrRefused, pi)
			}
		}
	}
}

// Fetcher tries several peers at once and returns the first verified result.
type Fetcher struct {
	PeerID      [20]byte
	PeerTimeout time.Duration
	Total       time.Duration
	MaxPeers    int // <= 0 means defaultMaxPeers
	// AllowPrivate permits private, loopback and reserved peer addresses.
	// Off in production so the DHT cannot steer us at internal hosts.
	AllowPrivate bool
	// Budget, when set, caps the piece-buffer bytes held across all of this
	// fetcher's concurrent fetches.
	Budget *ByteBudget
	// Dials, when set, limits dials per peer address and per network across
	// all of this fetcher's fetches. Non-public addresses (AllowPrivate,
	// tests) are exempt.
	Dials *DialLimiter

	dialsRefused atomic.Uint64
}

// minPeerPort is the lowest peer port we dial. Peers listing well-known
// service ports are almost always someone steering us at a victim.
const minPeerPort = 1024

// DialsRefused counts peers skipped because of the port rule or the dial limits.
func (f *Fetcher) DialsRefused() uint64 { return f.dialsRefused.Load() }

// HoldForParse reserves budget for decoding raw, whose decoded form is far
// larger than its bytes, and returns the release func. Without a Budget it
// does nothing. The reservation is clamped to the whole budget.
func (f *Fetcher) HoldForParse(ctx context.Context, rawLen int) (release func(), err error) {
	if f.Budget == nil {
		return func() {}, nil
	}
	n := min(int64(rawLen)*parseAmplification, f.Budget.Cap())
	if err := f.Budget.Acquire(ctx, n); err != nil {
		return nil, err
	}
	return func() { f.Budget.Release(n) }, nil
}

// parseAmplification is how many bytes of heap decoding one byte of info
// dictionary can take (a map and boxed values per file entry).
const parseAmplification = 12

const (
	defaultMaxPeers    = 5
	defaultPeerTimeout = 10 * time.Second
	defaultTotal       = 30 * time.Second
)

func NewFetcher() *Fetcher {
	f := &Fetcher{PeerTimeout: defaultPeerTimeout, Total: defaultTotal, MaxPeers: defaultMaxPeers,
		Dials: NewDialLimiter(defaultDialsPerIP, defaultDialsPerNet)}
	copy(f.PeerID[:], "-DV0001-")
	rand.Read(f.PeerID[8:])
	return f
}

func (f *Fetcher) Fetch(ctx context.Context, ih krpc.ID, peers []netip.AddrPort) ([]byte, error) {
	maxPeers, total, peerTimeout := f.MaxPeers, f.Total, f.PeerTimeout
	if maxPeers <= 0 {
		maxPeers = defaultMaxPeers
	}
	if total <= 0 {
		total = defaultTotal
	}
	if peerTimeout <= 0 {
		peerTimeout = defaultPeerTimeout
	}
	usable := make([]netip.AddrPort, 0, min(len(peers), maxPeers))
	for _, p := range peers {
		if len(usable) == maxPeers {
			break
		}
		if !krpc.Allowed(p, f.AllowPrivate) {
			continue
		}
		if p.Port() < minPeerPort {
			f.dialsRefused.Add(1)
			continue
		}
		// Only public addresses count against the dial limits.
		if krpc.Allowed(p, false) && !f.Dials.Allow(p.Addr(), time.Now()) {
			f.dialsRefused.Add(1)
			continue
		}
		usable = append(usable, p)
	}
	peers = usable
	if len(peers) == 0 {
		return nil, ErrNoPeers
	}
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	type result struct {
		info []byte
		err  error
	}
	ch := make(chan result, len(peers))
	for _, p := range peers {
		go func() {
			info, err := fetchPeer(ctx, p, ih, f.PeerID, peerTimeout, f.Budget)
			ch <- result{info, err}
		}()
	}
	var errs []error
	for range peers {
		r := <-ch
		if r.err == nil {
			return r.info, nil
		}
		errs = append(errs, r.err)
	}
	return nil, worst(errs)
}

// worst picks the most informative failure: invalid > timeout > refused.
func worst(errs []error) error {
	for _, target := range []error{ErrInvalid, ErrTimeout} {
		for _, e := range errs {
			if errors.Is(e, target) {
				return e
			}
		}
	}
	return errs[0]
}
