package probe

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/amanverasia/dht-tracker/internal/krpc"
)

func TestWalkFollowsLoopbackReferral(t *testing.T) {
	target := krpc.ID{0x80}
	near := listen(t, target, nil)
	referral := krpc.NodeInfo{ID: target, Addr: near}
	far := listen(t, krpc.ID{0}, []krpc.NodeInfo{referral, referral})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	report, err := walk(ctx, []krpc.NodeInfo{{Addr: far}}, target, true, 3)
	if err != nil {
		t.Fatal(err)
	}
	if report.Replies != 2 || report.Discovered != 1 || report.ClosestBits != 160 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.Events[0].Referrals != 1 || report.Events[1].Prefix != 160 {
		t.Fatalf("unexpected events: %+v", report.Events)
	}
	nearSlice := krpc.RingSlice(target)
	if report.Events[0].Slice == nil || *report.Events[0].Slice != 0 ||
		report.Events[1].Slice == nil || *report.Events[1].Slice != nearSlice ||
		report.Ring.Activity[0] != 1 || report.Ring.Activity[nearSlice] != 2 ||
		len(report.Ring.Chords) != 1 || report.Ring.Chords[0] != (Chord{From: 0, To: nearSlice}) {
		t.Fatalf("unexpected ring observations: %+v", report)
	}
	wire, err := json.Marshal(report)
	if err != nil || strings.Contains(string(wire), "127.0.0.1") {
		t.Fatalf("report should contain only coarse node positions: %v", err)
	}
	blocked, err := walk(ctx, []krpc.NodeInfo{{Addr: far}}, target, false, 3)
	if err != nil || len(blocked.Events) != 0 {
		t.Fatalf("loopback contacted by public walk: %+v, %v", blocked, err)
	}
}

func listen(t *testing.T, id krpc.ID, referrals []krpc.NodeInfo) netip.AddrPort {
	t.Helper()
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socket.Close() })
	go func() {
		var buf [2048]byte
		n, from, err := socket.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return
		}
		message, err := krpc.Parse(buf[:n])
		if err != nil || message.Q != "find_node" || !message.RO {
			t.Errorf("expected read-only find_node, got %v, %v", message, err)
			return
		}
		reply := krpc.Msg{T: "wrong-transaction", Y: "r", R: map[string]any{"id": id.Raw(), "nodes": ""}}
		wire, _ := reply.Encode()
		_, _ = socket.WriteToUDPAddrPort(wire, from)
		reply.T = message.T
		reply.R["nodes"] = krpc.EncodeNodes(referrals)
		wire, _ = reply.Encode()
		_, _ = socket.WriteToUDPAddrPort(wire, from)
	}()
	return socket.LocalAddr().(*net.UDPAddr).AddrPort()
}
