package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type client struct {
	send chan []byte
}

// wsPerVisitor caps the sockets one visitor (an IP, or an IPv6 /64) may
// hold at once, so one machine cannot fill the global cap by itself.
// Allow several tabs/devices behind the same household or carrier NAT.
const wsPerVisitor = 16

// Hub fans live frames out to WebSocket viewers. Broadcast never blocks:
// a viewer whose buffer is full is disconnected.
type Hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
	tty     map[*client]struct{}
	max     int
	// perKey counts open sockets per visitor key. Keys live only in memory
	// and are deleted when their last socket closes.
	perKey map[string]int
	// Ping the browser itself: successful writes to a tunnel do not prove
	// that the viewer is still there. Unanswered pings release its slot.
	pingInterval time.Duration
	pingTimeout  time.Duration
}

func NewHub(max int) *Hub {
	return &Hub{clients: map[*client]struct{}{}, tty: map[*client]struct{}{}, max: max, perKey: map[string]int{},
		pingInterval: 30 * time.Second, pingTimeout: 10 * time.Second}
}

func (h *Hub) visitorCount(key string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.perKey[key]
}

func (h *Hub) release(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.perKey[key] <= 1 {
		delete(h.perKey, key)
	} else {
		h.perKey[key]--
	}
}

func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *Hub) Broadcast(frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range []map[*client]struct{}{h.clients, h.tty} {
		for c := range m {
			select {
			case c.send <- frame:
			default:
				delete(m, c)
				close(c.send)
			}
		}
	}
}

// CloseAll disconnects every viewer and terminal stream (used on shutdown).
func (h *Hub) CloseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range []map[*client]struct{}{h.clients, h.tty} {
		for c := range m {
			delete(m, c)
			close(c.send)
		}
	}
}

func (h *Hub) removeFrom(m map[*client]struct{}, c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := m[c]; ok {
		delete(m, c)
		close(c.send)
	}
}

func (h *Hub) remove(c *client) { h.removeFrom(h.clients, c) }

func (h *Hub) subscribe() (<-chan []byte, func()) {
	c := &client{send: make(chan []byte, 16)}
	h.mu.Lock()
	h.tty[c] = struct{}{}
	h.mu.Unlock()
	return c.send, func() { h.removeFrom(h.tty, c) }
}

// serve upgrades the request, sends initial, then streams broadcasts. key
// identifies the visitor for the per-visitor socket cap.
func (h *Hub) serve(w http.ResponseWriter, r *http.Request, key string, initial []byte) {
	c := &client{send: make(chan []byte, 16)}
	h.mu.Lock()
	if len(h.clients) >= h.max {
		h.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "too many live viewers; poll /api/live instead", http.StatusServiceUnavailable)
		return
	}
	if h.perKey[key] >= wsPerVisitor {
		h.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "60")
		http.Error(w, "too many live connections from your network", http.StatusTooManyRequests)
		return
	}
	h.clients[c] = struct{}{}
	h.perKey[key]++
	h.mu.Unlock()
	defer h.release(key)
	defer h.remove(c)

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Every viewer gets the same bytes, and compressing them once per
		// viewer costs CPU linear in viewers. The once-a-second deltas are
		// small, so only messages of at least 16 KiB (the full state frame a
		// viewer receives once on connecting, which the per-visitor connect
		// limit bounds) are compressed. No-context-takeover keeps per-socket
		// memory flat.
		CompressionMode:      websocket.CompressionNoContextTakeover,
		CompressionThreshold: 16 << 10,
		OriginPatterns:       []string{"localhost:*", "127.0.0.1:*"},
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := conn.CloseRead(r.Context())
	write := func(b []byte) error {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	if err := write(initial); err != nil {
		return
	}
	heartbeat := time.NewTicker(h.pingInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			pctx, cancel := context.WithTimeout(ctx, h.pingTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		case f, ok := <-c.send:
			if !ok {
				conn.Close(websocket.StatusPolicyViolation, "too slow")
				return
			}
			if err := write(f); err != nil {
				return
			}
		}
	}
}
