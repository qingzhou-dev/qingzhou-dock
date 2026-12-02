package discovery

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestUDPResponderRepliesToProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, err := StartUDPResponder(ctx, 0, 8090, func(context.Context) bool {
		return true
	})
	if err != nil {
		t.Fatalf("StartUDPResponder failed: %v", err)
	}

	udpAddr := addr.(*net.UDPAddr)
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{
		IP:   net.ParseIP("127.0.0.1"),
		Port: udpAddr.Port,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte("IGNORED_NOISE")); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte(ProbeMagic)); err != nil {
		t.Fatal(err)
	}

	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("expected UDP discovery response: %v", err)
	}

	var ann Announcement
	if err := json.Unmarshal(buf[:n], &ann); err != nil {
		t.Fatalf("invalid JSON response %q: %v", string(buf[:n]), err)
	}
	if ann.Service != "qingzhou-dock" {
		t.Fatalf("expected service qingzhou-dock, got %q", ann.Service)
	}
	if ann.HTTPPort != 8090 || ann.DiscoveryPort != udpAddr.Port {
		t.Fatalf("unexpected ports in announcement: %+v", ann)
	}
	if !ann.NeedsSetup {
		t.Fatalf("expected needs_setup=true, got %+v", ann)
	}
}
