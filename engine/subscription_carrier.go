package main

// Subscription carrier ("订阅前置"): a Clash subscription supplies the node the
// WARP tunnel is dialled from. The tunnel itself is unchanged — WARP still
// terminates at Cloudflare; only the hop that carries it is one the user owns,
// which is what turns "a WARP exit" into an exit that keeps the carrier's
// address family and reputation.
//
// The node's YAML is kept verbatim (see internal/subscription) and spliced into
// the generated config, with the outermost WARP outbound pointed at it through
// mihomo's dialer-proxy. That is the same mechanism the WARP-in-WARP chain and
// the OpenVPN exit already use, so nothing new happens at runtime.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/filelock"
	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/subscription"
)

const (
	subCacheName = "subscription.json"
	// subCacheTTL is how long a fetched list is reused. Connect happens often
	// (retries, repairs); re-downloading on each attempt would add a round trip
	// to every one of them and hammer the panel.
	subCacheTTL = 10 * time.Minute
)

// subCacheFile is the on-disk list with the URL it came from.
// Groups is optional: caches written before group support had no groups and
// are refreshed once when a group mode is selected.
type subCacheFile struct {
	URL    string             `json:"url"`
	At    time.Time          `json:"at"`
	Nodes []subscription.Node `json:"nodes"`
	Groups []subscription.Group `json:"groups,omitempty"`
}

func subCachePath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, subCacheName), nil
}

func loadSubCache() (subCacheFile, bool) {
	p, err := subCachePath()
	if err != nil {
		return subCacheFile{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return subCacheFile{}, false
	}
	var f subCacheFile
	if json.Unmarshal(raw, &f) != nil {
		return subCacheFile{}, false
	}
	return f, true
}

func saveSubCache(f subCacheFile) error {
	p, err := subCachePath()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return filelock.WithLock(p, func() error {
		return writeVPNGateFile(p, raw)
	})
}

// fetchSubscription returns the nodes for rawURL, preferring the cache when it
// is fresh for this URL. When the panel cannot be reached the last good list is
// returned instead: a session that worked five minutes ago should not break
// because the subscription host is momentarily unreachable — and a connect must
// not fail just because the account's panel is down.
func fetchSubscription(rawURL string, force bool) ([]subscription.Node, error) {
	cfg, err := fetchSubscriptionFull(rawURL, force)
	if err != nil {
		return nil, err
	}
	return cfg.Nodes, nil
}

// fetchSubscriptionFull returns nodes and the subscription's own proxy-groups.
// It shares the on-disk cache with fetchSubscription and keeps working from the
// last good snapshot if the panel is momentarily unreachable.
func fetchSubscriptionFull(rawURL string, force bool) (subscription.Config, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return subscription.Config{}, errors.New("订阅地址为空")
	}
	cache, haveCache := loadSubCache()
	cacheUsable := haveCache && cache.URL == rawURL && len(cache.Nodes) > 0
	if cacheUsable && !force && time.Since(cache.At) < subCacheTTL {
		return subscription.Config{Nodes: cache.Nodes, Groups: cache.Groups}, nil
	}
	cfg, err := subscription.FetchFull(rawURL)
	if err != nil {
		if cacheUsable {
			stageMsg(fmt.Sprintf("订阅拉取失败（%v），沿用 %s 的缓存节点", err, humanAge(time.Since(cache.At))))
			return subscription.Config{Nodes: cache.Nodes, Groups: cache.Groups}, nil
		}
		return subscription.Config{}, err
	}
	if err := saveSubCache(subCacheFile{URL: rawURL, At: time.Now(), Nodes: cfg.Nodes, Groups: cfg.Groups}); err != nil {
		// A cache write failure is not fatal: the nodes are already in hand.
		fmt.Fprintln(os.Stderr, errPal.warn("订阅缓存未写入: "+err.Error()))
	}
	return cfg, nil
}

// chainDialForcesIPv4 reports whether the chain's outermost hop must be
// dialled over IPv4 only. In VPN/TUN mode a dual-stack answer for the carrier
// can pick an IPv6 address that accepts TCP but never forwards, so the
// session connects and then stalls on every request. Pinning the chain hop to
// IPv4 (upstream usque-app 0.4.1 does the same for its chain exits) avoids
// that; proxy-only desktop sessions keep dual-stack so IPv6 direct rules are
// unaffected.
func chainDialForcesIPv4(opts options) bool {
	return opts.tunMode
}

// forceProxyIPv4YAML pins one proxy item's egress address family to IPv4 via
// mihomo's common proxy option `ip-version: ipv4` (it only affects how the
// proxy's own server domain is resolved and dialled). raw is one list item in
// the shape parseClash/parseURIs emit: `  - name: …` followed by
// 4-space-indented keys. Idempotent; rewrites an existing ip-version line and
// leaves every other line verbatim.
func forceProxyIPv4YAML(raw string) string {
	lines := strings.Split(raw, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return raw
	}
	// Flow mapping: `- {name: x, type: http, …}`.
	if t := strings.TrimSpace(lines[0]); strings.HasPrefix(t, "- {") && strings.HasSuffix(t, "}") {
		if strings.Contains(t, "ip-version:") {
			return raw
		}
		idx := strings.LastIndex(lines[0], "}")
		lines[0] = strings.TrimRight(lines[0][:idx], " ") + ", ip-version: ipv4}"
		return strings.Join(lines, "\n")
	}
	pad := "    "
	for i := 1; i < len(lines); i++ {
		body := strings.TrimSpace(lines[i])
		if body == "" {
			continue
		}
		if indent := len(lines[i]) - len(strings.TrimLeft(lines[i], " ")); indent > 0 {
			pad = strings.Repeat(" ", indent)
		}
		break
	}
	for i := 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "ip-version:") {
			lines[i] = pad + "ip-version: ipv4"
			return strings.Join(lines, "\n")
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[0], pad+"ip-version: ipv4")
	out = append(out, lines[1:]...)
	return strings.Join(out, "\n")
}

