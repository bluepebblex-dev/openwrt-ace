package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// findSampleMMDB 返回本机可用的测试 MMDB（环境变量 ACE_TEST_MMDB 可覆盖）。
func findSampleMMDB(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("ACE_TEST_MMDB"); p != "" {
		t.Setenv("ACE_TEST_MMDB", p)
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 {
			t.Fatalf("ACE_TEST_MMDB=%s 不可读", p)
		}
		return p
	}
	// 常见位置
	for _, p := range []string{
		"/tmp/geoip.metadb",
		filepath.Join(os.Getenv("HOME"), "geoip.metadb"),
	} {
		if st, err := os.Stat(p); err == nil && st.Size() > 1024 {
			return p
		}
	}
	t.Skip("没有可用的测试 MMDB（设 ACE_TEST_MMDB 指定）")
	return ""
}

func TestMMDBOpen(t *testing.T) {
	path := findSampleMMDB(t)
	r, err := mmdbOpen(path)
	if err != nil {
		t.Fatal(err)
	}
	if r.nodeCount == 0 {
		t.Fatal("nodeCount 应为正")
	}
	if r.recordSize == 0 {
		t.Fatal("recordSize 应为正")
	}
}

func TestMMDBLookups(t *testing.T) {
	path := findSampleMMDB(t)
	r, err := mmdbOpen(path)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ip  string
		want string
	}{
		{"114.114.114.114", "cn"},  // 国内公共 DNS
		{"8.8.8.8", "us"},          // Google
		{"1.1.1.1", "au"},          // Cloudflare
		{"142.251.145.6", "us"},    // Google
		{"104.28.208.134", ""},     // Cloudflare WARP 共享池：无国家码
		{"185.199.108.153", "us"},  // GitHub Pages
		{"93.184.216.34", "us"},    // example.com（本库标 us 机房）
	}
	for _, c := range cases {
		ip, err := netip.ParseAddr(c.ip)
		if err != nil {
			t.Fatalf("bad ip %q: %v", c.ip, err)
		}
		off := r.lookup(ip)
		got := ""
		if off >= 0 {
			got = r.valueAt(uint32(off))
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.ip, got, c.want)
		}
	}
}

func TestCountryFromValue(t *testing.T) {
	if got := countryFromValue("us"); got != "us" {
		t.Errorf("plain: got %q", got)
	}
	if got := countryFromValue([]any{"google", "us"}); got != "us" {
		t.Errorf("array: got %q", got)
	}
	if got := countryFromValue("cloudflare"); got != "" {
		t.Errorf("no-cc: got %q", got)
	}
	if got := countryFromValue("cn-without-bgp"); got != "" {
		t.Errorf("long: got %q", got)
	}
	if got := countryFromValue(map[string]any{"country": "de"}); got != "de" {
		t.Errorf("map: got %q", got)
	}
}

func TestSortCIDRStrings(t *testing.T) {
	in := []string{"162.14.3.0/24", "8.8.8.0/24", "162.14.3.0/24", "bad", "1.1.1.0/24", "162.14.0.0/16"}
	want := []string{"1.1.1.0/24", "8.8.8.0/24", "162.14.0.0/16", "162.14.3.0/24"}
	got := sortCIDRStrings(in)
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCNCIDRsMissingDB(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	if got := cnIPv4CIDRs(); got != nil {
		t.Fatalf("expected nil without database, got %d entries", len(got))
	}
}
