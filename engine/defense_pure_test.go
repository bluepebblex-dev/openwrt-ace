package main

import (
	"net"
	"net/netip"
	"testing"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// 本文件给「事故复盘里写了、却零测试覆盖」的纯判定补网。
// 全部是纯函数测试，零生产代码改动——最低风险的一批。

// ===== DNS 分流：「不抢53」事故的核心判定 =====

// domesticDNS 只认名单内的国内 resolver，避免把污染结果当国内答案。
// 空/全国外/混合三种结局必须稳定，否则 DNS 分流会在用户改配置后静默失效。
func TestDomesticDNS(t *testing.T) {
	cases := []struct {
		name string
		dns  string
		want string
	}{
		{"空配置走默认(含国内)", "", "223.5.5.5"},
		{"单个国内", "114.114.114.114", "114.114.114.114"},
		{"国外在前国内在后 → 挑国内", "8.8.8.8, 223.5.5.5", "223.5.5.5"},
		{"全国外 → 空(跳过分流)", "8.8.8.8, 1.1.1.1", ""},
		{"国内 IPv6", "2400:3200::1", "2400:3200::1"},
		{"带空白", " 119.29.29.29 , 8.8.8.8 ", "119.29.29.29"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := options{dns: c.dns}
			if got := domesticDNS(o); got != c.want {
				t.Fatalf("domesticDNS(%q)=%q, want %q", c.dns, got, c.want)
			}
		})
	}
}

// foreignDNS 是国内镜面：跳过国内/私网/回环/链路本地，避免把本地 resolver
// 当国外出口——那是"DNS 分流把 127.0.0.1 送出国"的经典事故。
func TestForeignDNS(t *testing.T) {
	cases := []struct {
		name string
		dns  string
		want string
	}{
		{"全国内 → 空", "223.5.5.5, 114.114.114.114", ""},
		{"国内在前国外在后 → 挑国外", "223.5.5.5, 8.8.8.8", "8.8.8.8"},
		{"私网跳过", "192.168.1.1, 1.1.1.1", "1.1.1.1"},
		{"回环跳过", "127.0.0.1, 8.8.8.8", "8.8.8.8"},
		{"链路本地跳过", "169.254.1.1, 9.9.9.9", "9.9.9.9"},
		{"全私网 → 空", "127.0.0.1, 192.168.1.1", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := options{dns: c.dns}
			if got := foreignDNS(o); got != c.want {
				t.Fatalf("foreignDNS(%q)=%q, want %q", c.dns, got, c.want)
			}
		})
	}
}

func TestIsDomesticResolver(t *testing.T) {
	for _, s := range []string{"223.5.5.5", "119.29.29.29", "2400:3200::1"} {
		if !isDomesticResolver(s) {
			t.Fatalf("%s 应判为国内 resolver", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "127.0.0.1", "", "223.5.5.6"} {
		if isDomesticResolver(s) {
			t.Fatalf("%s 不应判为国内 resolver", s)
		}
	}
}

// ===== ICMP 数据面回包解析：验证隧道真的在传数据 =====

// echoReplyBytes 构造一个合法的 ICMP Echo Reply 报文（含 seq）。
func echoReplyBytes(t *testing.T, v6 bool, seq int) []byte {
	t.Helper()
	var typ icmp.Type = ipv4.ICMPTypeEchoReply
	if v6 {
		typ = ipv6.ICMPTypeEchoReply
	}
	m := icmp.Message{
		Type: typ,
		Code: 0,
		Body: &icmp.Echo{ID: 0x1234, Seq: seq, Data: []byte("payload")},
	}
	b, err := m.Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// parseEchoSeq 只接受 IPv4 Echo Reply，且必须取回原始 seq——
// 数据面验证靠 seq 匹配发出去的探测包，取错会把别人的回包当自己的。
func TestParseEchoSeq(t *testing.T) {
	got, ok := parseEchoSeq(echoReplyBytes(t, false, 42))
	if !ok || got != 42 {
		t.Fatalf("合法 v4 回包应解析出 seq=42, got %d ok=%v", got, ok)
	}

	// 畸形包、空包必须拒绝，不能 panic、不能误报成功。
	for _, b := range [][]byte{nil, {}, {0xff, 0xff, 0xff}} {
		if _, ok := parseEchoSeq(b); ok {
			t.Fatalf("畸形包 %v 不应解析成功", b)
		}
	}

	// Echo Request（不是 Reply）必须拒绝。
	req := icmp.Message{
		Type: ipv4.ICMPTypeEcho,
		Code: 0,
		Body: &icmp.Echo{ID: 1, Seq: 7, Data: []byte("x")},
	}
	raw, err := req.Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := parseEchoSeq(raw); ok {
		t.Fatal("Echo Request 不应被当作 Reply")
	}
}

// parseEchoSeqFor 按目标地址族选 ICMPv4/ICMPv6 类型——
// 嵌套隧道里两族都可能跑，类型选错会把有效回包全丢。
func TestParseEchoSeqForBothFamilies(t *testing.T) {
	v4 := netip.MustParseAddr("162.159.192.1")
	v6 := netip.MustParseAddr("2606:4700::1")

	if got, ok := parseEchoSeqFor(v4, echoReplyBytes(t, false, 11)); !ok || got != 11 {
		t.Fatalf("v4 目标应解析 v4 回包 seq=11, got %d ok=%v", got, ok)
	}
	if got, ok := parseEchoSeqFor(v6, echoReplyBytes(t, true, 22)); !ok || got != 22 {
		t.Fatalf("v6 目标应解析 v6 回包 seq=22, got %d ok=%v", got, ok)
	}
	// 族不匹配：v4 目标收到 v6 回包必须拒绝。
	if _, ok := parseEchoSeqFor(v4, echoReplyBytes(t, true, 33)); ok {
		t.Fatal("v4 目标不应接受 v6 回包")
	}
}

// ===== 地址族与探测统计 =====

func TestIsV6Addr(t *testing.T) {
	cases := []struct {
		name string
		addr net.Addr
		want bool
	}{
		{"v4 UDP", &net.UDPAddr{IP: net.ParseIP("1.2.3.4")}, false},
		{"v6 UDP", &net.UDPAddr{IP: net.ParseIP("2606:4700::1")}, true},
		{"v4 IPAddr", &net.IPAddr{IP: net.ParseIP("162.159.192.1")}, false},
		{"v6 IPAddr", &net.IPAddr{IP: net.ParseIP("2400:3200::1")}, true},
		{"unknown type", &net.TCPAddr{IP: net.ParseIP("2606:4700::1")}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isV6Addr(c.addr); got != c.want {
				t.Fatalf("isV6Addr(%v)=%v, want %v", c.addr, got, c.want)
			}
		})
	}
}

func TestPingSummaryAndLossFraction(t *testing.T) {
	if got := pingSummary(0, 0); got != 0 {
		t.Fatalf("无样本时均值应为 0, got %v", got)
	}
	if got := pingSummary(100, 4); got != 25 {
		t.Fatalf("4 个样本共 100 应均值 25, got %v", got)
	}
	if got := lossFraction(3, 0); got != 0 {
		t.Fatalf("count=0 应返回 0 防除零, got %v", got)
	}
	if got := lossFraction(3, 4); got != 0.25 {
		t.Fatalf("丢 1/4 应 0.25, got %v", got)
	}
}
