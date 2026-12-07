package krpc

import (
	"errors"
	"fmt"

	"github.com/amanverasia/dht-tracker/internal/bencode"
)

var ErrMalformed = errors.New("krpc: malformed message")

// KRPC error codes and bounds (BEP 5).
const (
	ErrGeneric       = 201
	ErrServer        = 202
	ErrProtocol      = 203
	ErrMethodUnknown = 204

	MaxTransactionID = 64
	MaxMethodName    = 64
)

// Msg is one KRPC message. Exactly one of A (query), R (response) or E
// (error) is set, according to Y.
type Msg struct {
	T  string
	Y  string
	Q  string
	A  map[string]any
	R  map[string]any
	E  []any
	V  string
	RO bool
}

// Error is a KRPC error reply.
type Error struct {
	Code int64
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("krpc error %d: %s", e.Code, e.Msg) }

func Parse(b []byte) (*Msg, error) {
	v, err := bencode.Decode(b)
	if err != nil {
		return nil, err
	}
	d, ok := v.(map[string]any)
	if !ok {
		return nil, ErrMalformed
	}
	m := &Msg{}
	m.T, _ = d["t"].(string)
	m.Y, _ = d["y"].(string)
	m.V, _ = d["v"].(string)
	if ro, ok := d["ro"].(int64); ok && ro == 1 {
		m.RO = true
	}
	if m.T == "" || len(m.T) > MaxTransactionID {
		return nil, ErrMalformed
	}
	switch m.Y {
	case "q":
		m.Q, _ = d["q"].(string)
		m.A, _ = d["a"].(map[string]any)
		if m.Q == "" || len(m.Q) > MaxMethodName || m.A == nil {
			return nil, ErrMalformed
		}
	case "r":
		m.R, _ = d["r"].(map[string]any)
		if m.R == nil {
			return nil, ErrMalformed
		}
	case "e":
		m.E, _ = d["e"].([]any)
	default:
		return nil, ErrMalformed
	}
	return m, nil
}

func (m *Msg) Encode() ([]byte, error) {
	d := map[string]any{"t": m.T, "y": m.Y}
	if m.RO && m.Y == "q" {
		d["ro"] = int64(1)
	}
	if m.V != "" {
		d["v"] = m.V
	}
	switch m.Y {
	case "q":
		d["q"] = m.Q
		d["a"] = m.A
	case "r":
		d["r"] = m.R
	case "e":
		d["e"] = m.E
	}
	return bencode.Encode(d)
}

// SenderID returns the "id" from a query's arguments or a response's body.
func (m *Msg) SenderID() (ID, bool) {
	src := m.R
	if m.Y == "q" {
		src = m.A
	}
	s, _ := src["id"].(string)
	return IDFromString(s)
}

// Err returns the error carried by an "e" message.
func (m *Msg) Err() *Error {
	e := &Error{Code: ErrGeneric}
	if len(m.E) > 0 {
		if c, ok := m.E[0].(int64); ok {
			e.Code = c
		}
	}
	if len(m.E) > 1 {
		e.Msg, _ = m.E[1].(string)
	}
	return e
}

func Str(d map[string]any, k string) (string, bool) {
	s, ok := d[k].(string)
	return s, ok
}

func Int(d map[string]any, k string) (int64, bool) {
	n, ok := d[k].(int64)
	return n, ok
}

func List(d map[string]any, k string) ([]any, bool) {
	l, ok := d[k].([]any)
	return l, ok
}
