package main

import (
	"fmt"
	"os"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/core"
)

// D1 骨架归一的第二批：三套 connect 路径里逐字相同的「入口清理」与
// 「成功收尾」。这两块没有事故防御、没有状态机、三套语义完全一致，
// 差异（Psiphon 的 sidecar PID、Inner 的 ProxyWarn）显式留在调用方。
//
// 刻意没有抽重试循环和失败分类：Inner 单层 + 标 dead + 预算 + PortInUse
// 短路，Psiphon/OpenVPN 故意不标 dead，OpenVPN 还是双层（端点×中继）
// 并额外处理 slowRelay / 速度门。那是语义差异，不是重复代码；合并只会
// 把事故防御藏进回调里，见 TECH_DEBT.md D1。

// sweepStaleProcesses 起核前扫掉上次崩溃残留的核心进程并释放本会话端口。
// 三套路径此前各带一遍完全相同的六行。后面的 loadState / KillByPID /
// Psiphon sidecar 清理各套不同，留在调用方。
func sweepStaleProcesses(bin, label string, mixedPort, apiPort int) {
	if n := core.KillStaleCores(bin); n > 0 {
		stageMsg(fmt.Sprintf("[%s] 清理了 %d 个残留内核进程", label, n))
	}
	releaseSessionPorts(label, mixedPort, apiPort)
}

// persistStateChecked 落盘成功状态；写失败只告警不中断会话。
func persistStateChecked(state clientState) {
	if err := saveState(state); err != nil {
		fmt.Fprintln(os.Stderr, errPal.warn("state not persisted: "+err.Error()))
	}
}

// emitStatusAndGuard 是成功分支的公共尾部：状态行 → 系统代理拦截提示 →
// TUN 权限提示 → 会话守护。
//
// proxyWarn / tunWarn 由调用方显式传入而非在此推断：Inner 判
// runtime.GOOS != "linux" 且会提示代理拦截，Psiphon/OpenVPN 都不提示。
// 把这些差异留在调用方，保证三套行为逐字不变。
func emitStatusAndGuard(state clientState, opts options, proxyWarn, tunWarn bool) {
	fmt.Fprintln(os.Stderr, errPal.ok(state.statusLine()))
	if proxyWarn && state.ProxyWarn != "" {
		fmt.Fprintln(os.Stderr, errPal.warn("系统代理设置被拦截: "+state.ProxyWarn))
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("请手动把系统/浏览器代理指向 127.0.0.1:%d，或将本程序加入安全软件白名单后重连", opts.mixedPort)))
	}
	if tunWarn {
		fmt.Fprintln(os.Stderr, errPal.warn("TUN mode requires running with administrator rights"))
	}
	// A CLI connect returns while its core keeps serving, so no process of ours
	// is left to notice the moment the endpoint stops passing traffic. Whichever
	// frontend started it, the session gets one watcher; ensureSessionGuard is
	// idempotent. The settings page's "auto repair" switch is the one way out.
	// -hold is the exception: holdSession keeps this process alive as the
	// supervisor's child and runs the guard in-process, so spawning a detached
	// guard here would add a second Go runtime for the same session.
	if !opts.noGuard && !opts.hold {
		ensureSessionGuard(state)
	}
}
