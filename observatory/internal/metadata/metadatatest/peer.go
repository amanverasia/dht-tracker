// Package metadatatest runs a fake BitTorrent peer that serves one info dict.
package metadatatest

import (
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
	"github.com/amanverasia/dht-tracker/observatory/internal/metadata"
)

type Mode int

const (
	Good      Mode = iota // serve the metadata correctly
	Corrupt               // flip a byte in every piece
	Reject                // reject every piece request
	Silent                // never answer the handshake
	HugeSize              // advertise a 64 MiB metadata_size
	Oversized             // send a 1 MiB message after the handshake
)

const theirUTMetadata = 3

// Serve starts a fake peer on 127.0.0.1 and returns its address.
func Serve(t testing.TB, info []byte, mode Mode) netip.AddrPort {
	t.Helper()
	size := int64(len(info))
	if mode == HugeSize {
		size = 64 << 20
	}
	return serve(t, info, mode, size)
}

// ServeSize is Serve in Good mode, but advertising claimed as metadata_size.
func ServeSize(t testing.TB, info []byte, claimed int64) netip.AddrPort {
	t.Helper()
	return serve(t, info, Good, claimed)
}

func serve(t testing.TB, info []byte, mode Mode, size int64) netip.AddrPort {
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
			go handle(c, info, mode, size)
		}
	}()
	ap := ln.Addr().(*net.TCPAddr).AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func handle(c net.Conn, info []byte, mode Mode, size int64) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var hs [68]byte
	if _, err := io.ReadFull(c, hs[:]); err != nil {
		return
	}
	if mode == Silent {
		io.Copy(io.Discard, c)
		return
	}
	reply := hs
	reply[25] |= 0x10
	copy(reply[48:], "-FAKE0-000000000000")
	if _, err := c.Write(reply[:]); err != nil {
		return
	}
	if mode == Oversized {
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], 1<<20)
		c.Write(hdr[:])
		c.Write(make([]byte, 1<<20))
		return
	}
	metadata.WriteExtended(c, 0, map[string]any{"m": map[string]any{"ut_metadata": int64(theirUTMetadata)}, "metadata_size": size}, nil)

	var peerUT int64 = -1
	for {
		id, payload, err := metadata.ReadMessage(c)
		if err != nil {
			return
		}
		if id != 20 || len(payload) == 0 {
			continue
		}
		if payload[0] == 0 {
			v, _ := bencode.Decode(payload[1:])
			if d, ok := v.(map[string]any); ok {
				if m, ok := d["m"].(map[string]any); ok {
					peerUT, _ = m["ut_metadata"].(int64)
				}
			}
			continue
		}
		if payload[0] != theirUTMetadata || peerUT <= 0 {
			continue
		}
		v, _, err := bencode.DecodePrefix(payload[1:])
		if err != nil {
			return
		}
		piece, _ := v.(map[string]any)["piece"].(int64)
		if mode == Reject {
			metadata.WriteExtended(c, byte(peerUT), map[string]any{"msg_type": int64(2), "piece": piece}, nil)
			continue
		}
		start := int(piece) * 16384
		if start >= len(info) {
			continue
		}
		data := append([]byte(nil), info[start:min(start+16384, len(info))]...)
		if mode == Corrupt {
			data[0] ^= 0xff
		}
		metadata.WriteExtended(c, byte(peerUT), map[string]any{"msg_type": int64(1), "piece": piece, "total_size": int64(len(info))}, data)
	}
}
