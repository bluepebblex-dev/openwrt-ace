package main

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/core"
	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/subscription"
)

// The carrier has to end up as an outbound of its own, with the outermost WARP
// outbound dialling through it. Rendering order matters: mihomo resolves the
// reference by name at config load, so a wrong name or a missing proxy is a
// core that refuses to start, not a slow connect.
func TestRenderInjectSubscriptionCarrier(t *testing.T) {
	opts := defaultConnectOptions(protoWG, false, false)
	opts.proxyMode = modeCustom
	opts.subCarrier = true
	opts.subURL = "https://example.com/sub"
	opts.subProxyName = "日本 家宽 01"
	opts.subProxyRaw = "  - name: \"日本 家宽 01\"\n    type: ss\n    server: 1.2.3.4\n    port: 8443\n    cipher: aes-256-gcm\n    password: pw"

	out, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	cfg := string(out)

	if !strings.Contains(cfg, `- name: "日本 家宽 01"`) {
		t.Fatalf("carrier proxy missing from config:\n%s", cfg)
	}
	// The carrier must come first: the first list item is the outermost hop and
	// that is the one the dialer-proxy line was injected into.
	if iCarrier, iSecond := strings.Index(cfg, `"日本 家宽 01"`), strings.Index(cfg[strings.Index(cfg, `"日本 家宽 01"`)+1:], "  - name:"); iCarrier < 0 || iSecond < 0 {
		t.Fatalf("carrier should precede the WARP outbound (carrier@%d, second@%d)", iCarrier, iSecond)
	}
	if !strings.Contains(cfg, `dialer-proxy: "日本 家宽 01"`) {
		t.Fatalf("WARP outbound is not dialled through the carrier:\n%s", cfg)
	}
	// Exactly one dialer-proxy: a doubled line would mean the injection landed
	// on two outbounds (or twice on one) and mihomo would reject the config.
	if n := strings.Count(cfg, "dialer-proxy:"); n != 1 {
		t.Fatalf("want exactly 1 dialer-proxy, got %d:\n%s", n, cfg)
	}
}

// Without the switch nothing about the config may change.
func TestRenderWithoutCarrierIsUnchanged(t *testing.T) {
	opts := defaultConnectOptions(protoWG, false, false)
	out, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	if strings.Contains(string(out), "dialer-proxy:") {
		t.Fatalf("plain session gained a dialer-proxy:\n%s", out)
	}
}

// A carrier parsed from a subscription is not always flat: vmess/vless nodes
// carry ws-opts, reality-opts, headers. If those blocks are spliced at the same
// indent as the proxy's own keys, mihomo reads `path`/`Host` as unknown proxy
// fields and refuses to load - the tunnel dies with a config error that names
// nothing useful. This runs the rendered config through the real core, so the
// verdict is mihomo's, not ours.
//
// Skipped unless WARP_TEST_MIHOMO points at a mihomo executable.
func TestMihomoAcceptsNestedSubscriptionCarrier(t *testing.T) {
	bin := os.Getenv("WARP_TEST_MIHOMO")
	if bin == "" {
		t.Skip("set WARP_TEST_MIHOMO=<path to mihomo> to run the core integration test")
	}
	savedPriv, savedPub := warpPrivateKey, warpPublicKey
	defer func() { warpPrivateKey, warpPublicKey = savedPriv, savedPub }()
	warpPrivateKey = base64.StdEncoding.EncodeToString(make([]byte, 32))
	warpPublicKey = base64.StdEncoding.EncodeToString(make([]byte, 32))

	opts := defaultConnectOptions(protoWG, false, false)
	opts.mixedPort, opts.apiPort = freePort(t), freePort(t)
	opts.proxyMode = modeCustom
	opts.subCarrier = true
	opts.subURL = "https://example.com/sub"
	opts.subProxyName = "香港 01"
	opts.subProxyRaw = strings.Join([]string{
		`  - name: "香港 01"`,
		`    type: vmess`,
		`    server: 203.0.113.7`,
		`    port: 443`,
		`    uuid: 11111111-2222-3333-4444-555555555555`,
		`    alterId: 0`,
		`    cipher: auto`,
		`    tls: true`,
		`    servername: hk.example.com`,
		`    network: ws`,
		`    ws-opts:`,
		`      path: /ray`,
		`      headers:`,
		`        Host: hk.example.com`,
	}, "\n")

	cfg, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.193.10:443"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	c, err := core.New(core.Config{BinaryPath: bin, WorkDir: t.TempDir(), MixedPort: opts.mixedPort, APIPort: opts.apiPort})
	if err != nil {
		t.Fatalf("new core: %v", err)
	}
	if err := c.WriteConfig(cfg); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := c.Start(); err != nil {
		t.Fatalf("start core: %v", err)
	}
	defer c.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.WaitReady(ctx); err != nil {
		t.Fatalf("mihomo rejected the carrier config: %v\n--- rendered ---\n%s", err, cfg)
	}
	proxies, err := controllerProxies(opts.apiPort)
	if err != nil {
		t.Fatalf("controller /proxies: %v", err)
	}
	if _, ok := proxies["香港 01"]; !ok {
		t.Fatalf("carrier missing from controller (have: %v)", proxyNames(proxies))
	}
}

