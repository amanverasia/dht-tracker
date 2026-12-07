package clientid

import "testing"

func TestDecode(t *testing.T) {
	cases := map[string]string{
		"LT\x01\x02": "libtorrent",
		"UT":         "µTorrent",
		"TR\x03\x00": "Transmission",
		"qB\x04\x05": "qBittorrent",
		"DE\x00\x00": "Deluge",
		"A2\x01\x00": "aria2",
		"lt\x0d\x00": "libtorrent (rTorrent)",
		"Az\x00\x01": "Vuze",
		"ml\x00\x01": "MLDonkey",
		"ZZ\x00\x01": "other (ZZ)",
		"\x00\x01ab": "unknown",
		"":           "unknown",
		"L":          "unknown",
	}
	for in, want := range cases {
		if got := Decode(in); got != want {
			t.Errorf("Decode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDecodeSanitisesUnknownCodes(t *testing.T) {
	for in, want := range map[string]string{
		`<"x`: "other (??)",
		"a>":  "other (a?)",
		"9Z":  "other (9Z)",
	} {
		if got := Decode(in); got != want {
			t.Errorf("Decode(%q) = %q, want %q", in, got, want)
		}
	}
}
