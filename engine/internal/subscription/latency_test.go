package subscription

import (
	"net"
	"strconv"
	"testing"
	"time"
)

func listeningV4(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("port %q: %v", portStr, err)
	}
	return host, port
}

func TestLatencyOnPinsDialNetwork(t *testing.T) {
	host, port := listeningV4(t)
	if ms := LatencyOn(Node{Server: host, Port: port}, time.Second, "tcp4"); ms <= 0 {
		t.Fatalf("LatencyOn(tcp4) = %d, want > 0", ms)
	}
	lat := LatenciesOn([]Node{{Name: "a", Server: host, Port: port}}, time.Second, 4, "tcp4")
	if lat["a"] <= 0 {
		t.Fatalf("LatenciesOn(tcp4)[a] = %d, want > 0", lat["a"])
	}
}
