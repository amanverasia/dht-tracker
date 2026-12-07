// Package clientid turns the KRPC "v" field into a display name.
// "v" is conventionally a 2-byte client code plus 2 version bytes. Clients
// encode the version bytes inconsistently, so only the name is returned.
package clientid

var names = map[string]string{
	"LT": "libtorrent", "UT": "µTorrent", "UM": "µTorrent Mac", "TR": "Transmission",
	"AZ": "Vuze", "BT": "BitTorrent", "WW": "WebTorrent", "KT": "KTorrent",
	"ML": "MLDonkey", "BC": "BitComet", "XL": "Xunlei", "DV": "dhtviz",
	// Azureus-style codes from BEP 20 and libtorrent's client table.
	"qB": "qBittorrent", "DE": "Deluge", "A2": "aria2", "FD": "Free Download Manager",
	"TL": "Tribler", "SD": "Thunder", "QD": "QQDownload", "MO": "MonoTorrent",
	"lt": "libtorrent (rTorrent)", "Az": "Vuze", "ml": "MLDonkey", "SZ": "Shareaza", "RS": "Rufus",
}

func Decode(v string) string {
	if len(v) < 2 {
		return "unknown"
	}
	code := v[:2]
	name, ok := names[code]
	if !ok {
		for i := 0; i < 2; i++ {
			if c := code[i]; c < '!' || c > '~' {
				return "unknown"
			}
		}
		// The code is remote input that ends up in labels and markup, so
		// only letters and digits are kept.
		b := []byte(code)
		for i, c := range b {
			if (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
				b[i] = '?'
			}
		}
		return "other (" + string(b) + ")"
	}
	return name
}
