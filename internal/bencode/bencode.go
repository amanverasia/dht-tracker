// Package bencode implements the BitTorrent bencoding format.
//
// Byte strings decode to string, integers to int64, lists to []any and
// dictionaries to map[string]any.
package bencode

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
)

var ErrSyntax = errors.New("bencode: syntax error")

const maxDepth = 64

// Decode decodes exactly one value that must span all of data.
func Decode(data []byte) (any, error) {
	v, n, err := DecodePrefix(data)
	if err != nil {
		return nil, err
	}
	if n != len(data) {
		return nil, fmt.Errorf("%w: %d trailing bytes", ErrSyntax, len(data)-n)
	}
	return v, nil
}

// DecodePrefix decodes one value from the start of data and reports how many
// bytes it used. ut_metadata piece messages append raw bytes after a dict.
func DecodePrefix(data []byte) (any, int, error) {
	d := decoder{b: data}
	v, err := d.value(0)
	if err != nil {
		return nil, 0, err
	}
	return v, d.i, nil
}

type decoder struct {
	b []byte
	i int
}

func (d *decoder) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: nesting too deep", ErrSyntax)
	}
	if d.i >= len(d.b) {
		return nil, fmt.Errorf("%w: unexpected end", ErrSyntax)
	}
	switch c := d.b[d.i]; {
	case c == 'i':
		return d.integer()
	case c >= '0' && c <= '9':
		return d.str()
	case c == 'l':
		d.i++
		list := []any{}
		for {
			if d.i >= len(d.b) {
				return nil, fmt.Errorf("%w: unterminated list", ErrSyntax)
			}
			if d.b[d.i] == 'e' {
				d.i++
				return list, nil
			}
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
	case c == 'd':
		d.i++
		dict := map[string]any{}
		for {
			if d.i >= len(d.b) {
				return nil, fmt.Errorf("%w: unterminated dict", ErrSyntax)
			}
			if d.b[d.i] == 'e' {
				d.i++
				return dict, nil
			}
			if k := d.b[d.i]; k < '0' || k > '9' {
				return nil, fmt.Errorf("%w: dict key must be a string", ErrSyntax)
			}
			k, err := d.str()
			if err != nil {
				return nil, err
			}
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			dict[k] = v
		}
	default:
		return nil, fmt.Errorf("%w: unexpected byte %q", ErrSyntax, c)
	}
}

func (d *decoder) integer() (any, error) {
	end := bytes.IndexByte(d.b[d.i+1:], 'e')
	if end < 0 {
		return nil, fmt.Errorf("%w: unterminated integer", ErrSyntax)
	}
	s := string(d.b[d.i+1 : d.i+1+end])
	if s == "" || s[0] == '+' || s == "-0" || (len(s) > 1 && s[0] == '0') || (len(s) > 2 && s[:2] == "-0") {
		return nil, fmt.Errorf("%w: invalid integer %q", ErrSyntax, s)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid integer %q", ErrSyntax, s)
	}
	d.i += end + 2
	return n, nil
}

func (d *decoder) str() (string, error) {
	colon := bytes.IndexByte(d.b[d.i:], ':')
	if colon < 1 || colon > 10 {
		return "", fmt.Errorf("%w: invalid string length", ErrSyntax)
	}
	n, err := strconv.Atoi(string(d.b[d.i : d.i+colon]))
	if err != nil || n < 0 {
		return "", fmt.Errorf("%w: invalid string length", ErrSyntax)
	}
	start := d.i + colon + 1
	if n > len(d.b)-start {
		return "", fmt.Errorf("%w: string overruns input", ErrSyntax)
	}
	d.i = start + n
	return string(d.b[start:d.i]), nil
}

// Encode bencodes v. Dictionary keys are written in sorted order.
func Encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := encode(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encode(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case string:
		buf.WriteString(strconv.Itoa(len(x)))
		buf.WriteByte(':')
		buf.WriteString(x)
	case []byte:
		buf.WriteString(strconv.Itoa(len(x)))
		buf.WriteByte(':')
		buf.Write(x)
	case int:
		fmt.Fprintf(buf, "i%de", x)
	case int64:
		fmt.Fprintf(buf, "i%de", x)
	case []any:
		buf.WriteByte('l')
		for _, e := range x {
			if err := encode(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	case []string:
		buf.WriteByte('l')
		for _, e := range x {
			if err := encode(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('d')
		for _, k := range keys {
			if err := encode(buf, k); err != nil {
				return err
			}
			if err := encode(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	default:
		return fmt.Errorf("bencode: unsupported type %T", v)
	}
	return nil
}
