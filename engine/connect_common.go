package main

import (
	"fmt"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/core"
)

// D1 公共骨架的第一批：只收「逐字重复、无事故注释、无状态机」的片段。
// 重试循环、失败重扫、清理残留、连接预算与看门狗全部留在各 connect 路径
// 原处——那些是事故后加的防御逻辑（D5），在集成测试铺够之前不动。

// applyDefaultPorts fills the mixed/api ports every connect path needs before
// any account or scan work. All three exits used to carry these six identical
// lines; keeping one copy means a port-default change cannot drift between
// exits.
func applyDefaultPorts(opts *options) {
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
}

// selectCandidateEndpoints picks the endpoints a connect attempt should try.
// -pick pins exactly one (unknown pick is an error); otherwise every working
// cached endpoint is tried in cached best-first order, capped at
// connectMaxAttempts. An empty result is returned, not interpreted: the caller
// decides how to rescan, because each exit retries through its own entry point
// (runConnectCmd / runConnectPsiphon / runConnectOpenVPN) with its own message.
func selectCandidateEndpoints(results []cachedEndpoint, pick string) ([]cachedEndpoint, error) {
	if pick != "" {
		best, ok := pickForced(results, pick)
		if !ok {
			return nil, fmt.Errorf("endpoint %q not in the cached scan (is -proto correct? try --scan-now)", pick)
		}
		return []cachedEndpoint{best}, nil
	}
	var cands []cachedEndpoint
	for _, ce := range results {
		if ce.Working && ce.Endpoint != "" {
			cands = append(cands, ce)
		}
	}
	if len(cands) > connectMaxAttempts {
		cands = cands[:connectMaxAttempts]
	}
	return cands, nil
}
