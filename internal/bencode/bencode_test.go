package bencode

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecodeExamples(t *testing.T) {
	cases := []struct {
		in   string
		want any
	}{
		{"i42e", int64(42)},
		{"i-7e", int64(-7)},
		{"i0e", int64(0)},
		{"4:spam", "spam"},
		{"0:", ""},
		{"le", []any{}},
		{"l4:spami42ee", []any{"spam", int64(42)}},
		{"d3:bar4:spam3:fooi42ee", map[string]any{"bar": "spam", "foo": int64(42)}},
	}
	for _, c := range cases {
		got, err := Decode([]byte(c.in))
		if err != nil {
			t.Fatalf("Decode(%q): %v", c.in, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Decode(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	for _, in := range []string{
		"", "i", "ie", "i01e", "i-0e", "i+1e", "i1x2e", "5:abc", "l", "d1:a",
		"di1e1:ae", "x", "4:spamextra", "99999999999:a",
	} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("Decode(%q) succeeded, want error", in)
		}
	}
}

func TestDepthLimit(t *testing.T) {
	in := strings.Repeat("l", 100) + strings.Repeat("e", 100)
	if _, err := Decode([]byte(in)); err == nil {
		t.Fatal("expected nesting error")
	}
}

func TestEncodeSortsKeys(t *testing.T) {
	got, err := Encode(map[string]any{"foo": 42, "bar": "spam"})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "d3:bar4:spam3:fooi42ee" {
		t.Fatalf("got %q", got)
	}
}

func TestEncodeRejectsUnsupported(t *testing.T) {
	if _, err := Encode(3.14); err == nil {
		t.Fatal("expected error for float")
	}
}

func TestRoundTrip(t *testing.T) {
	v := map[string]any{
		"t": "aa", "y": "q", "q": "ping",
		"a": map[string]any{"id": strings.Repeat("\x00", 20)},
		"l": []any{int64(-1), "x", []any{}},
	}
	b, err := Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, v) {
		t.Fatalf("round trip: got %#v", got)
	}
}

func TestDecodePrefix(t *testing.T) {
	in := []byte("d8:msg_typei1e5:piecei0eeRAWBYTES")
	v, n, err := DecodePrefix(in)
	if err != nil {
		t.Fatal(err)
	}
	if string(in[n:]) != "RAWBYTES" {
		t.Fatalf("rest = %q", in[n:])
	}
	if v.(map[string]any)["msg_type"] != int64(1) {
		t.Fatalf("v = %#v", v)
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range []string{"d1:ai1ee", "l4:spame", "i-3e", "d1:ad2:id20:abcdefghij0123456789ee"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := Decode(b)
		if err != nil {
			return
		}
		out, err := Encode(v)
		if err != nil {
			t.Fatalf("re-encode: %v", err)
		}
		v2, err := Decode(out)
		if err != nil || !reflect.DeepEqual(v, v2) {
			t.Fatalf("unstable round trip: %v", err)
		}
	})
}
