package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCapabilityDiskCacheValidatesBinaryIdentity(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-mihomo")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "core")
	if _, _, ok := loadCoreCapabilityCache(bin, work); ok {
		t.Fatal("empty cache must miss")
	}
	saveCoreCapabilityCache(bin, work, "1.19.32", map[string]bool{"masque-h2": true, "wg": true})
	ver, sup, ok := loadCoreCapabilityCache(bin, work)
	if !ok || ver != "1.19.32" || !sup["masque-h2"] || !sup["wg"] {
		t.Fatalf("roundtrip failed: ok=%v ver=%q sup=%v", ok, ver, sup)
	}
	// Replacing the binary must invalidate the cached verdicts.
	if err := os.WriteFile(bin, []byte("v2-replaced"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(bin, now, now); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := loadCoreCapabilityCache(bin, work); ok {
		t.Fatal("replaced binary must not reuse cached capabilities")
	}
}
