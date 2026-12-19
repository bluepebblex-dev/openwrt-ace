package main

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

// 连通性 / 出口验证基准。两个默认值故意保留 scheme 差异：
//   - lanPlaneProbe 用 HTTPS：域名按分流规则出国，在 bypass 模式下正好验证
//     「出国流量走代理」这条路本身（见 lanplane.go 的注释）。
//   - 其余调用点用明文 HTTP：warmup 通过高 RTT 中继时不该额外付 TLS 握手，
//     mihomo url-test 配置只接受单个 URL，underlay 检查是手写 SOCKS5 + HTTP。
//
// ACE_PROBE_URLS 可覆盖基准列表（逗号分隔，空白修剪，非法项丢弃）。
// 未设置或全非法时回退到上面的历史默认值，行为与老版本完全一致。
const (
	defaultProbeURL      = "https://www.gstatic.com/generate_204"
	defaultPlainProbeURL = "http://www.gstatic.com/generate_204"
)

func probeURLs() []string {
	if strings.TrimSpace(os.Getenv("ACE_PROBE_URLS")) == "" {
		return []string{defaultProbeURL}
	}
	var out []string
	for _, s := range strings.Split(os.Getenv("ACE_PROBE_URLS"), ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return []string{defaultProbeURL}
	}
	return out
}

// probePlainURL 返回明文 HTTP 基准，供刻意避开 TLS 握手的调用点使用。
// 默认返回历史明文 URL；配置 ACE_PROBE_URLS 后优先取第一个 http:// 项，
// 若配置的全是 https，则把第一项的 scheme 降为 http（SOCKS5 检查发明文
// 请求，必须如此），显式 443 端口一并去掉。
func probePlainURL() string {
	raw := os.Getenv("ACE_PROBE_URLS")
	if strings.TrimSpace(raw) == "" {
		return defaultPlainProbeURL
	}
	urls := probeURLs()
	for _, u := range urls {
		if strings.HasPrefix(u, "http://") {
			return u
		}
	}
	u, err := url.Parse(urls[0])
	if err != nil {
		return defaultPlainProbeURL
	}
	u.Scheme = "http"
	if u.Port() == "443" {
		u.Host = u.Hostname()
	}
	return u.String()
}

// probeUnderlayTarget 把明文基准拆成 SOCKS5 目标地址与 HTTP 请求行。
// 端口缺省 80，域名原样传给 socks5Dial（SOCKS5h，由出口侧解析，不依赖
// 本机 DNS）。
func probeUnderlayTarget() (addr, requestPath string, err error) {
	u, err := url.Parse(probePlainURL())
	if err != nil {
		return "", "", fmt.Errorf("underlay 探测 URL 非法: %w", err)
	}
	host := u.Hostname()
	if host == "" {
		return "", "", fmt.Errorf("underlay 探测 URL 缺少主机名: %q", u.String())
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(host, port), u.RequestURI(), nil
}
