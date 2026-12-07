package krpc

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestParseBEP5Examples(t *testing.T) {
	q, err := Parse([]byte("d1:ad2:id20:abcdefghij0123456789e1:q4:ping1:t2:aa1:y1:qe"))
	if err != nil {
		t.Fatal(err)
	}
	if q.Y != "q" || q.Q != "ping" || q.T != "aa" {
		t.Fatalf("query = %+v", q)
	}
	id, ok := q.SenderID()
	if !ok || string(id[:]) != "abcdefghij0123456789" {
		t.Fatalf("sender = %x %v", id, ok)
	}

	r, err := Parse([]byte("d1:rd2:id20:mnopqrstuvwxyz123456e1:t2:aa1:y1:re"))
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := r.SenderID(); string(id[:]) != "mnopqrstuvwxyz123456" {
		t.Fatalf("response sender = %q", id[:])
	}

	e, err := Parse([]byte("d1:eli201e23:A Generic Error Ocurrede1:t2:aa1:y1:ee"))
	if err != nil {
		t.Fatal(err)
	}
	if ke := e.Err(); ke.Code != ErrGeneric || ke.Msg != "A Generic Error Ocurred" {
		t.Fatalf("err = %+v", ke)
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{
		"i1e",             // not a dict
		"d1:t2:aa1:y1:qe", // query without q/a
		"d1:t2:aa1:y1:re", // response without r
		"d1:t2:aa1:y1:ze", // unknown y
		"d1:rd2:id20:mnopqrstuvwxyz123456e1:y1:re", // missing t
		"d1:ad2:id20:abcdefghij0123456789e1:q4:ping1:t65:" + strings.Repeat("x", 65) + "1:y1:qe",
		"d1:ad2:id20:abcdefghij0123456789e1:q65:" + strings.Repeat("q", 65) + "1:t2:aa1:y1:qe",
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) succeeded", in)
		}
	}
	maxTok := strings.Repeat("t", MaxTransactionID)
	if m, err := Parse([]byte("d1:ad2:id20:abcdefghij0123456789e1:q4:ping1:t64:" + maxTok + "1:y1:qe")); err != nil || m.T != maxTok {
		t.Fatalf("Parse max transaction ID failed: %v", err)
	}
}

