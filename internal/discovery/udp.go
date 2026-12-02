package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	// DefaultPort is the UDP port used for LAN server discovery broadcasts.
	DefaultPort = 8091
	// ProbeMagic is the payload sent by clients to discover QingZhou Dock instances on a LAN.
	ProbeMagic = "QINGZHOU_DOCK_DISCOVER"
)

// Announcement is returned over UDP to clients broadcasting ProbeMagic.
type Announcement struct {
	Service       string   `json:"service"`
	Hostname      string   `json:"hostname"`
	HTTPPort      int      `json:"http_port"`
	DiscoveryPort int      `json:"discovery_port"`
	Addresses     []string `json:"addresses"`
	URLs          []string `json:"urls"`
	NeedsSetup    bool     `json:"needs_setup"`
}

// StartUDPResponder listens for UDP broadcast probes and replies with server connection info.
// When port <= 0, discovery is disabled and StartUDPResponder returns immediately.
func StartUDPResponder(ctx context.Context, discoveryPort, httpPort int, needsSetup func(context.Context) bool) (net.Addr, error) {
	if discoveryPort < 0 {
		return nil, nil
	}
	pc, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", discoveryPort))
	if err != nil {
		return nil, err
	}

	actualPort := discoveryPort
	if udpAddr, ok := pc.LocalAddr().(*net.UDPAddr); ok && udpAddr.Port > 0 {
		actualPort = udpAddr.Port
	}

	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()

	go serveUDP(ctx, pc, actualPort, httpPort, needsSetup)
	return pc.LocalAddr(), nil
}

func serveUDP(ctx context.Context, pc net.PacketConn, discoveryPort, httpPort int, needsSetup func(context.Context) bool) {
	buf := make([]byte, 1024)
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		hostname = "qingzhou-dock"
	}

	for {
		n, remoteAddr, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("warning: udp discovery read failed: %v", err)
			continue
		}

		msg := bytes.TrimSpace(buf[:n])
		if !bytes.HasPrefix(msg, []byte(ProbeMagic)) {
			continue
		}

		var remoteIP net.IP
		if ua, ok := remoteAddr.(*net.UDPAddr); ok {
			remoteIP = ua.IP.To4()
		}

		addrs := collectLocalIPv4s(remoteIP)
		urls := make([]string, 0, len(addrs))
		for _, ip := range addrs {
			urls = append(urls, "http://"+net.JoinHostPort(ip, strconv.Itoa(httpPort)))
		}

		setup := false
		if needsSetup != nil {
			setup = needsSetup(ctx)
		}

		payload, err := json.Marshal(Announcement{
			Service:       "qingzhou-dock",
			Hostname:      hostname,
			HTTPPort:      httpPort,
			DiscoveryPort: discoveryPort,
			Addresses:     addrs,
			URLs:          urls,
			NeedsSetup:    setup,
		})
		if err != nil {
			continue
		}
		_, _ = pc.WriteTo(payload, remoteAddr)
	}
}

type scoredIP struct {
	ip        string
	sameNet   bool
	isPrivate bool
}

func collectLocalIPv4s(remoteIP net.IP) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var candidates []scoredIP
	seen := make(map[string]bool)

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			ipNet, ok := raw.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			ipStr := ip4.String()
			if seen[ipStr] {
				continue
			}
			seen[ipStr] = true

			sameNet := remoteIP != nil && ipNet.Contains(remoteIP)
			candidates = append(candidates, scoredIP{
				ip:        ipStr,
				sameNet:   sameNet,
				isPrivate: ip4.IsPrivate(),
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].sameNet != candidates[j].sameNet {
			return candidates[i].sameNet
		}
		if candidates[i].isPrivate != candidates[j].isPrivate {
			return candidates[i].isPrivate
		}
		return candidates[i].ip < candidates[j].ip
	})

	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.ip)
	}
	return out
}