// Group mode: the whole subscription (all proxies + all proxy-groups) is
// injected verbatim and the outermost hop dials through the chosen group.
func TestRenderInjectSubscriptionGroup(t *testing.T) {
	opts := defaultConnectOptions(protoWG, false, false)
	opts.proxyMode = modeCustom
	opts.subCarrier = true
	opts.subURL = "https://example.com/sub"
	opts.subGroup = "⚡ 自动选择"
	opts.subProxyName = "⚡ 自动选择"
	opts.subProxyRaw = strings.Join([]string{
		`  - name: "AmneziaWG-1"`,
		`    type: wireguard`,
		`    private-key: "abc"`,
		`    peers:`,
		`      - server: engage.cloudflareclient.com`,
		`        port: 2408`,
		`  - name: "MASQUE_H2-1"`,
		`    type: masque`,
		`    server: 162.159.198.213`,
		`    port: 443`,
	}, "\n")
	opts.subProxyGroupsRaw = strings.Join([]string{
		`  - name: "⚡ 自动选择"`,
		`    type: url-test`,
		`    url: "https://www.gstatic.com/generate_204"`,
		`    interval: 150`,
		`    tolerance: 50`,
		`    proxies: ["AmneziaWG-1", "MASQUE_H2-1"]`,
		`  - name: "🚀 节点选择"`,
		`    type: select`,
		`    proxies: ["⚡ 自动选择", "DIRECT"]`,
	}, "\n")

	out, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	cfg := string(out)
	for _, want := range []string{
		`- name: "AmneziaWG-1"`,
		`- name: "MASQUE_H2-1"`,
		`      - server: engage.cloudflareclient.com`,
		`  - name: "⚡ 自动选择"`,
		`tolerance: 50`,
		`dialer-proxy: "⚡ 自动选择"`,
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("group config missing %q:\n%s", want, cfg)
		}
	}
	if n := strings.Count(cfg, "dialer-proxy:"); n != 1 {
		t.Fatalf("want exactly 1 dialer-proxy, got %d", n)
	}
}

// resolveSubscriptionCarrier in group mode must load the group from cache
// without touching the network, and must fail loudly on a missing group.
func TestResolveSubscriptionCarrierGroup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ACE_APP_DIR", dir)
	body := `proxies:
  - name: "WG-1"
    type: wireguard
    private-key: "abc"
    peers:
      - server: engage.cloudflareclient.com
        port: 2408
  - name: "MASQUE-1"
    type: masque
    server: 162.159.198.213
    port: 443
proxy-groups:
  - name: "⚡ 自动选择"
    type: url-test
    url: "https://www.gstatic.com/generate_204"
    interval: 150
    proxies: ["WG-1", "MASQUE-1"]
rules:
  - MATCH,⚡ 自动选择
`
	cfg, err := subscription.ParseFull([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSubCache(subCacheFile{URL: "https://example.com/sub", At: time.Now(), Nodes: cfg.Nodes, Groups: cfg.Groups}); err != nil {
		t.Fatal(err)
	}
	opts := defaultConnectOptions(protoWG, false, false)
	opts.subCarrier = true
	opts.subURL = "https://example.com/sub"
	opts.subGroup = "⚡ 自动选择"
	if err := resolveSubscriptionCarrier(&opts); err != nil {
		t.Fatalf("resolveSubscriptionCarrier: %v", err)
	}
	if opts.subProxyName != "⚡ 自动选择" {
		t.Fatalf("subProxyName = %q", opts.subProxyName)
	}
	if !strings.Contains(opts.subProxyRaw, `      - server: engage.cloudflareclient.com`) || !strings.Contains(opts.subProxyGroupsRaw, `interval: 150`) {
		t.Fatalf("raw YAML not preserved: proxies=%q groups=%q", opts.subProxyRaw, opts.subProxyGroupsRaw)
	}
	// A bogus group must not silently degrade to a single node.
	opts.subGroup = "不存在的组"
	if err := resolveSubscriptionCarrier(&opts); err == nil || !strings.Contains(err.Error(), "找不到组") {
		t.Fatalf("expected explicit missing-group error, got %v", err)
	}
}


// UDP-only node types must never be reported as "timed out" by the TCP probe.
func TestUDPOnlyProxyType(t *testing.T) {
	for _, tc := range []struct {
		typ  string
		want bool
	}{
		{"wireguard", true},
		{"amneziawg", true},
		{"masque", false},
		{"openvpn", false},
		{"ss", false},
	} {
		if got := isUDPOnlyProxyType(tc.typ); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.typ, got, tc.want)
		}
	}
}
