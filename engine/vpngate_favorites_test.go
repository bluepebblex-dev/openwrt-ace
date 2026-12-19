package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestVPNGateFavoritesRoundTrip(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	if got := vpnGateFavoriteIDs(); len(got) != 0 {
		t.Fatalf("fresh store must be empty, got %v", got)
	}
	on, err := toggleVPNGateFavorite("JP-203.0.113.9-443")
	if err != nil || !on {
		t.Fatalf("first toggle: starred=%v err=%v", on, err)
	}
	on, err = toggleVPNGateFavorite("US-198.51.100.4-1194")
	if err != nil || !on {
		t.Fatalf("second toggle: starred=%v err=%v", on, err)
	}
	want := []string{"JP-203.0.113.9-443", "US-198.51.100.4-1194"}
	if got := vpnGateFavoriteIDs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	// Star state survives a fresh read: the pool cache being rewritten must
	// never be able to erase a favorite.
	p, err := vpnGateFavoritesPath()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("favorites file mode: stat=%v err=%v", st, err)
	}
	on, err = toggleVPNGateFavorite("JP-203.0.113.9-443")
	if err != nil || on {
		t.Fatalf("unstar: starred=%v err=%v", on, err)
	}
	if got := vpnGateFavoriteIDs(); len(got) != 1 || got[0] != "US-198.51.100.4-1194" {
		t.Fatalf("after unstar: %v", got)
	}
}

func TestVPNGateFavoritesSurviveCacheRefresh(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	_, _ = toggleVPNGateFavorite("JP-1.2.3.4-443")
	saveVPNGateCache([]vpnGateNode{{IP: "5.6.7.8", Port: 443, Proto: "tcp", Profile: "x"}})
	if _, err := os.Stat(filepath.Join(home, vpnGateFavoritesName)); err != nil {
		t.Fatalf("favorites file vanished after cache refresh: %v", err)
	}
	if got := vpnGateFavoriteIDs(); len(got) != 1 {
		t.Fatalf("favorite lost after cache refresh: %v", got)
	}
}

func TestOfflineFavoriteCanBeRemoved(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	node := vpnGateNode{CountryShort: "JP", IP: "192.0.2.9", Port: 443, Proto: "tcp"}
	id := node.id()
	live := []vpnGateNode{node}

	if canToggleVPNGateFavorite(id, nil) {
		t.Fatal("a never-seen id must not be starred")
	}
	if _, err := toggleVPNGateFavorite(id); err != nil {
		t.Fatal(err)
	}
	if !canToggleVPNGateFavorite(id, live) || !canToggleVPNGateFavorite(id, nil) {
		t.Fatal("an offline favorite must stay toggleable, including unstar")
	}
	if on, err := toggleVPNGateFavorite(id); err != nil || on {
		t.Fatalf("unstar offline favorite: starred=%v err=%v", on, err)
	}
	if canToggleVPNGateFavorite(id, nil) {
		t.Fatal("after unstar the id must be rejected again")
	}
}

func TestSortVPNGateNodesByModeKeepsDefault(t *testing.T) {
	mk := func() []vpnGateNode {
		return []vpnGateNode{
			{CountryShort: "JP", IP: "203.0.113.1", Proto: "tcp", Profile: "p", Class: "datacenter", Score: 10, Speed: 100, PingMS: 80},
			{CountryShort: "JP", IP: "203.0.113.2", Proto: "udp", Profile: "p", Class: "residential", Score: 90, Speed: 900, PingMS: 10},
			{CountryShort: "US", IP: "203.0.113.3", Proto: "tcp", Profile: "p", Class: "residential", Score: 50, Speed: 500, PingMS: 40},
		}
	}
	for _, mode := range []string{"", "latency", "unknown"} {
		a, b := mk(), mk()
		sortVPNGateNodesByLatency(a)
		sortVPNGateNodesByMode(b, mode)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("mode %q changed the historical order: %v vs %v", mode, a, b)
		}
	}
	rated := mk()
	sortVPNGateNodesByMode(rated, "rating")
	if rated[0].CountryShort != "JP" || rated[0].Proto != "udp" {
		t.Fatalf("rating sort should lead with the highest score: %+v", rated[0])
	}
	fast := []vpnGateNode{
		{IP: "203.0.113.1", Proto: "tcp", Profile: "p", Class: "residential", MeasuredBps: 100},
		{IP: "203.0.113.2", Proto: "tcp", Profile: "p", Class: "residential", MeasuredBps: 9000, Speed: 10},
	}
	sortVPNGateNodesByMode(fast, "speed")
	if fast[0].MeasuredBps != 9000 {
		t.Fatalf("speed sort must lead with measured throughput: %+v", fast[0])
	}
}

func TestProbeVPNGateLatencyMarksMeasuredAndSkipsUDP(t *testing.T) {
	nodes := []vpnGateNode{
		{IP: "203.0.113.1", Port: 443, Proto: "tcp", Profile: "p"},
		{IP: "203.0.113.2", Port: 443, Proto: "udp", Profile: "p"},
	}
	probeVPNGateLatency(context.Background(), nodes, func(ctx context.Context, addr string) (net.Conn, error) {
		if addr == "203.0.113.2:443" {
			t.Fatalf("UDP node must never be TCP-probed")
		}
		// A non-zero reading makes the test independent of clock granularity.
		time.Sleep(2 * time.Millisecond)
		return &stubVPNConn{}, nil
	})
	if !nodes[0].LatencyMeasured || nodes[0].LatencyMS <= 0 {
		t.Fatalf("TCP node must carry a measured latency: %+v", nodes[0])
	}
	if nodes[1].LatencyMeasured || nodes[1].LatencyMS != 0 {
		t.Fatalf("UDP node must stay unmeasured: %+v", nodes[1])
	}
	if got := nodes[1].displayPing(); got != 0 {
		t.Fatalf("unmeasured displayPing must be 0, got %d", got)
	}
}

type stubVPNConn struct{}

func (*stubVPNConn) Read([]byte) (int, error)         { return 0, net.ErrClosed }
func (*stubVPNConn) Write([]byte) (int, error)        { return 0, net.ErrClosed }
func (*stubVPNConn) Close() error                     { return nil }
func (*stubVPNConn) LocalAddr() net.Addr              { return nil }
func (*stubVPNConn) RemoteAddr() net.Addr             { return nil }
func (*stubVPNConn) SetDeadline(time.Time) error      { return nil }
func (*stubVPNConn) SetReadDeadline(time.Time) error  { return nil }
func (*stubVPNConn) SetWriteDeadline(time.Time) error { return nil }
