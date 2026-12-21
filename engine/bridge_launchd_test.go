package main

import (
	"net"
	"os"
	"runtime"
	"testing"
)

// launchd socket activation: the daemon adopts a listening fd created by
// launchd (with SockPathMode 0600). The engine must not re-bind or chmod it —
// doing so would either fail (path already bound) or reopen the 0666 hole.
func TestOpenBridgeListenerLaunchdFD(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix sockets with fd adoption are macOS/Linux only")
	}
	// macOS caps Unix socket paths at 104 bytes; t.TempDir() blows past it.
	sock := "/tmp/ace-launchd-test.sock"
	os.Remove(sock)

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer os.Remove(sock)

	// Simulate launchd handing over the listening fd: dup it to a high fd and
	// pass that number, as launchd does at check-in.
	tul, ok := ln.(*net.UnixListener)
	if !ok {
		t.Fatalf("expected *net.UnixListener, got %T", ln)
	}
	file, err := tul.File()
	if err != nil {
		t.Fatalf("get listener file: %v", err)
	}
	defer file.Close()

	// Pass the file descriptor number directly. net.FileListener dups it.
	fd := int(file.Fd())
	adopted, cleanup, err := openBridgeListener("", fd)
	if err != nil {
		t.Fatalf("adopt launchd fd: %v", err)
	}
	defer cleanup()
	if adopted == nil {
		t.Fatal("adopted listener is nil")
	}

	// The socket mode must be unchanged by adoption — launchd controls it.
	info, err := os.Stat(sock)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode().Perm()&0o002 != 0 {
		t.Errorf("launchd-mode socket became world-writable %o; engine must not chmod", info.Mode().Perm())
	}
}

// Legacy --socket path must still work (osascript fallback) and keep the
// 0666 workaround so the desktop user can connect. Documented as legacy.
func TestOpenBridgeListenerLegacySocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix sockets are macOS/Linux only")
	}
	// macOS caps Unix socket paths at 104 bytes; use a short fixed path.
	sock := "/tmp/ace-legacy-test.sock"
	os.Remove(sock)

	ln, cleanup, err := openBridgeListener(sock, -1)
	if err != nil {
		t.Fatalf("legacy listen: %v", err)
	}
	defer cleanup()
	if ln == nil {
		t.Fatal("listener is nil")
	}
	info, err := os.Stat(sock)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode().Perm()&0o666 != 0o666 {
		t.Errorf("legacy socket mode %o, want 0666 for desktop user", info.Mode().Perm())
	}
}

func TestOpenBridgeListenerRejectsNoTarget(t *testing.T) {
	if _, _, err := openBridgeListener("", -1); err == nil {
		t.Fatal("expected error when neither socket nor launchd fd given")
	}
}
