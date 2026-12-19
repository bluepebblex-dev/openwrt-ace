package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestSettingsRoundTrip pins the two properties the settings page depends on:
// a written file is read back byte-for-byte equivalent, and a value that came
// from the UI survives a save/load cycle.
func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", dir)

	in := defaultSettings()
	in.Theme = themeDark
	in.Lang = langEN
	in.MixedPort = 1080
	in.IPFamily = famV6
	in.Pin = "2606:4700::1"
	in.MTU = 1280
	in.DNSCustom = "223.5.5.5, 1.1.1.1"
	in.DNSLeak = false
	in.ProxyMode = modeBlacklist
	in.CaptureMode = captureTun
	in.AllowLan = true

	if err := saveSettings(in); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	p := filepath.Join(dir, settingsName)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("settings file not written: %v", err)
	}

	// A BOM would make encoding/json reject the file and silently reset every
	// preference to its default, so the bytes are checked directly.
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		t.Fatal("settings.json written with a UTF-8 BOM")
	}

	out := loadSettings()
	if out.Theme != themeDark || out.Lang != langEN {
		t.Errorf("theme/lang = %q/%q, want dark/en", out.Theme, out.Lang)
	}
	if out.MixedPort != 1080 {
		t.Errorf("mixed port = %d, want 1080", out.MixedPort)
	}
	if out.IPFamily != famV6 || out.MTU != 1280 {
		t.Errorf("family/mtu = %q/%d, want v6/1280", out.IPFamily, out.MTU)
	}
	if out.Pin != in.Pin {
		t.Errorf("pin = %q, want %q", out.Pin, in.Pin)
	}
	if out.DNSCustom != in.DNSCustom {
		t.Errorf("dns = %q, want %q", out.DNSCustom, in.DNSCustom)
	}
	if out.ProxyMode != modeBlacklist {
		t.Errorf("proxy mode = %q, want %q", out.ProxyMode, modeBlacklist)
	}
	if out.DNSLeak {
		t.Error("dns leak = true, want the persisted false")
	}
	if out.CaptureMode != captureTun {
		t.Errorf("capture = %q, want tun", out.CaptureMode)
	}
	if !out.AllowLan {
		t.Error("allow lan = false, want true")
	}
	if out.AutoStart {
		t.Error("autostart = true, want false")
	}
}

// TestSettingsNormalize covers the guards: nothing a hand-edited file can hold
// may reach the renderer as an unusable value.
func TestSettingsNormalize(t *testing.T) {
	s := clientSettings{
		MixedPort:  0,
		APIPort:    0,
		MTU:        -5,
		TimeoutSec: 900,
		Theme:      "neon",
		Lang:       "fr",
		ProxyMode:  "sometimes",
	}
	s.normalize()
	if s.MixedPort <= 0 || s.APIPort <= 0 {
		t.Errorf("ports not defaulted: %d/%d", s.MixedPort, s.APIPort)
	}
	if s.APIPort == s.MixedPort {
		t.Error("api port left equal to the mixed port")
	}
	if s.MTU != 0 {
		t.Errorf("mtu = %d, want 0 (automatic)", s.MTU)
	}
	if s.TimeoutSec != 2 {
		t.Errorf("timeout = %d, want the default", s.TimeoutSec)
	}
	if s.Theme != themeLight || s.Lang != langZH || s.ProxyMode != modeCustom {
		t.Errorf("theme/lang/mode = %q/%q/%q, want light/zh/custom", s.Theme, s.Lang, s.ProxyMode)
	}
	if s.CaptureMode != captureProxy || s.IPFamily != famV4 {
		t.Errorf("capture/family = %q/%q, want proxy/v4", s.CaptureMode, s.IPFamily)
	}
}

// TestSettingsLegacyMigration checks the one-time upgrade path: an old file
// with the independent tun/system_proxy/ipv6 switches becomes a capture mode
// and an address family, and the legacy keys are not written again.
func TestSettingsLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", dir)
	legacy := `{"tun": true, "system_proxy": true, "ipv6": true, "proto": "awg"}`
	if err := os.WriteFile(filepath.Join(dir, settingsName), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	s := loadSettings()
	if s.CaptureMode != captureTun {
		t.Errorf("capture = %q, want tun", s.CaptureMode)
	}
	if s.IPFamily != famV6 {
		t.Errorf("family = %q, want v6", s.IPFamily)
	}
	if err := saveSettings(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, settingsName))
	if err != nil {
		t.Fatal(err)
	}
	var written map[string]json.RawMessage
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"tun", "system_proxy", "ipv6"} {
		if _, ok := written[key]; ok {
			t.Errorf("legacy key %s still written", key)
		}
	}
}