// resolveSubscriptionCarrier fills opts.subProxyRaw/subProxyGroupsRaw/subProxyName
// for rendering. Two modes:
//   - subGroup set: inject the whole subscription (all proxies + proxy-groups)
//     and point dialer-proxy at the named group, so mihomo's own url-test /
//     load-balance / fallback logic picks and fails over between nodes.
//   - otherwise: pinned node first; when the panel has rotated it away, the
//     fastest reachable node takes over so the session still connects (and says so).
func resolveSubscriptionCarrier(opts *options) error {
	if !opts.subCarrier {
		return nil
	}
	cfg, err := fetchSubscriptionFull(opts.subURL, false)
	if err != nil {
		return fmt.Errorf("订阅前置不可用: %w", err)
	}
	nodes := cfg.Nodes

	if group := strings.TrimSpace(opts.subGroup); group != "" {
		var chosen *subscription.Group
		for i := range cfg.Groups {
			if cfg.Groups[i].Name == group {
				chosen = &cfg.Groups[i]
				break
			}
		}
		if chosen == nil {
			names := make([]string, 0, len(cfg.Groups))
			for _, g := range cfg.Groups {
				names = append(names, g.Name+"("+g.Type+")")
			}
			return fmt.Errorf("订阅前置：找不到组「%s」；订阅里的组有: %s", group, strings.Join(names, "、"))
		}
		// Keep every node's YAML verbatim. In group mode we deliberately do not
		// rewrite nodes with `ip-version: ipv4`: that would mutate wireguard /
		// masque / openvpn blocks and break mihomo parsing.
		parts := make([]string, 0, len(nodes)+len(cfg.Groups))
		for _, n := range nodes {
			parts = append(parts, n.Raw)
		}
		gparts := make([]string, 0, len(cfg.Groups))
		for _, g := range cfg.Groups {
			gparts = append(gparts, g.Raw)
		}
		opts.subProxyRaw = strings.Join(parts, "\n")
		opts.subProxyGroupsRaw = strings.Join(gparts, "\n")
		opts.subProxyName = chosen.Name
		stageMsg(fmt.Sprintf("订阅前置已就绪：组「%s」（%s，%d 个成员，%d 个节点）", chosen.Name, chosen.Type, len(chosen.Proxies), len(nodes)))
		return nil
	}

	forceV4 := chainDialForcesIPv4(*opts)
	network := "tcp"
	if forceV4 {
		network = "tcp4"
	}
	lat := subscription.LatenciesOn(nodes, 2*time.Second, 12, network)
	node, ok := subscription.Pick(nodes, opts.subNode, lat)
	if !ok {
		return errors.New("订阅前置：没有可用节点")
	}
	if opts.subNode != "" && node.Name != opts.subNode {
		stageMsg(fmt.Sprintf("订阅里找不到固定节点「%s」（已轮换？），改用最快的 %s", opts.subNode, node.Name))
	}
	raw := node.Raw
	if forceV4 {
		raw = forceProxyIPv4YAML(raw)
	}
	opts.subProxyRaw = raw
	opts.subProxyGroupsRaw = ""
	opts.subProxyName = node.Name
	suffix := ""
	if forceV4 {
		suffix = "，VPN 模式链式拨号强制 IPv4"
	}
	stageMsg(fmt.Sprintf("订阅前置已就绪：%s（%s:%d）%s", node.Name, node.Server, node.Port, suffix))
	return nil
}

// injectCarrierDialer points the first outbound in proxyBody at the carrier
// node. The first item is the outermost hop by construction: the single WARP
// outbound, the chain's outer half, or the base under a Psiphon/OpenVPN exit.
// Everything above it then reaches the internet through the subscription node.
func injectCarrierDialer(proxyBody, name string) string {
	if name == "" {
		return proxyBody
	}
	lines := strings.Split(proxyBody, "\n")
	for i, ln := range lines {
		if !strings.HasPrefix(ln, "  - ") {
			continue
		}
		out := make([]string, 0, len(lines)+1)
		out = append(out, lines[:i+1]...)
		out = append(out, "    dialer-proxy: "+yamlScalar(quoted(name)))
		out = append(out, lines[i+1:]...)
		return strings.Join(out, "\n")
	}
	return proxyBody
}

// humanAge renders a cache age the way the log lines read best.
func humanAge(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒前", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	}
	return fmt.Sprintf("%d 小时前", int(d.Hours()))
}

// isUDPOnlyProxyType reports whether a proxy's transport is UDP-only, so a
// TCP dial to its port cannot measure its reachability. WireGuard / AmneziaWG
// fall here; mihomo health-checks them over UDP inside a url-test group.
func isUDPOnlyProxyType(typ string) bool {
	t := strings.ToLower(typ)
	return strings.Contains(t, "wireguard") || strings.Contains(t, "wg")
}