func TestSenderIDWrongLength(t *testing.T) {
	m, err := Parse([]byte("d1:ad2:id3:abce1:q4:ping1:t2:aa1:y1:qe"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.SenderID(); ok {
		t.Fatal("3-byte id accepted")
	}
}

func TestMsgRoundTrip(t *testing.T) {
	id := RandomID()
	m := &Msg{T: "xy", Y: "q", Q: "sample_infohashes", V: "DV\x00\x01",
		A: map[string]any{"id": id.Raw(), "target": RandomID().Raw()}}
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Q != "sample_infohashes" || got.V != "DV\x00\x01" || got.T != "xy" {
		t.Fatalf("got %+v", got)
	}
	if sid, _ := got.SenderID(); sid != id {
		t.Fatal("id mismatch")
	}
}

func TestErrorIsError(t *testing.T) {
	var err error = &Error{Code: ErrMethodUnknown, Msg: "method unknown"}
	var ke *Error
	if !errors.As(err, &ke) || ke.Code != 204 {
		t.Fatal("errors.As failed")
	}
}

func TestCompactNodesRoundTrip(t *testing.T) {
	in := []NodeInfo{
		{ID: RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:6881")},
		{ID: RandomID(), Addr: netip.MustParseAddrPort("[::1]:6881")}, // IPv6 is skipped
		{ID: RandomID(), Addr: netip.MustParseAddrPort("5.6.7.8:51413")},
	}
	s := EncodeNodes(in)
	if len(s) != 52 {
		t.Fatalf("len = %d, want 52", len(s))
	}
	out, err := DecodeNodes(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0] != in[0] || out[1] != in[2] {
		t.Fatalf("out = %+v", out)
	}
	if _, err := DecodeNodes(strings.Repeat("x", 27)); err == nil {
		t.Fatal("bad length accepted")
	}
}

func TestDecodeNodesSkipsPortZero(t *testing.T) {
	s := EncodeNodes([]NodeInfo{{ID: RandomID(), Addr: netip.MustParseAddrPort("1.2.3.4:0")}})
	out, err := DecodeNodes(s)
	if err != nil || len(out) != 0 {
		t.Fatalf("out = %v err = %v", out, err)
	}
}

func TestPeers(t *testing.T) {
	p := netip.MustParseAddrPort("9.8.7.6:1234")
	enc, ok := EncodePeer(p)
	if !ok {
		t.Fatal("ipv4 peer not encoded")
	}
	got := DecodePeers([]any{enc, "short", int64(5)})
	if len(got) != 1 || got[0] != p {
		t.Fatalf("got %v", got)
	}
	if s, ok := EncodePeer(netip.MustParseAddrPort("[2001:db8::1]:80")); ok || s != "" {
		t.Fatal("ipv6 peer encoded")
	}
	if _, ok := EncodePeer(netip.AddrPort{}); ok {
		t.Fatal("zero addr encoded")
	}
}

func TestRoutableAndAllowed(t *testing.T) {
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "::ffff:9.9.9.9"} {
		if !Routable(netip.MustParseAddr(s)) {
			t.Errorf("%s should be routable", s)
		}
	}
	for _, s := range []string{"0.1.2.3", "10.0.0.1", "100.64.0.1", "127.0.0.1", "169.254.1.1", "172.16.5.4",
		"192.0.2.1", "192.168.1.1", "198.18.0.1", "198.51.100.1", "203.0.113.9", "224.0.0.1", "240.0.0.1",
		"255.255.255.255", "::1", "2001:db8::1"} {
		if Routable(netip.MustParseAddr(s)) {
			t.Errorf("%s should not be routable", s)
		}
	}
	pub := netip.MustParseAddrPort("1.1.1.1:6881")
	priv := netip.MustParseAddrPort("192.168.1.1:6881")
	if !Allowed(pub, false) || Allowed(priv, false) || !Allowed(priv, true) {
		t.Fatal("allowed filter wrong")
	}
	if Allowed(netip.MustParseAddrPort("1.1.1.1:0"), true) || Allowed(netip.AddrPort{}, true) {
		t.Fatal("port 0 / invalid allowed")
	}
}

func TestCloserAndPrefix(t *testing.T) {
	var target, a, b ID
	a[0] = 0x01 // distance 0x01...
	b[0] = 0x80 // distance 0x80...
	if !Closer(target, a, b) || Closer(target, b, a) {
		t.Fatal("Closer wrong")
	}
	if Closer(target, a, a) {
		t.Fatal("equal distance must not be closer")
	}
	if CommonPrefixLen(target, a) != 7 || CommonPrefixLen(target, b) != 0 || CommonPrefixLen(a, a) != 160 {
		t.Fatal("CommonPrefixLen wrong")
	}
}

func TestParseHexID(t *testing.T) {
	id := RandomID()
	got, err := ParseHexID(id.String())
	if err != nil || got != id {
		t.Fatal("hex round trip failed")
	}
	if _, err := ParseHexID("abc"); err == nil {
		t.Fatal("short hex accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("d1:ad2:id20:abcdefghij0123456789e1:q4:ping1:t2:aa1:y1:qe"))
	f.Add([]byte("d1:eli201e23:A Generic Error Ocurrede1:t2:aa1:y1:ee"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Parse(b)
		if err != nil {
			return
		}
		m.SenderID()
		m.Err()
		if s, ok := Str(m.R, "nodes"); ok {
			DecodeNodes(s)
		}
		if l, ok := List(m.R, "values"); ok {
			DecodePeers(l)
		}
	})
}

// FuzzCompact checks that decoding untrusted compact node and peer strings
// never panics and that whatever decodes re-encodes to the same bytes.
func FuzzCompact(f *testing.F) {
	f.Add(strings.Repeat("a", 26))
	f.Add(strings.Repeat("\x00", 26))
	f.Add("abc")
	f.Add("abcdef")
	f.Fuzz(func(t *testing.T, s string) {
		if nodes, err := DecodeNodes(s); err == nil {
			for _, n := range nodes {
				if n.Addr.Port() == 0 || !n.Addr.Addr().Is4() {
					t.Fatalf("bad decoded node %v", n)
				}
			}
			// Port-zero entries are dropped, so only compare when none were.
			if len(nodes)*26 == len(s) && EncodeNodes(nodes) != s {
				t.Fatal("nodes do not round-trip")
			}
		}
		for _, p := range DecodePeers([]any{s, 7, []any{}}) {
			if enc, ok := EncodePeer(p); !ok || len(s) != 6 || enc != s {
				t.Fatalf("peer %v does not round-trip", p)
			}
		}
	})
}