// TestSettingsRoutingMigration maps the pre-preset routing choice onto the new
// dropdown: the old "rule" mode with the region split on was exactly today's
// bypass preset, while "rule" alone becomes custom.
func TestSettingsRoutingMigration(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`{"proxy_mode": "rule", "geo_split": true}`, modeBypass},
		{`{"proxy_mode": "rule"}`, modeCustom},
		{`{"proxy_mode": "global"}`, modeGlobal},
	} {
		dir := t.TempDir()
		t.Setenv("WARP_CLIENT_HOME", dir)
		if err := os.WriteFile(filepath.Join(dir, settingsName), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings().ProxyMode; got != tc.want {
			t.Errorf("%s: mode = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// TestMergeSettingsPatchKeepsUnmentionedKeys pins the D4 fix: two bridges
// share settings.json, and a partial settings_set from one must not wipe what
// the other just wrote. The old full-file overwrite lost those updates even
// though the filelock kept the file itself intact.
func TestMergeSettingsPatchKeepsUnmentionedKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", dir)

	base := defaultSettings()
	base.Theme = themeDark
	base.MixedPort = 1080
	base.DomainDirect = "localhost,internal.example"
	base.Starred = []string{"1.2.3.4:443"}
	if err := saveSettings(base); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}

	if err := mergeSettings(json.RawMessage(`{"theme":"light"}`)); err != nil {
		t.Fatalf("mergeSettings: %v", err)
	}
	got := loadSettings()
	if got.Theme != themeLight {
		t.Errorf("theme = %q, want light", got.Theme)
	}
	if got.MixedPort != 1080 {
		t.Errorf("mixed port = %d, want the untouched 1080", got.MixedPort)
	}
	if got.DomainDirect != base.DomainDirect {
		t.Errorf("domain_direct = %q, want %q", got.DomainDirect, base.DomainDirect)
	}
	if len(got.Starred) != 1 || got.Starred[0] != "1.2.3.4:443" {
		t.Errorf("starred = %v, want %v", got.Starred, base.Starred)
	}
}

// TestMergeSettingsFullPayloadMatchesSave is the backward-compat contract:
// every current client sends the whole settings object, so patch semantics
// must produce exactly the same file as the old full overwrite.
func TestMergeSettingsFullPayloadMatchesSave(t *testing.T) {
	full := defaultSettings()
	full.Theme = themeDark
	full.Lang = langEN
	full.OpenVPN = true
	full.OpenVPNRegion = "jp"
	full.DomainProxy = "example.com"
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}

	dirA := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", dirA)
	if err := saveSettings(full); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	want, err := os.ReadFile(filepath.Join(dirA, settingsName))
	if err != nil {
		t.Fatal(err)
	}

	dirB := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", dirB)
	stale := defaultSettings()
	stale.Pin = "2606:4700::1"
	stale.DomainDirect = "stale.example"
	if err := saveSettings(stale); err != nil {
		t.Fatalf("seed saveSettings: %v", err)
	}
	if err := mergeSettings(raw); err != nil {
		t.Fatalf("mergeSettings: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dirB, settingsName))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("full payload merge differs from saveSettings\n got: %s\nwant: %s", got, want)
	}
}

// TestMergeSettingsRejectsNonObject makes sure a malformed payload can't
// silently reinitialize the file to defaults.
func TestMergeSettingsRejectsNonObject(t *testing.T) {
	for _, tc := range []struct {
		name  string
		patch string
	}{
		{"array", `[]`},
		{"null", `null`},
		{"string", `"theme"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("WARP_CLIENT_HOME", dir)
			base := defaultSettings()
			base.MixedPort = 1234
			if err := saveSettings(base); err != nil {
				t.Fatal(err)
			}
			if err := mergeSettings(json.RawMessage(tc.patch)); err == nil {
				t.Fatal("mergeSettings accepted a non-object payload")
			}
			if got := loadSettings().MixedPort; got != 1234 {
				t.Errorf("file was modified after rejected patch: mixed port = %d", got)
			}
		})
	}
}
