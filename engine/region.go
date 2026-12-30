package main

import (
	"fmt"
	"strings"
)

// WARP 出口地区偏好（对齐上游 usque-app v0.4.1 的「WARP exit region」）：
// 用户指定期望的出口地区（ISO alpha-2 列表），连接时只在这类端点里挑；
// 连上后若探测发现实际落点不符，最多轮换 regionRotateLimit 次端点；
// 探测拿不到地理位置应答时保持连接（不把用户踢下线）。

// regionNoMatchError reports a filtered scan that did find working endpoints
// but none of them matched the preference. Deliberately distinct from "nothing
// works": the caller must surface it instead of falling back to a protocol
// whose exit cannot be chosen.
type regionNoMatchError struct {
	working int
	desc    string
}

func (e *regionNoMatchError) Error() string {
	return fmt.Sprintf("扫描得到 %d 个可用端点，但没有符合过滤条件（%s）的端点；可换一个地区或稍后重试", e.working, e.desc)
}

// regionFilterLabel renders the active positive/negative filters for logs and
// error lines, e.g. "地区 US, SG；排除 CN".
func regionFilterLabel(opts options) string {
	var parts []string
	if len(opts.countries) > 0 {
		parts = append(parts, "地区 "+regionWantLabel(opts.countries))
	}
	if len(opts.colos) > 0 {
		parts = append(parts, "节点 "+strings.ToUpper(strings.Join(opts.colos, ",")))
	}
	if len(opts.dropCountries) > 0 {
		parts = append(parts, "排除地区 "+regionWantLabel(opts.dropCountries))
	}
	if len(opts.dropColos) > 0 {
		parts = append(parts, "排除节点 "+strings.ToUpper(strings.Join(opts.dropColos, ",")))
	}
	if len(parts) == 0 {
		return "无"
	}
	return strings.Join(parts, "；")
}

// regionRotateLimit bounds how many times the guard rotates a healthy session
// whose exit country keeps disagreeing with the user's preference. Past the
// limit the session stays connected with a warning instead of spinning.
const regionRotateLimit = 3

// warpFiltersApply reports whether endpoint filters (-country / -node /
// -exclude-node / -exclude-country) can be honored for this connect: plain
// WARP (wg/awg) only, regardless of whether a positive -country was given.
// MASQUE exits are chosen by Cloudflare, a chain's hops are picked by its
// carrier, and Psiphon/OpenVPN have their own region options.
func warpFiltersApply(opts options) bool {
	if opts.openvpnMode || opts.psiphonMode || opts.subCarrier || opts.through != "" {
		return false
	}
	return opts.proto == protoWG || opts.proto == protoAWG
}

// regionPrefApplies reports whether an exit-region mismatch check should run
// for this connect: plain WARP with an explicit -country preference only.
func regionPrefApplies(opts options) bool {
	return len(opts.countries) > 0 && warpFiltersApply(opts)
}

// regionWanted normalises a preference list to the upper-case set used by the
// scan filter and the probe comparison.
func regionWanted(countries []string) map[string]struct{} {
	out := make(map[string]struct{}, len(countries))
	for _, c := range countries {
		if cc := strings.ToUpper(strings.TrimSpace(c)); cc != "" {
			out[cc] = struct{}{}
		}
	}
	return out
}

// regionWantLabel renders the preference for log/error lines ("US, SG").
func regionWantLabel(countries []string) string {
	up := make([]string, 0, len(countries))
	for _, c := range countries {
		if cc := strings.ToUpper(strings.TrimSpace(c)); cc != "" {
			up = append(up, cc)
		}
	}
	return strings.Join(up, ", ")
}

// regionMismatchResult reports whether a probe's edge location (nodeISO)
// contradicts the preference. known=false means the probe gave no location at
// all (ipify-only answer, IPv6-only session): that is "no answer", not a
// mismatch — the session stays connected.
func regionMismatchResult(countries []string, nodeISO string) (mismatch, known bool) {
	want := regionWanted(countries)
	if len(want) == 0 {
		return false, false
	}
	iso := strings.ToUpper(strings.TrimSpace(nodeISO))
	if iso == "" {
		return false, false
	}
	_, ok := want[iso]
	return !ok, true
}

// stateRegionMismatch applies the preference persisted on the session state
// to a live guard probe.
func stateRegionMismatch(st clientState, nodeISO string) bool {
	if st.ExitCountries == "" {
		return false
	}
	if st.OpenVPNMode || st.PsiphonMode {
		return false
	}
	mismatch, known := regionMismatchResult(splitStoredList(st.ExitCountries), nodeISO)
	return known && mismatch
}
