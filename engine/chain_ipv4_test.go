package main

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/subscription"
)

// The chain hop is pinned to IPv4 only in VPN/TUN mode: there the host's
// dual-stack answer can point the carrier at an IPv6 address that accepts TCP
// but never forwards. Proxy-only sessions keep dual-stack.
func TestChainDialForcesIPv4OnlyInVPNMode(t *testing.T) {
	plain := defaultConnectOptions(protoWG, false, false)
	if chainDialForcesIPv4(plain) {
		t.Fatal("non-TUN session must keep dual-stack chain dial")
	}
	vpn := defaultConnectOptions(protoWG, true, false)
	if !chainDialForcesIPv4(vpn) {
		t.Fatal("TUN/VPN session must force IPv4 for the chain dial")
	}
}

func TestForceProxyIPv4YAMLBlock(t *testing.T) {
	raw := strings.Join([]string{
		`  - name: "香港 01"`,
		`    type: socks5`,
		`    server: hk.example.com`,
		`    port: 1080`,
	}, "\n")
	got := forceProxyIPv4YAML(raw)
	wantLine := "    ip-version: ipv4"
	if !strings.Contains(got, wantLine) {
		t.Fatalf("missing %q:\n%s", wantLine, got)
	}
	if strings.Count(got, "ip-version:") != 1 {
		t.Fatalf("want exactly one ip-version, got:\n%s", got)
	}
	// Every original line survives unchanged and the inserted key sits at the
	// item's own key indent (4 spaces), right after the dash line.
	for _, ln := range strings.Split(raw, "\n") {
		if !strings.Contains(got, ln) {
			t.Fatalf("lost line %q:\n%s", ln, got)
		}
	}
	lines := strings.Split(got, "\n")
	if lines[1] != wantLine {
		t.Fatalf("ip-version line = %q, want %q", lines[1], wantLine)
	}
	// Idempotent: running again must not add a second key.
	if again := forceProxyIPv4YAML(got); again != got {
		t.Fatalf("not idempotent:\nfirst:\n%s\nsecond:\n%s", got, again)
	}
}

func TestForceProxyIPv4YAMLReplacesExisting(t *testing.T) {
	raw := strings.Join([]string{
		`  - name: "carrier"`,
		`    type: vless`,
		`    server: c.example.com`,
		`    port: 443`,
		`    ip-version: ipv6`,
		`    uuid: 11111111-2222-3333-4444-555555555555`,
	}, "\n")
	got := forceProxyIPv4YAML(raw)
	if strings.Contains(got, "ip-version: ipv6") {
		t.Fatalf("existing ipv6 was not overridden:\n%s", got)
	}
	if strings.Count(got, "ip-version:") != 1 || !strings.Contains(got, "    ip-version: ipv4") {
		t.Fatalf("ip-version not rewritten:\n%s", got)
	}
}

func TestForceProxyIPv4YAMLFlow(t *testing.T) {
	raw := `  - {name: flow, type: http, server: h.example.com, port: 8080}`
	got := forceProxyIPv4YAML(raw)
	if !strings.Contains(got, "ip-version: ipv4}") {
		t.Fatalf("flow item not pinned:\n%s", got)
	}
}

// resolveSubscriptionCarrier must pin the carrier item and probe latency over
// IPv4 in VPN/TUN mode, and leave both untouched otherwise.
func TestResolveSubscriptionCarrierPinsIPv4InTunMode(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("port %q: %v", portStr, err)
	}
	raw := "  - name: \"carrier\"\n    type: socks5\n    server: " + host + "\n    port: " + portStr
	node := subscription.Node{Name: "carrier", Type: "socks5", Server: host, Port: port, Raw: raw}

	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	const subURL = "https://example.com/sub"
	if err := saveSubCache(subCacheFile{URL: subURL, At: time.Now(), Nodes: []subscription.Node{node}}); err != nil {
		t.Fatalf("saveSubCache: %v", err)
	}

	vpn := defaultConnectOptions(protoWG, true, false)
	vpn.subCarrier = true
	vpn.subURL = subURL
	if err := resolveSubscriptionCarrier(&vpn); err != nil {
		t.Fatalf("resolve (vpn): %v", err)
	}
	if !strings.Contains(vpn.subProxyRaw, "ip-version: ipv4") {
		t.Fatalf("VPN carrier missing ip-version pin:\n%s", vpn.subProxyRaw)
	}
	if !strings.Contains(vpn.subProxyRaw, "server: "+host) {
		t.Fatalf("carrier item mangled:\n%s", vpn.subProxyRaw)
	}

	plain := defaultConnectOptions(protoWG, false, false)
	plain.subCarrier = true
	plain.subURL = subURL
	if err := resolveSubscriptionCarrier(&plain); err != nil {
		t.Fatalf("resolve (plain): %v", err)
	}
	if strings.Contains(plain.subProxyRaw, "ip-version:") {
		t.Fatalf("non-TUN carrier must not be pinned:\n%s", plain.subProxyRaw)
	}
}
