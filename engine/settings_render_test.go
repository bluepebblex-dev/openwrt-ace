package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderRoutingPresets pins the five presets' rule sets: global ignores the
// domain lists, direct turns mihomo off the proxy, blacklist falls back to
// DIRECT, and custom keeps the two lists in the documented order (proxy rules
// first, so a domain in both lists takes the tunnel).
func TestRenderRoutingPresets(t *testing.T) {
	base := options{
		mixedPort:    7890,
		apiPort:      9090,
		mtu:          1280,
		dns:          "223.5.5.5, 1.1.1.1",
		domainDirect: []string{"intra.example"},
		domainProxy:  []string{"example.com"},
	}
	ce := cachedEndpoint{Endpoint: "162.159.192.1:2408"}
	run := protoRun{kind: kindWG, name: protoWG}

	cases := []struct {
		name    string
		mode    string
		want    []string
		notWant []string
	}{
		{
			name: "global",
			mode: modeGlobal,
			// Global ignores the user's domain lists, but the LAN still stays
			// local and QUIC is dropped: a UDP flow cannot be matched by domain
			// and would slip past the system proxy entirely.
			want: []string{
				"mode: rule",
				"  - MATCH,WARP",
				"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
				"AND,(AND,(DST-PORT,443),(NETWORK,UDP)),REJECT",
			},
			notWant: []string{"GEOSITE", "DOMAIN-SUFFIX,example.com"},
		},
		{
			name:    "direct",
			mode:    modeDirect,
			want:    []string{"mode: direct", "  - MATCH,DIRECT"},
			notWant: []string{"  - MATCH,WARP", "DOMAIN-SUFFIX"},
		},
		{
			name: "blacklist",
			mode: modeBlacklist,
			want: []string{
				"DOMAIN-SUFFIX,example.com,WARP",
				"  - MATCH,DIRECT",
			},
			notWant: []string{"DOMAIN-SUFFIX,intra.example,DIRECT", "  - MATCH,WARP"},
		},
		{
			name: "custom",
			mode: modeCustom,
			want: []string{
				"DOMAIN-SUFFIX,example.com,WARP",
				"DOMAIN-SUFFIX,intra.example,DIRECT",
				"  - MATCH,WARP",
			},
		},
		{
			name: "bypass",
			mode: modeBypass,
			want: []string{
				"DOMAIN-SUFFIX,example.com,WARP",
				"DOMAIN-SUFFIX,intra.example,DIRECT",
				"  - MATCH,WARP",
			},
		},
	}

	for _, tc := range cases {
		opts := base
		opts.proxyMode = tc.mode
		b, err := renderClientConfig(opts, ce, run)
		if err != nil {
			t.Fatalf("%s: renderClientConfig: %v", tc.name, err)
		}
		cfg := string(b)
		for _, w := range tc.want {
			if !strings.Contains(cfg, w) {
				t.Errorf("%s: config missing %q\n%s", tc.name, w, cfg)
			}
		}
		for _, w := range tc.notWant {
			if strings.Contains(cfg, w) {
				t.Errorf("%s: config unexpectedly contains %q\n%s", tc.name, w, cfg)
			}
		}
		if err := os.WriteFile("routing-"+tc.name+"-test.yaml", b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestRenderDNSLeak checks the leak-protection block: respect-rules plus a
// proxy-server resolver, the resolvers' own addresses pinned to the tunnel, and
// the TUN hijack. Each has to disappear when the switch is off or the proxy is
// bypassed, or the config would promise protection it does not provide.
func TestRenderDNSLeak(t *testing.T) {
	ce := cachedEndpoint{Endpoint: "162.159.192.1:2408"}
	run := protoRun{kind: kindWG, name: protoWG}
	base := options{
		mixedPort: 7890,
		apiPort:   9090,
		dns:       "223.5.5.5, 1.1.1.1",
		dnsLeak:   true,
		proxyMode: modeCustom,
	}

	cases := []struct {
		name    string
		mutate  func(*options)
		want    []string
		notWant []string
	}{
		{
			name:   "protected",
			mutate: func(o *options) {},
			want: []string{
				"respect-rules: true",
				"proxy-server-nameserver:",
				"IP-CIDR,223.5.5.5/32,WARP",
				"IP-CIDR,1.1.1.1/32,WARP",
				// D10: resolver query rides the tunnel, UDP/53 may not
				// survive it — DoH on the resolver IP is preferred and
				// the raw entry stays as a fallback.
				"nameserver:\n    - https://1.1.1.1/dns-query\n    - 1.1.1.1\n",
			},
			// D10: the outbound must not resolve hostnames itself over UDP/53
			// inside the tunnel; mihomo's DNS subsystem resolves once.
			notWant: []string{"remote-dns-resolve"},
		},
		{
			name:    "switch off",
			mutate:  func(o *options) { o.dnsLeak = false },
			notWant: []string{"respect-rules", "proxy-server-nameserver", "IP-CIDR,223.5.5.5/32", "https://1.1.1.1/dns-query"},
		},
		{
			name:    "no dns handed out",
			mutate:  func(o *options) { o.noDNS = true },
			notWant: []string{"dns:\n", "respect-rules"},
		},
		{
			name:    "direct mode",
			mutate:  func(o *options) { o.proxyMode = modeDirect },
			notWant: []string{"respect-rules", "dns-hijack"},
		},
		{
			name:   "tun hijack",
			mutate: func(o *options) { o.tunMode = true },
			want:   []string{"dns-hijack:\n    - any:53"},
		},
		{
			name: "lan resolver stays direct",
			mutate: func(o *options) {
				o.dns = "192.168.1.1, 1.1.1.1"
			},
			want: []string{"IP-CIDR,192.168.1.1/32,DIRECT", "IP-CIDR,1.1.1.1/32,WARP"},
		},
		{
			// A domestic resolver's own recursive lookups are censored, so it
			// answers blocked domains with poison — faster than any tunneled
			// foreign resolver, and mihomo takes the fastest reply. With leak
			// protection on it must not sit in nameserver (it keeps serving
			// proxy-server-nameserver and bypass-mode CN policy).
			name: "domestic resolver leaves nameserver under leak protection",
			mutate: func(o *options) {
				o.dns = "223.5.5.5, 119.29.29.29, 1.1.1.1, 1.0.0.1"
			},
			want: []string{
				"proxy-server-nameserver:\n    - 223.5.5.5\n",
				"nameserver:\n    - https://1.1.1.1/dns-query\n    - 1.1.1.1\n    - https://1.0.0.1/dns-query\n    - 1.0.0.1\n",
			},
			notWant: []string{"\n  nameserver:\n    - 223.5.5.5"},
		},
		{
			name: "domestic resolver stays when nothing trusted is left",
			mutate: func(o *options) {
				o.dns = "223.5.5.5"
			},
			want: []string{"nameserver:\n    - 223.5.5.5\n"},
		},
	}

	for _, tc := range cases {
		opts := base
		tc.mutate(&opts)
		b, err := renderClientConfig(opts, ce, run)
		if err != nil {
			t.Fatalf("%s: renderClientConfig: %v", tc.name, err)
		}
		cfg := string(b)
		for _, w := range tc.want {
			if !strings.Contains(cfg, w) {
				t.Errorf("%s: config missing %q\n%s", tc.name, w, cfg)
			}
		}
		for _, w := range tc.notWant {
			if strings.Contains(cfg, w) {
				t.Errorf("%s: config unexpectedly contains %q\n%s", tc.name, w, cfg)
			}
		}
	}
}

// TestLeakProtectedNameservers pins the D10 mapping: known public resolvers
// get a DoH (TCP/443) entry ahead of their UDP fallback so a tunnel that drops
// UDP/53 does not deadlock resolution; unknown resolvers stay untouched.
func TestLeakProtectedNameservers(t *testing.T) {
	got := leakProtectedNameservers([]string{"1.1.1.1", "8.8.8.8", "9.9.9.9", "2606:4700:4700::1111"})
	want := []string{
		"https://1.1.1.1/dns-query", "1.1.1.1",
		"https://8.8.8.8/dns-query", "8.8.8.8",
		"9.9.9.9",
		"https://[2606:4700:4700::1111]/dns-query", "2606:4700:4700::1111",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestRenderCaptureAndFamily pins the config-level effect of the settings page:
// LAN access widens the listener, TUN adds its block, and the address family
// decides both the core's IPv6 switch and the outbound's addresses/routes.
// TestMihomoProxyNoRemoteDNS guards the second half of D10: a WireGuard
// outbound carrying remote-dns-resolve/dns would resolve every proxied domain
// with UDP/53 inside the tunnel, bypassing the main resolver's DoH nameserver
// and self-locking when the exit drops UDP/53.
func TestMihomoProxyNoRemoteDNS(t *testing.T) {
	p, err := mihomoProxy(options{}, "WG WARP", "162.159.192.1:2408",
		protoRun{kind: kindWG, name: protoWG}, 1280)
	if err != nil {
		t.Fatalf("mihomoProxy: %v", err)
	}
	for _, field := range p {
		if field.k == "remote-dns-resolve" || field.k == "dns" {
			t.Errorf("wireguard outbound carries %q: %v", field.k, p)
		}
	}
}

func TestRenderCaptureAndFamily(t *testing.T) {
	ce := cachedEndpoint{Endpoint: "162.159.192.1:2408"}
	run := protoRun{kind: kindWG, name: protoWG}
	base := options{mixedPort: 7890, apiPort: 9090, mtu: 1280, dns: "223.5.5.5"}

	cases := []struct {
		name    string
		mutate  func(*options)
		want    []string
		notWant []string
	}{
		{
			name:   "lan on",
			mutate: func(o *options) { o.allowLan = true },
			want:   []string{`allow-lan: true`, `bind-address: "*"`},
		},
		{
			name:    "lan off",
			mutate:  func(o *options) { o.allowLan = false },
			want:    []string{"allow-lan: false"},
			notWant: []string{"bind-address:"},
		},
		{
			name:   "tun",
			mutate: func(o *options) { o.tunMode = true },
			// The DNS listener address is platform-dependent: macOS uses
			// 127.0.0.1:53 because networksetup can only name a host, while
			// the router (Linux) keeps 53 for dnsmasq and the core listens
			// on a private port instead (see tunDNSListen). Assert against
			// the live value so the test holds on both GOOS.
			want:    []string{"tun:\n  enable: true", "listen: " + tunDNSListen()},
			notWant: []string{"listen: 127.0.0.1:1053"},
		},
		{
			name:    "v4 only",
			mutate:  func(o *options) { o.family = famV4 },
			want:    []string{"ipv6: false", "ip: " + warpAddress, "allowed-ips: ['0.0.0.0/0']"},
			notWant: []string{"ipv6: " + warpAddressV6, "::/0"},
		},
		{
			name:   "v6 only",
			mutate: func(o *options) { o.family = famV6 },
			want: []string{
				"ipv6: true",
				"ipv6: " + warpAddressV6,
				"allowed-ips: ['::/0']",
			},
			notWant: []string{"ip: " + warpAddress, "0.0.0.0/0"},
		},
		{
			name:   "dual stack",
			mutate: func(o *options) { o.family = famBoth },
			want: []string{
				"ipv6: true",
				"ip: " + warpAddress,
				"ipv6: " + warpAddressV6,
				"allowed-ips: ['0.0.0.0/0', '::/0']",
			},
		},
	}

	for _, tc := range cases {
		opts := base
		tc.mutate(&opts)
		b, err := renderClientConfig(opts, ce, run)
		if err != nil {
			t.Fatalf("%s: renderClientConfig: %v", tc.name, err)
		}
		cfg := string(b)
		for _, w := range tc.want {
			if !strings.Contains(cfg, w) {
				t.Errorf("%s: config missing %q\n%s", tc.name, w, cfg)
			}
		}
		for _, w := range tc.notWant {
			if strings.Contains(cfg, w) {
				t.Errorf("%s: config unexpectedly contains %q\n%s", tc.name, w, cfg)
			}
		}
	}
}

// TestRenderBypassSplitsDNS pins the fix for "bypass mainland is still slow":
// the preset routed CN traffic direct but resolved every domain through the
// tunnel, so each page paid a WARP round trip before the direct connection even
// started. CN lookups must go to a domestic resolver, directly, and GEOIP must
// not trigger a resolve of its own.
func TestRenderBypassSplitsDNS(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	coreDirPath := filepath.Join(home, "core")
	if err := os.MkdirAll(coreDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"geosite.dat", "geoip.metadb"} {
		if err := os.WriteFile(filepath.Join(coreDirPath, n), make([]byte, 600*1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	render := func(dns string) string {
		opts := options{
			mixedPort: 7890,
			apiPort:   9090,
			mtu:       1280,
			dns:       dns,
			dnsLeak:   true,
			proxyMode: modeBypass,
		}
		b, err := renderClientConfig(opts,
			cachedEndpoint{Endpoint: "162.159.192.1:2408"},
			protoRun{kind: kindWG, name: protoWG})
		if err != nil {
			t.Fatalf("renderClientConfig: %v", err)
		}
		return string(b)
	}

	cfg := render("223.5.5.5, 1.1.1.1")
	for _, want := range []string{
		"GEOSITE,cn,DIRECT",
		"GEOIP,CN,DIRECT,no-resolve",         // never resolve just to test GeoIP
		"IP-CIDR,223.5.5.5/32,DIRECT",        // domestic resolver stays off the tunnel
		"IP-CIDR,1.1.1.1/32,WARP",            // foreign resolver still follows it
		`"geosite:cn": 223.5.5.5`,                       // CN domains resolved domestically
		`"geosite:geolocation-!cn": https://1.1.1.1/dns-query`, // foreign domains resolved abroad over DoH
		// The whitelist v2rayN ships, ported: QUIC dropped everywhere but CN,
		// Google always proxied, the CN DNS endpoints reached directly.
		"AND,(AND,(DST-PORT,443),(NETWORK,UDP)),(NOT,((GEOSITE,cn))),REJECT",
		"GEOSITE,google,WARP",
		"DOMAIN-SUFFIX,alidns.com,DIRECT",
		// LAN stays local — without this a router page or a NAS is routed
		// through the exit and simply does not answer.
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("bypass config missing %q\n%s", want, cfg)
		}
	}

	// Foreign-only resolvers: the CN half of the split has nothing to use, so
	// only the foreign half is emitted — silently inventing a domestic resolver
	// would override the user's choice.
	foreign := render("1.1.1.1, 8.8.8.8")
	if !strings.Contains(foreign, `"geosite:geolocation-!cn": https://1.1.1.1/dns-query`) {
		t.Errorf("foreign policy missing\n%s", foreign)
	}
	if strings.Contains(foreign, `"geosite:cn"`) {
		t.Errorf("CN policy emitted without a domestic resolver\n%s", foreign)
	}

	// Without the databases the preset must stay inert rather than emit rules
	// mihomo cannot load.
	if err := os.Remove(filepath.Join(coreDirPath, "geosite.dat")); err != nil {
		t.Fatal(err)
	}
	if noGeo := render("223.5.5.5, 1.1.1.1"); strings.Contains(noGeo, "GEOSITE,cn,DIRECT") {
		t.Errorf("geo rules emitted without geodata\n%s", noGeo)
	}
}
