package api

import (
	"context"
	"strings"
	"testing"
	"time"
)

// More than four ordinary tabs/devices can share one public address.
func TestWebSocketAllowsSeveralTabsOnSharedNetwork(t *testing.T) {
	srv, _ := newTestServer(t, 100)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	for i := 0; i < 8; i++ {
		conn, _, err := dialAs(ctx, wsURL, "198.51.100.88")
		if err != nil {
			t.Fatalf("tab %d sharing a public address: %v", i+1, err)
		}
		defer conn.CloseNow()
		if _, _, err := conn.Read(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// A tunnel may keep accepting outbound frames after a browser disappears.
// Only the browser's pong proves the connection is still useful. A silent
// reader must lose its slot while a responsive viewer keeps receiving data.
func TestHeartbeatReleasesUnresponsiveViewer(t *testing.T) {
	srv, hub := newTestServer(t, 100)
	hub.pingInterval = 50 * time.Millisecond
	hub.pingTimeout = 250 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	const key = "198.51.100.89"
	silent, _, err := dialAs(ctx, wsURL, key)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.CloseNow()
	if _, _, err := silent.Read(ctx); err != nil {
		t.Fatal(err)
	}
	// Stop reading: TCP still accepts frames, but no pong will come back.
	active, _, err := dialAs(ctx, wsURL, key)
	if err != nil {
		t.Fatal(err)
	}
	defer active.CloseNow()
	if _, _, err := active.Read(ctx); err != nil {
		t.Fatal(err)
	}
	readErr := make(chan error, 1)
	received := make(chan struct{}, 1)
	go func() {
		for {
			if _, _, err := active.Read(ctx); err != nil {
				readErr <- err
				return
			}
			select {
			case received <- struct{}{}:
			default:
			}
		}
	}()
	// Keep writes flowing, as the production aggregator does. Traffic alone
	// must not keep a connection with no responding browser alive forever.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for hub.visitorCount(key) != 1 || hub.Count() != 1 {
		select {
		case <-ctx.Done():
			t.Fatal("silent viewer retained its socket slot")
		case err := <-readErr:
			t.Fatalf("responsive viewer disconnected: %v", err)
		case <-tick.C:
			hub.Broadcast([]byte(`{"type":"delta"}`))
		}
	}
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal("responsive viewer received no updates")
	}
	// Reconnect immediately using the released visitor slot.
	replacement, _, err := dialAs(ctx, wsURL, key)
	if err != nil {
		t.Fatalf("released slot could not be reused: %v", err)
	}
	replacement.CloseNow()
}
