// Package dhttest provides a raw KRPC responder for tests.
package dhttest

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"testing"

	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

// Responder answers KRPC queries on 127.0.0.1. fn returns the "r" dict for a
// query ("id" is added for you), or nil to reply with error 204.
func Responder(t testing.TB, id krpc.ID, fn func(q *krpc.Msg) map[string]any) netip.AddrPort {
	t.Helper()
	return ResponderCode(t, id, func(q *krpc.Msg) (map[string]any, int64) {
		return fn(q), krpc.ErrMethodUnknown
	})
}

// ResponderAt is Responder listening on ip, e.g. another loopback address so
// that a test can exercise per-IP limits with more than one IP.
func ResponderAt(t testing.TB, ip netip.Addr, id krpc.ID, fn func(q *krpc.Msg) map[string]any) netip.AddrPort {
	t.Helper()
	return respond(t, ip, id, func(q *krpc.Msg) (map[string]any, int64) {
		return fn(q), krpc.ErrMethodUnknown
	})
}

// ResponderCode is Responder with a chosen error code: when fn returns a nil
// dict, the reply is a KRPC error with that code.
func ResponderCode(t testing.TB, id krpc.ID, fn func(q *krpc.Msg) (map[string]any, int64)) netip.AddrPort {
	t.Helper()
	return respond(t, netip.AddrFrom4([4]byte{127, 0, 0, 1}), id, fn)
}

// SkipIfUnbindable skips the test when err says ip cannot be bound on this
// host. Only 127.0.0.1 is loopback everywhere: Linux routes all of 127/8 to
// lo, but macOS needs each extra address added with ifconfig.
func SkipIfUnbindable(t testing.TB, ip netip.Addr, err error) {
	t.Helper()
	if err != nil && errors.Is(err, syscall.EADDRNOTAVAIL) {
		t.Skipf("cannot bind %s here (%v); add the loopback alias to run this test", ip, err)
	}
}

func respond(t testing.TB, ip netip.Addr, id krpc.ID, fn func(q *krpc.Msg) (map[string]any, int64)) netip.AddrPort {
	t.Helper()
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	SkipIfUnbindable(t, ip, err)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 65536)
		for {
			n, from, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			m, err := krpc.Parse(buf[:n])
			if err != nil || m.Y != "q" {
				continue
			}
			r, code := fn(m)
			reply := &krpc.Msg{T: m.T, Y: "e", E: []any{code, "error"}}
			if r != nil {
				r["id"] = id.Raw()
				reply = &krpc.Msg{T: m.T, Y: "r", R: r}
			}
			b, _ := reply.Encode()
			conn.WriteToUDPAddrPort(b, from)
		}
	}()
	ap := conn.LocalAddr().(*net.UDPAddr).AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}
