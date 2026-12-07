// Package metadata fetches torrent info dictionaries from peers using the
// extension protocol (BEP 10) and ut_metadata (BEP 9), and parses them.
package metadata

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/amanverasia/dht-tracker/observatory/internal/bencode"
)

const (
	msgExtended   = 20
	maxMessage    = 256 << 10
	maxKeepAlives = 64
)

// ReadMessage reads one length-prefixed peer-wire message, skipping
// keep-alives up to maxKeepAlives. Messages over 256 KiB are rejected before allocation.
func ReadMessage(r io.Reader) (byte, []byte, error) {
	var hdr [4]byte
	keepAlives := 0
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return 0, nil, err
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n == 0 {
			keepAlives++
			if keepAlives > maxKeepAlives {
				return 0, nil, fmt.Errorf("too many keep-alive messages")
			}
			continue
		}
		keepAlives = 0
		if n > maxMessage {
			return 0, nil, fmt.Errorf("peer message of %d bytes is too large", n)
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return 0, nil, err
		}
		return buf[0], buf[1:], nil
	}
}

// WriteExtended writes a BEP 10 extended message: bencoded d, then trailer.
func WriteExtended(w io.Writer, extID byte, d map[string]any, trailer []byte) error {
	body, err := bencode.Encode(d)
	if err != nil {
		return err
	}
	msg := make([]byte, 4, 6+len(body)+len(trailer))
	binary.BigEndian.PutUint32(msg, uint32(2+len(body)+len(trailer)))
	msg = append(msg, msgExtended, extID)
	msg = append(msg, body...)
	msg = append(msg, trailer...)
	_, err = w.Write(msg)
	return err
}
