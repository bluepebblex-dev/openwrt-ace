package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFirstIPv4(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"2: br-lan    inet 192.168.50.1/24 scope global br-lan\\       valid_lft forever", "192.168.50.1"},
		{"inet 10.0.0.2/8 brd 10.255.255.255 scope global", "10.0.0.2"},
		{"inet 127.0.0.1/8 scope host lo", ""},
		{"", ""},
		{"inet6 fe80::1/64 scope link", ""},
	}
	for _, c := range cases {
		if got := firstIPv4(c.in); got != c.want {
			t.Errorf("firstIPv4(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLanIPv4LocalhostFallback(t *testing.T) {
	// 真机形态无法在 CI 断言（br-lan 不存在），只验证：函数总能返回或返回空，
	// 且非空时是合法 IPv4。
	ip := lanIPv4()
	if ip == "" {
		return
	}
	if net.ParseIP(ip) == nil || net.ParseIP(ip).To4() == nil {
		t.Fatalf("lanIPv4 返回非法地址 %q", ip)
	}
}

func TestRouterDeployedShape(t *testing.T) {
	// 不断言真假（CI 机器上不存在 init.d），只确保调用不会 panic 且耗时可控。
	start := time.Now()
	routerDeployed()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("routerDeployed 耗时异常: %v", d)
	}
}

// 事故回归 1（2026-11-19 v1.10.1）：探测端点单点不可达时，保底逻辑曾把每个
// 好端点都误杀、connect 无限循环。现在多个基准任一通即通过——用本地 HTTP
// 服务模拟「第一个基准 500、第二个 204」，把这个判断钉死在测试里。
func TestLanPlaneProbeAnyLiveBase(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer dead.Close()
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer live.Close()

	t.Setenv("ACE_PROBE_URLS", dead.URL+"/bad, "+live.URL+"/good")
	if err := lanPlaneProbe(context.Background(), 3*time.Second); err != nil {
		t.Fatalf("第二个基准可用时应判成功, got %v", err)
	}

	// 全部失败时必须返回最后一个错误，不能静默成功。
	dead2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer dead2.Close()
	t.Setenv("ACE_PROBE_URLS", dead.URL+"/bad, "+dead2.URL+"/worse")
	if err := lanPlaneProbe(context.Background(), 3*time.Second); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("全部基准失败时应返回最后一个错误(含 503), got %v", err)
	}
}

// 事故回归 2（2026-11-19）：真机上 `ip -4 -o addr show dev br-lan` 必须优先
// 于扫描所有网卡——双 NAT 下 WAN 也是 RFC1918，扫描会拿 WAN 地址去当 LAN
// 探测源，测错接口。用 fake `ip` 命令钉死这条优先级。
func TestLanIPv4PrefersBRLANCommand(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "ip")
	body := "#!/bin/sh\nprintf '6: br-lan    inet 192.168.50.1/24 scope global br-lan\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if got := lanIPv4(); got != "192.168.50.1" {
		t.Fatalf("应优先用 ip 命令返回的 br-lan 地址, got %q", got)
	}
}

// 事故回归 3（2026-11-19 第三次断网）：TUN 出现晚于 init.d post_up 的 180s
// 窗口，fw zone 落地由 /var/run/ace-ready 标记保证。connect 必须等到标记
// 出现才宣告成功，否则 LAN→TUN 的 FORWARD 全被 fw4 丢弃。用临时文件模拟
// 「标记晚到」和「超时未到」两种结局——这是事故里最容易写错的一环。
func TestWaitReadyFlagLateArrival(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ace-ready")
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = os.WriteFile(path, nil, 0o644)
	}()
	if !waitReadyFlag(context.Background(), 3*time.Second, path) {
		t.Fatal("标记在超时前出现时应返回 true")
	}
}

func TestWaitReadyFlagTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ace-ready")
	if waitReadyFlag(context.Background(), 300*time.Millisecond, path) {
		t.Fatal("标记未出现时应返回 false")
	}

	// ctx 取消必须立刻退出，不能干等整个 timeout。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if waitReadyFlag(ctx, 10*time.Second, path) {
		t.Fatal("已取消的 ctx 应返回 false")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("取消后没有立刻返回, 耗时 %v", d)
	}
}
