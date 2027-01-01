package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/cache"
	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/core"
)

// connectStage, when set by the native GUI, receives human-readable progress
// lines at each step of the connect pipeline. The CLI path never sets it, so
// its behaviour is unchanged.
var connectStage func(string)

func stageMsg(s string) {
	if connectStage != nil {
		connectStage(s)
		return
	}
	// ACE_PROGRESS=1 makes the CLI/service path echo every stage to stderr
	// (run.sh redirects that into /var/log/ace.log). A router has no GUI: with
	// the callback unset the log panel showed nothing but the final error, so
	// a slow or failing step was impossible to place.
	if os.Getenv("ACE_PROGRESS") != "" {
		fmt.Fprintln(os.Stderr, s)
	}
}

const (
	// connectMaxAttempts caps how many cached endpoints one connect tries in
	// best-first order before falling back to a fresh scan. Five, because on
	// DPI-torn networks the vanilla-WG pool loses endpoints to mid-stream
	// teardown faster than the scan retires them.
	connectMaxAttempts = 5
	// connectEarlyStop is how many durable endpoints the connect-path scan
	// verifies before it stops: enough for the ranking to pick a good one,
	// without paying a full handshake for every candidate the user is not
	// waiting on.
	connectEarlyStop = 4
	// fastSeedBudget bounds the MASQUE-H2 "秒连" fast path: the fixed front
	// doors are dialled in parallel and the first CONNECT-IP handshake wins.
	// Upstream usque-app connects in ~3s because it hardcodes one edge and
	// never scans; this budget keeps the no-scan path strictly under that
	// while a dead/blocked edge still falls back to the full scan quickly.
	fastSeedBudget = 2500 * time.Millisecond
	// psiphonTunnelWait bounds how long a Psiphon sidecar gets to reach a
	// server through a given underlay. A healthy underlay establishes in tens
	// of seconds; waiting minutes per candidate turns one dead underlay into a
	// multi-minute connect.
	psiphonTunnelWait = 75 * time.Second
	// verifyRetryDelay spaces the two tunnel probes: the first request races
	// the WG handshake (whose trigger packet is dropped), so one retry absorbs
	// a healthy-but-slow endpoint.
	verifyRetryDelay = 2 * time.Second
	// openvpnMaxAttempts caps base-endpoint × relay combinations in one connect.
	// A VPN Gate relay that cannot handshake is common; the candidates arrive
	// already ordered (residential block first, then the datacenter fleet), so six
	// attempts give the failover chain room without turning one connect into a
	// multi-minute walk through dead nodes.
	openvpnMaxAttempts = 6
	// openvpnWarmupWindow is how long one relay gets to complete its OpenVPN
	// handshake. mihomo detaches the handshake from the inbound dial (see
	// openvpnHandshakeTimeout), so the first client request necessarily fails;
	// repeated requests keep the outbound dialling until the tunnel is up. The
	// outbound itself gives up after openvpnHandshakeTimeout seconds, so waiting
	// longer than that only delays the next candidate.
	openvpnWarmupWindow = time.Duration(openvpnHandshakeTimeout+2) * time.Second
	// openvpnWarmupReqTimeout bounds one warm-up request. Short on purpose: the
	// request is a handshake trigger, not a transfer, and a dead combination
	// must fail fast enough for the next candidate to get a turn.
	openvpnWarmupReqTimeout = 4 * time.Second
	// openvpnFastFailLimit is how many sub-second warmup failures condemn a
	// relay. A 502 that returns instantly is a refused dial through the
	// outbound (mihomo answers the inbound on the dial's behalf) — while the
	// handshake is in flight the runLock makes later requests WAIT, never
	// fail fast, so consecutive instant failures mean the port is refusing
	// and no retry will ever link. UDP relays fail by timeout instead, so
	// they keep the full window (conservative).
	openvpnFastFailLimit = 3
	// openvpnFastFailCost is the wall-clock ceiling for one request to count
	// as "instantly refused". Well under the inbound's 5s dial timeout.
	openvpnFastFailCost = time.Second
	// openvpnSpeedProbeBytes / openvpnSpeedProbeTimeout are the verification
	// transfer for an OpenVPN exit. Larger than the generic 128 KiB gate
	// because the same transfer also feeds the speed ranking: 128 KiB is
	// dominated by TCP slow start and cannot separate a fast relay from one
	// that merely avoided stalling.
	openvpnSpeedProbeBytes   = 512 * 1024
	openvpnSpeedProbeTimeout = 12 * time.Second
	// openvpnMinBps is the usable-speed floor. Relays below it make every page
	// crawl; the connect loop rotates past up to openvpnSpeedRetries of them,
	// then keeps the next working relay anyway because slow beats nothing.
	// The floor sits far above the generic gate's ~11 KB/s, which this relay
	// 32 KB/s on a router: the same relay class that measures 150 KB/s from a
	// desktop lands at 6-40 KB/s here, because the free relay sits behind the
	// WARP underlay and the CPU is an ARM SoC. 150 KB/s did not mean "slow" on
	// this hardware, it meant "no relay ever qualifies".
	openvpnMinBps = 32 * 1024
	// openvpnSlowFloor is the floor for counting a timed-out transfer as slow
	// rather than dead: below it the path accepts bytes but does not really
	// move them (a relay that handshakes and stalls), and rotating is right.
	openvpnSlowFloor = 4 * 1024
	// One rotate before accepting a slow relay: candidates are already ordered
	// by remembered speed and latency, so the head of the list is the best
	// shot, and every extra rotation costs a core restart plus a 22s warm-up.
	openvpnSpeedRetries = 1
)

// fastConnectSeeds are the fixed Cloudflare MASQUE front doors the fast path
// tries in parallel before paying for a full scan. Upstream usque-app
// hardcodes 162.159.198.2:443 for HTTP/2; the extra addresses cover a single
// anycast front door being filtered and the alternate ports this scan has
// measured answering on the same host.
var fastConnectSeeds = []string{
	"162.159.198.2:443",
	"162.159.198.1:443",
	"162.159.199.2:443",
	"162.159.199.1:443",
	"162.159.198.2:500",
	"162.159.198.2:4443",
}

// fastSeedEndpoint dials the fixed MASQUE-H2 front doors in parallel and
// returns the first one that completes a full CONNECT-IP handshake, giving
// the connect path a sub-second answer where a full scan costs 8–12 seconds.
// All seeds failing within budget returns false so the caller falls back to
// the cached-scan / full-scan path unchanged.
func fastSeedEndpoint(ctx context.Context, seeds []string, budget time.Duration) (cachedEndpoint, bool) {
	if len(seeds) == 0 {
		return cachedEndpoint{}, false
	}
	run := mustParseProto(protoMASQUEH2)
	pctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	type hit struct {
		ce  cachedEndpoint
		rtt time.Duration
	}
	hits := make(chan hit, len(seeds))
	var wg sync.WaitGroup
	for _, ep := range seeds {
		wg.Add(1)
		go func(ep string) {
			defer wg.Done()
			tn, err := newTunnel(run)
			if err != nil {
				return
			}
			defer tn.Close()
			start := time.Now()
			if tn.handshake(pctx, ep, budget) {
				select {
				case hits <- hit{ce: cachedEndpoint{Endpoint: ep, Working: true}, rtt: time.Since(start)}:
				default:
				}
			}
		}(ep)
	}
	go func() { wg.Wait(); close(hits) }()
	select {
	case h, ok := <-hits:
		if !ok {
			return cachedEndpoint{}, false
		}
		cancel()
		h.ce.EpPingMS = h.rtt.Milliseconds()
		return h.ce, true
	case <-pctx.Done():
		return cachedEndpoint{}, false
	}
}

// slowRelayError marks a relay that passed every data-plane check but measured
// below the usable-speed floor. The connect loop rotates past it without
// blacklisting it (the relay works, so a later connect may still use it when
// nothing faster is left), and the speed memory keeps it out of the front.
type slowRelayError struct{ bps int64 }

func (e *slowRelayError) Error() string {
	return fmt.Sprintf("出口实测速度过慢（≈%d KB/s，低于 %d KB/s）", e.bps/1024, openvpnMinBps/1024)
}

// proxyHelperAllowed gates the UAC elevation fallback: only the windowsgui
// build (double-clicked GUI) may relaunch itself elevated — a console binary
// would flash a terminal window — and only a process that is not elevated
// already (an elevated one never sees the block).
func proxyHelperAllowed() bool {
	return windowsGUIBuild == "1" && !core.IsElevated()
}

// connect: register (if needed) → scan (cached) → pick best → render config →
// start mihomo core → verify the tunnel really passes traffic → set system
// proxy → report the exit IP/latency/country. A dark tunnel (dead or
// rate-silenced endpoint) is rotated out, never reported as success: it is
// exactly the state where the proxy is "connected" but every page times out.
// The system proxy is only touched AFTER the data plane is verified, so the
// host is never pointed at a tunnel that does not pass traffic.
func runConnectCmd(ctx context.Context, opts options) error {
	// 每次连接都重置链式协议名：Psiphon/OpenVPN 路径不写它，不清的话
	// 上一次 wwarp/masque-mm 会话留下的名字会顶到本次状态页里（display bug）。
	chainUserProto = ""
	err := runConnectInner(ctx, opts)
	// The steps below report their own errors, and a step that dies because the
	// context was cancelled usually wraps that into "registration failed: ...".
	// The caller has to tell "the user cancelled" from "this failed", so the
	// cancellation wins whenever it is the real reason.
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// A failed connect must not leave the LAN behind a tunnel nobody owns.
		// adoptTun already stops its own core, but the device and the rules
		// survive it (see teardownTunDevice). Only a TUN-mode session has any
		// business deleting ace0 - the name is fixed, and a proxy-only run that
		// failed must never touch the live service's device.
		if opts.tunMode {
			teardownTunDevice()
		}
		return err
	}
	if opts.hold {
		return holdSession(ctx, opts)
	}
	return nil
}

// holdSession turns connect into a long-lived foreground process.
//
// A service manager (procd on OpenWrt, systemd elsewhere) supervises one PID and
// expects it to live as long as the session does. Plain connect is one-shot: it
// connects, prints the status line and exits, which makes the supervisor respawn
// it every few seconds - and every respawn kills the previous core and rebuilds
// the tunnel. With -hold we stay in the foreground until SIGTERM (stop) and then
// hand over to the normal disconnect path, so nothing is left behind.
func holdSession(ctx context.Context, opts options) error {
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// A supervised -hold process outlives the connect command itself, so the
	// health guard runs in-process: one Go runtime instead of two, saving ~19MB
	// RSS on small routers while keeping the exact same claim/owner semantics.
	// emitStatusAndGuard deliberately skipped the detached guard for -hold.
	if !opts.noGuard {
		startEmbeddedHealthGuard(sessionCtx, opts)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sig)

	// The guard owns end-of-session recovery; if it gives up and clears
	// the state, exiting lets the supervisor start a fresh session instead of
	// sitting on a dead one.
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()

	for {
		select {
		case s := <-sig:
			fmt.Fprintf(os.Stderr, "hold: 收到 %v，开始断开\n", s)
			dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return runDisconnectCmd(dctx, opts)
		case <-sessionCtx.Done():
			return sessionCtx.Err()
		case <-tick.C:
			st, err := loadState()
			if err != nil || !st.Connected {
				fmt.Fprintln(os.Stderr, "hold: 会话已结束，退出交给服务管理器重启")
				return nil
			}
		}
	}
}

func runConnectInner(ctx context.Context, opts options) error {
	applyDefaultPorts(&opts)
	// TUN needs an elevated process to create the adapter and edit routes. Fail
	// here, before any account/scan work, so the user sees the real reason
	// instead of a core that dies at startup with a driver error.
	if opts.tunMode && !core.IsElevated() {
		return fmt.Errorf("TUN 模式需要管理员权限：请以管理员身份重新运行本程序")
	}
	// 出口地区/节点过滤（-country / -exclude-country / -node 等）只对 wg/awg
	// 直连生效：MASQUE 出口由 Cloudflare 统一决定，链式/订阅由承载方挑边，
	// Psiphon/OpenVPN 各有自己的地区选项，MASQUE-H2 回退也不接受地区偏好。
	// 其它路径上明确放弃并留下日志，而不是让用户误以为偏好仍在生效。
	if filtered(opts) && !warpFiltersApply(opts) {
		stageMsg(fmt.Sprintf("[%s] 出口地区/节点偏好仅对 wg/awg 直连生效，本次连接忽略该偏好", protoLabel(opts.proto)))
		opts.colos, opts.countries, opts.dropColos, opts.dropCountries = nil, nil, nil, nil
	}
	// V2 OpenVPN exit: same two-axis shape as Psiphon (base protocol carries the
	// exit's dials), but the exit is mihomo's native openvpn outbound instead of
	// an external SOCKS sidecar, so it has its own node pool and verification.
	if opts.openvpnMode {
		return runConnectOpenVPN(ctx, opts)
	}
	// V1 Psiphon exit: Psiphon is an independent localhost SOCKS5 egress, not a
	// WARP transport. It has its own connect pipeline (no account, no scan, no
	// endpoint manager) and does not touch the WARP lifecycle below.
	if opts.psiphonMode {
		return runConnectPsiphon(ctx, opts)
	}
	// outer is a package global the nested scan sets; a long-lived GUI process
	// must not inherit a stale chain from an earlier run.
	if opts.through == "" {
		outer = nil
	}

	// The account globals (warpPrivateKey, masqueAcct, outerAcct) feed every
	// config render below. The warm-cache path never enters doScan, so the
	// account must be loaded-and-applied here: without it a cached connect
	// silently renders the hardcoded default device instead of the registered
	// one (and MASQUE/chain connects fail their account checks outright).
	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}

	// The user-facing protocol name every stage log below is stamped with.
	userProto := opts.proto
	// Chained connects render as their carrier (wwarp → wg/awg, masque-mm →
	// masque), so the state file must be told which name to record; otherwise a
	// MASQUE-in-MASQUE session would be saved as plain MASQUE H3 and come back
	// as one tunnel instead of two.
	chainUserProto = userProto
	label := protoLabel(userProto)
	stageMsg(fmt.Sprintf("[%s] 开始连接…", label))

	// 绕过大陆分流需要 geo 数据（geosite.dat + geoip.metadb）。没有就先下载：
	// 失败不阻断连接——渲染器发现数据缺失会跳过分流规则退化为全代理，这里把
	// 原因写进日志，而不是让用户对着「连上了但没分流」猜。下载挂在连接的
	// ctx 上：用户取消连接，下载也跟着停。
	if opts.proxyMode == modeBypass && !geoDataReady() {
		if dir, err := coreDir(); err == nil {
			stageMsg(fmt.Sprintf("[%s] 下载分流数据（geosite/geoip，首次约 12 MB）…", label))
			if err := core.DownloadGeoData(ctx, dir, func(line string) { stageMsg(line) }, false); err != nil {
				stageMsg(fmt.Sprintf("[%s] 分流数据下载失败，本次连接不分流（全代理）：%v", label, err))
			} else {
				stageMsg(fmt.Sprintf("[%s] 分流数据就绪", label))
			}
		}
	}
	// The user is waiting on this connect and needs one endpoint, so stop the
	// scan once a few are verified (the ranking still has room to pick a good
	// one). A plain `scan` leaves this at 0 and measures everything.
	if opts.earlyStop == 0 {
		opts.earlyStop = connectEarlyStop
	}

	// MASQUE in MASQUE (H3 in H3) is the masque twin of WARP-in-WARP: the inner
	// CONNECT-IP tunnel is dialled from inside the outer one, so Cloudflare
	// sees the outer edge and the inner tunnel is handed a second exit. Like
	// wwarp it is normalised into the engine's chain form — opts.proto becomes
	// the inner run (masque), opts.through the outer endpoint — and the render
	// emits two masque outbounds with dialer-proxy.
	if opts.proto == protoMASQUEMASQUE {
		opts.outerProto = protoMASQUE
		opts.innerProto = protoMASQUE
		if opts.through == "" {
			stageMsg(fmt.Sprintf("[%s] 选择外层端点…", label))
			endpoint, err := pickOuterEndpoint(ctx, opts)
			if err != nil {
				return err
			}
			opts.through = endpoint
			opts.outerAutoPicked = true
			stageMsg(fmt.Sprintf("[%s] 外层端点 %s", label, endpoint))
		}
		// One outer netstack, one worker: parallel inner dials would all share
		// the single outer QUIC connection.
		if opts.tunnelParallel == defaultTunnelJobs {
			opts.tunnelParallel = nestedTunnelJobs
		}
		opts.proto = protoMASQUE
	}

	// WARP-in-WARP is one of the five first-class protocols but not a wire
	// protocol: normalise it into the engine's chain form — proto = outer
	// carrier, innerProto = inner tunnel, through = outer endpoint — before
	// anything below looks at opts.
	if opts.proto == protoWWarp {
		if opts.outerProto == "" {
			opts.outerProto = protoWG
		}
		for _, p := range []string{opts.outerProto, opts.innerProto} {
			if p != protoWG && p != protoAWG {
				return fmt.Errorf("WARP-in-WARP 的外层/内层协议必须是 wg 或 awg，不是 %q", p)
			}
		}
		if opts.through == "" {
			stageMsg(fmt.Sprintf("[%s] 选择外层端点…", label))
			if _, ok := cachedScanFor(opts.outerProto, opts.ipv6); !ok {
				stageMsg(fmt.Sprintf("[%s] 外层端点无缓存，先扫描外层（约 1-2 分钟）…", label))
			}
			endpoint, err := pickOuterEndpoint(ctx, opts)
			if err != nil {
				return err
			}
			opts.through = endpoint
			opts.outerAutoPicked = true
			stageMsg(fmt.Sprintf("[%s] 外层端点 %s", label, endpoint))
		}
		// One outer netstack, one worker: parallel inner tunnels tear it down
		// (the same nestedTunnelJobs applyNestedJobs enforces for -through).
		// Lowered only after the outer endpoint is picked, so the outer's own
		// scan above still runs at full parallelism.
		if opts.tunnelParallel == defaultTunnelJobs {
			opts.tunnelParallel = nestedTunnelJobs
		}
		opts.proto = opts.outerProto
	}

	// UDP-family connect (wg/awg): allow one MASQUE-H2 rescue when this network
	// gives the UDP path nothing. Upstream usque-app does the same (HTTP/3 with
	// HTTP/2 fallback); here Phase 1's fast "no primary port reachable" result
	// is the trigger, before the slow alternate-port sweep.
	allowFallback := !opts.triedFallback && opts.pick == "" && opts.through == "" &&
		(opts.proto == protoWG || opts.proto == protoAWG)
	if allowFallback {
		opts.fallbackEligible = true
	}

	// P1 端点预热（stale fast path）：缓存过期时不阻塞全量扫描，先把「上次
	// 实测可用」的端点直接送进下面的验证循环——验证本来就是逐个活的，验过
	// 才算数；全部失活则落回既有的全量扫描重试路径。链式（-through）、
	// -pick、--scan-now 三条路保持原语义，不进快路径。
	var results []cachedEndpoint
	var run protoRun
	var err error
	// 秒连快路径（对齐上游 usque-app）：MASQUE-H2 先并行试几组固定前沿
	// 地址（上游写死 162.159.198.2:443），首个 complete 的 CONNECT-IP 握手
	// 就是候选，跳过 8~12 秒的全量扫描+测速；即使有新鲜缓存也先试前沿，
	// 上游同样不查缓存。握手成功的首个候选走「握手即连」（fastAccept）：
	// 省掉 probe 内核与数据面核验的阻塞等待，立即报 Connected，核验与
	// 自动换端点交给后台 guard。全失败则落回原有的缓存/全量扫描路径。
	fastUsed := false
	if !opts.scanNow && opts.through == "" && opts.pick == "" && opts.proto == protoMASQUEH2 {
		if ce, ok := fastSeedEndpoint(ctx, fastConnectSeeds, fastSeedBudget); ok {
			stageMsg(fmt.Sprintf("[%s] 秒连：前沿 %s 握手成功（%dms），跳过扫描与前置核验（数据面由守护进程后台核验）", label, ce.Endpoint, ce.EpPingMS))
			results = []cachedEndpoint{ce}
			run = mustParseProto(opts.proto)
			fastUsed = true
			// 新鲜缓存里的工作端点留作结构故障（TUN/内核启动失败）时的备用
			// 候选，避免一次意外把整次连接拖进 1~2 分钟全量重扫。
			if cs, fresh := cachedScanFor(scanKeyFor(opts), opts.ipv6); fresh {
				for _, c := range cs.Results {
					if c.Working && c.Endpoint != "" && !strings.EqualFold(c.Endpoint, ce.Endpoint) {
						results = append(results, c)
					}
				}
			}
		} else if _, fresh := cachedScanFor(scanKeyFor(opts), opts.ipv6); !fresh {
			stageMsg(fmt.Sprintf("[%s] 快连前沿未响应，改用端点扫描…", label))
		}
	}
	staleUsed := false
	if !fastUsed && !opts.scanNow && opts.through == "" && opts.pick == "" {
		if _, fresh := cachedScanFor(scanKeyFor(opts), opts.ipv6); !fresh {
			if cs, ok := staleScanFor(scanKeyFor(opts), opts.ipv6, staleMaxAge); ok {
				if cands := staleFastCandidates(cs.Results, connectMaxAttempts); len(cands) > 0 {
					stageMsg(fmt.Sprintf("[%s] 端点缓存已过期（扫描于 %s），先用上次实测可用的 %d 个端点直连，全失败才重新扫描…",
						label, cs.At.Format("01-02 15:04"), len(cands)))
					results = cs.Results
					run = mustParseProto(opts.proto)
					staleUsed = true
				}
			}
		}
	}
	if !staleUsed && !fastUsed {
		// A cold cache means the scan step registers a WARP account and sweeps
		// the whole endpoint space — minutes, not seconds. Tell the user before
		// the silence so the click does not look dead.
		if opts.scanNow {
			stageMsg(fmt.Sprintf("[%s] 重新扫描端点，约 1-2 分钟，请稍候…", label))
		} else if _, ok := cachedScanFor(scanKeyFor(opts), opts.ipv6); !ok {
			stageMsg(fmt.Sprintf("[%s] 首次使用：注册账号并扫描端点，约 1-2 分钟，请稍候…", label))
		}
		stageMsg(fmt.Sprintf("[%s] 扫描 WARP 端点…", label))
		results, run, err = runCachedScan(ctx, opts)
		if err != nil {
			// 过滤条件下「扫到了工作端点但都不在偏好地区」是一个明确结果，
			// 不是 UDP 不通：不能悄悄回退到 MASQUE-H2 把用户送去别的地区。
			var nomatch *regionNoMatchError
			if errors.As(err, &nomatch) {
				return err
			}
			if allowFallback {
				return runMasqueFallback(ctx, opts)
			}
			return fmt.Errorf("scan failed: %w", err)
		}
	}

	// A chained scan dials the outer tunnel in-process; a warm cache does
	// not, and the mihomo render still needs the outer's identity (endpoint,
	// protocol, account keys — never its netstack). Rebuild the lightweight
	// half so a cached chain connect renders the same two-proxy config a
	// fresh one does.
	if opts.through != "" && outer == nil {
		endpoint, err := parseEndpointSpec("-through", opts.through)
		if err != nil {
			return err
		}
		outerRun, err := parseProto(opts.proto)
		if err != nil {
			return err
		}
		// A masque outer is authenticated by the same enrolled device as the
		// inner hop, so the WireGuard outer account is not needed for it.
		if outerAcct == nil && !outerRun.isMASQUE() {
			return fmt.Errorf("account holds no outer device: run \"register\" again")
		}
		outer = &nest{
			run:      outerRun,
			endpoint: endpoint,
			label:    fmt.Sprintf("%s (%s)", endpoint, outerRun.name),
		}
	}

	// -pick pins one endpoint; otherwise the working set is tried in cached
	// (best-first) order until one passes live tunnel verification.
	cands, err := selectCandidateEndpoints(results, opts.pick)
	if err != nil {
		return err
	}
	if len(cands) == 0 {
		// A cache that is "fresh" but holds no working endpoint is useless to
		// this connect: the earlier scan may simply have run while this
		// protocol had nothing (AWG / MASQUE-H2 caches go empty that way, and
		// then never get refreshed). Rescan once instead of failing instantly
		// — an immediate failure is exactly what "clicking connect does
		// nothing, no 连接中" was. For a UDP-family connect the MASQUE-H2
		// rescue goes first: it reaches a tunnel in ~10s where another UDP
		// sweep would only repeat the same empty result.
		if allowFallback {
			return runMasqueFallback(ctx, opts)
		}
		if !opts.scanNow {
			stageMsg(fmt.Sprintf("[%s] 缓存中无可用端点，重新扫描…", label))
			opts.scanNow = true
			return runConnectCmd(ctx, opts)
		}
		return fmt.Errorf("no working endpoint found")
	}
	stageMsg(fmt.Sprintf("[%s] 可用端点 %d 个，首选 %s (%s %s)",
		label, len(cands), cands[0].Endpoint, cands[0].Country, cands[0].Colo))
	fmt.Fprintln(os.Stderr, errPal.ok(fmt.Sprintf("best endpoint: %s (%s) → %s %s",
		cands[0].Endpoint, label, cands[0].Country, cands[0].Colo)))

	// Two hops need two edges. If the outer hop landed on the same endpoint the
	// inner one is about to use, the "second exit" would be one tunnel talking
	// to itself, so move the outer to the next working endpoint.
	if outer != nil && outer.run.isMASQUE() && strings.EqualFold(outer.endpoint, cands[0].Endpoint) {
		for _, ce := range results {
			if ce.Working && ce.Endpoint != "" && !strings.EqualFold(ce.Endpoint, cands[0].Endpoint) {
				stageMsg(fmt.Sprintf("[%s] 外层换一个边缘：%s", label, ce.Endpoint))
				outer.endpoint = ce.Endpoint
				break
			}
		}
	}
	if outer != nil && outer.run.isMASQUE() {
		stageMsg(fmt.Sprintf("[%s] 外层 %s → 内层 %s", label, outer.endpoint, cands[0].Endpoint))
	}

	cDir, err := coreDir()
	if err != nil {
		return err
	}
	stageMsg(fmt.Sprintf("[%s] 准备 Clash 核心…", label))
	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		return fmt.Errorf("Clash 核心不可用（应位于 %s）：%w；请放入 mihomo.exe 或用底栏「核心」按钮下载", core.CoreInDir(cDir), err)
	}
	// Capability gate: never render a protocol the running core cannot parse.
	// Each probe feeds the real binary a minimal config of exactly the shape
	// connect renders and asks `mihomo -t`; anything less than a clean pass
	// means "upgrade the core" — the honest answer up front instead of an
	// unknown-field error after the config is written.
	gates := []string{userProto}
	if opts.through != "" {
		gates = append(gates, opts.innerProto)
	}
	if userProto == protoWWarp {
		gates = append(gates, opts.outerProto)
	}
	for _, p := range gates {
		if !protoSupportedBy(bin, cDir, p) {
			return fmt.Errorf("当前 Core 不支持 %s 协议配置，请升级 Core（Mihomo 官方最新版）", protoLabel(p))
		}
	}
	stageMsg(fmt.Sprintf("[%s] Clash 核心就绪，协议配置校验通过", label))
	// A client that died without disconnecting (crash, Task Manager, security
	// software) leaves its core running; that core holds the mixed and API
	// ports, and every endpoint of this connect then fails with "port still in
	// use" no matter how good it is. state.json remembers one PID and is not
	// even written when the crash comes first, so sweep by binary path.
	sweepStaleProcesses(bin, label, opts.mixedPort, opts.apiPort)
	// A previous core can outlive its client (crash, kill -9 of the GUI): it
	// keeps the mixed/api ports bound and the new core fails to serve. Reap
	// any recorded PID before spawning our own — KillByPID verifies the image
	// path, so a recycled PID never takes out an unrelated process.
	if st, err := loadState(); err == nil && st.CorePID > 0 {
		// A live prior connect also left the system proxy pointing at itself.
		// Restore the pre-connect baseline now, so the snapshot this connect
		// takes captures the user's real proxy state instead of our leftovers.
		if st.Connected && !st.TUN && len(st.ProxySnap) > 0 {
			var snap core.ProxySnapshot
			if json.Unmarshal(st.ProxySnap, &snap) == nil {
				_ = core.UnsetSystemProxy(&snap)
			}
		}
		if kerr := core.KillByPID(st.CorePID, bin); kerr == nil {
			fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale core (pid %d)", st.CorePID)))
		}
	}

	var lastErr error
	// 连接总预算（2026-11-19 晚高峰事故）：WARP 链路整段不可用时，端点列表
	// × 每个端点的多轮验证会把 UI 挂成无限转圈，用户等不到任何明确结果。
	// 到点即停：托管会话直接自我下线（init.d stop，procd 不再 respawn），
	// 错误写明原因 —— 「失败就老实断开，等人回来手点」与 guard 同一原则。
	const connectBudget = 6 * time.Minute
	budgetStart := time.Now()
	// Endpoints this connect already saw fail (stale fast path only): they are
	// marked dead when the fast path lands, so the re-freshened cache does not
	// hand them back as "working" to the next connect.
	failed := make(map[string]bool)
	for i, ce := range cands {
		if lastErr = connectBudgetError(budgetStart, time.Now(), i, connectBudget); lastErr != nil {
			if serviceManaged() {
				stopRouterService(func(string) {})
			}
			return lastErr
		}
		if i > 0 {
			stageMsg(fmt.Sprintf("[%s] 端点 %s 隧道不通，换下一个…", label, cands[i-1].Endpoint))
		}
		stageMsg(fmt.Sprintf("[%s] 连接 %s（第 %d/%d 个）…", label, ce.Endpoint, i+1, len(cands)))
		attemptOpts := opts
		// fastAccept 把数据面核验交给后台 guard；关闭了 guard（-no-guard）
		// 时不能省掉核验，否则无人看守还可能把死隧道报成已连接。
		if i == 0 && fastUsed && !opts.noGuard {
			attemptOpts.fastAccept = true
		}
		state, serr := startAndVerify(ctx, attemptOpts, ce, run, bin, cDir, label, nil)
		if serr == nil {
			if staleUsed {
				refreshStaleCache(opts, results, ce, failed)
			}
			persistStateChecked(state)
			stageMsg(fmt.Sprintf("[%s] 连接成功", label))
			// Desktop only: macOS and Windows need elevation to create the
			// device, so a TUN session without it is suspect. On Linux the
			// device is already up by the time this line runs (adoptTun waits
			// for it), and printing the warning there tells a router operator
			// to go fix a permission problem that does not exist.
			// A CLI connect returns while its core keeps serving, so no process
			// of ours is left to notice the moment the endpoint stops passing
			// traffic - the "connected, nothing loads" state this whole file
			// exists to prevent. Whichever frontend started it, the session
			// gets one watcher; ensureSessionGuard is idempotent, and the GUI
			// takes ownership of its own sessions from its status loop.
			// The settings page's "auto repair" switch is the one way out: with
			// it off the session simply is not watched.
			emitStatusAndGuard(state, opts, true, opts.tunMode && runtime.GOOS != "linux")
			return nil
		}
		lastErr = serr
		// A cancelled attempt stops here: marking the endpoint dead or trying
		// the next one would keep a session the user already abandoned alive,
		// and the retry loop could still end up reporting success.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("endpoint %s: %v", ce.Endpoint, serr)))
		// Port conflict: not this endpoint's fault, and the stale-cache rescan
		// below would only add a minute of pointless scanning.
		if errors.Is(serr, core.ErrPortInUse) {
			return fmt.Errorf("connect failed: %w", serr)
		}
		markEndpointDead(opts, ce)
		failed[ce.Endpoint] = true
		stageMsg(fmt.Sprintf("[%s] 端点 %s 已标记为 failed", label, ce.Endpoint))
	}

	// Every cached candidate failed: the cache is stale as a whole, not just
	// one endpoint. A fresh scan heals it for this connect and every later one.
	if shouldRescanAllFailed(opts.pick, opts.scanNow) {
		stageMsg(fmt.Sprintf("[%s] 缓存端点全部失活，重新扫描端点，约 1-2 分钟…", label))
		opts.scanNow = true
		// A chain pins its outer endpoint once, so when every inner candidate
		// died the outer itself is the suspect. Drop an auto-picked outer so
		// the retry rescans and re-picks it; a -through the user asked for
		// stays pinned, exactly like -pick does for the inner.
		if opts.outerAutoPicked {
			opts.through = ""
			opts.outerAutoPicked = false
			stageMsg(fmt.Sprintf("[%s] 外层端点一并重选…", label))
		}
		return runConnectCmd(ctx, opts)
	}

	// Reflect reality in state.json: the stale core was reaped at the top, so
	// an untouched connected:true would leave the GUI showing a tunnel that
	// is not there.
	if st, err := loadState(); err == nil && st.Connected {
		st.Connected = false
		_ = saveState(st)
	}
	if allowFallback {
		return runMasqueFallback(ctx, opts)
	}
	return fmt.Errorf("connect failed: tunnel verification failed on %d endpoint(s): %w", len(cands), lastErr)
}

// openvpnFallbackEligible reports whether an OpenVPN-chain connect may retry
// over MASQUE-H2 when the UDP base protocol yields nothing usable. It mirrors
// the plain-connect fallback guard: pins, nested chains and a retry that has
// already tried the fallback stay untouched.
func openvpnFallbackEligible(opts options) bool {
	return !opts.triedFallback && opts.pick == "" && opts.through == "" &&
		(opts.proto == protoWG || opts.proto == protoAWG)
}

// noEndpointSpeedMeasured reports whether a scan produced candidates but none
// passed the throughput refinement — the tunnel may handshake while its data
// plane is dead, which on this network shows up as a 0 Mbps sample on every
// candidate. Callers use it as the hint to try a MASQUE-H2 underlay instead of
// burning the relay budget on a base tunnel that passes no bytes.
func noEndpointSpeedMeasured(cands []cachedEndpoint) bool {
	if len(cands) == 0 {
		return false
	}
	for _, c := range cands {
		if c.Speed > 0 {
			return false
		}
	}
	return true
}

// runMasqueFallback retries a UDP-family connect over MASQUE-H2 (TCP/443) —
// the transport upstream usque-app falls back to when QUIC/WireGuard's UDP
// path is blocked. The MASQUE-H2 attempt keeps its own scan cache, so later
// connects reuse it. If even TCP/443 fails, the original protocol still gets
// its full alternate-port sweep rather than being abandoned on one hint.
func runMasqueFallback(ctx context.Context, opts options) error {
	label := protoLabel(opts.proto)
	what := "UDP 路径不可用"
	if opts.openvpnMode {
		label += "+OpenVPN"
		what = "基础协议 UDP 路径不可用"
	}
	stageMsg(fmt.Sprintf("[%s] %s，自动改用 MASQUE-H2（TCP/443）重试…", label, what))
	fb := opts
	fb.proto = protoMASQUEH2
	fb.triedFallback = true
	fb.fallbackEligible = false
	if err := runConnectCmd(ctx, fb); err == nil {
		return nil
	} else if ctx.Err() != nil {
		return ctx.Err()
	} else {
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("MASQUE-H2 回退未成功（%v），继续按 %s 完整扫描…", err, protoLabel(opts.proto))))
	}
	orig := opts
	orig.triedFallback = true
	orig.fallbackEligible = false
	orig.scanNow = true
	return runConnectCmd(ctx, orig)
}

// runConnectPsiphon wires the V1 Psiphon exit as a two-axis session: the base
// protocol (WG/AWG/MASQUE) comes up first and its own outbound carries Psiphon's
// server dials, then Psiphon exposes a localhost SOCKS5 that becomes the client's
// final egress. The host's public exit is Psiphon's, not the base protocol's.
//
// Direct Psiphon — a bare socks5 exit with no base protocol (the "wrong plan 2")
// — is deliberately gone: on the networks V1 targets Psiphon cannot dial its own
// servers directly, so a session without an underlay never establishes a tunnel.
func runConnectPsiphon(ctx context.Context, opts options) error {
	applyDefaultPorts(&opts)
	// V1 supports Psiphon only on a plain WG/AWG/MASQUE underlay, never on a
	// chain — a WARP-in-WARP is two WARP devices and Psiphon's SOCKS has no
	// place in it. Refuse rather than render something undefined.
	if opts.proto == protoWWarp || opts.proto == protoMASQUEMASQUE || opts.through != "" {
		return fmt.Errorf("Psiphon 暂不支持与嵌套协议（GOOL / MASQUE in MASQUE）组合：请用 wg / awg / masque 作为基础协议")
	}
	// outer is a package global a nested scan sets; a long-lived GUI process must
	// not inherit a stale chain, or the config would name an outbound that is not
	// in the two-axis render (Psiphon never chains).
	outer = nil
	cDir, err := coreDir()
	if err != nil {
		return err
	}
	exe, err := resolvePsiphonExe(opts, cDir)
	if err != nil {
		return err
	}
	baseConfig, err := resolvePsiphonClientConfig(cDir)
	if err != nil {
		return err
	}

	label := protoLabel(opts.proto) + "+Psiphon"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先起基础协议，Psiphon 骑在其上…", label))

	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	results, run, err := runCachedScan(ctx, opts)
	if err != nil {
		return fmt.Errorf("scan failed: %w", err)
	}
	cands, err := selectCandidateEndpoints(results, opts.pick)
	if err != nil {
		return err
	}
	if len(cands) == 0 {
		// Nothing usable in the cache/scan: rescan rather than give up.
		if !opts.scanNow {
			stageMsg(fmt.Sprintf("[%s] 无可用基础端点，重新扫描…", label))
			opts.scanNow = true
			return runConnectPsiphon(ctx, opts)
		}
		return fmt.Errorf("no working endpoint found")
	}

	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		return err
	}
	if !protoSupportedBy(bin, cDir, opts.proto) {
		return fmt.Errorf("当前 Core 不支持 %s 协议配置，请升级 Core（Mihomo 官方最新版）", protoLabel(opts.proto))
	}
	// Reap anything a previous session left behind: the core and the Psiphon
	// sidecar both outlive the CLI, and both hold ports the new session needs.
	// Sweeping by binary name comes first because state.json only ever holds
	// one pid and is not written at all when a session dies before saving —
	// exactly the leftover that then owns the mixed port forever.
	sweepStaleProcesses(bin, label, opts.mixedPort, opts.apiPort)
	if st, lerr := loadState(); lerr == nil {
		if st.Connected && !st.TUN && len(st.ProxySnap) > 0 {
			var snap core.ProxySnapshot
			if json.Unmarshal(st.ProxySnap, &snap) == nil {
				_ = core.UnsetSystemProxy(&snap)
			}
		}
		if st.CorePID > 0 {
			if kerr := core.KillByPID(st.CorePID, core.CoreInDir(cDir)); kerr == nil {
				fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale core (pid %d)", st.CorePID)))
			}
		}
		if st.PsiphonPID > 0 {
			if kerr := core.KillByPID(st.PsiphonPID, exe); kerr == nil {
				fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale psiphon (pid %d)", st.PsiphonPID)))
			}
		}
	}

	// A fixed local SOCKS port lets mihomo's config name the Psiphon exit before
	// Psiphon exists — Psiphon needs mihomo (its upstream) and mihomo's rules
	// need Psiphon's port, so a dynamic port would deadlock the two.
	psPort, err := pickFreePort()
	if err != nil {
		return err
	}
	launch := psiphonLaunch{
		ExePath:        exe,
		DataDir:        filepath.Join(cDir, "psiphon-data"),
		BaseConfigPath: baseConfig,
		Upstream:       fmt.Sprintf("socks5://127.0.0.1:%d", underlaySocksPort(opts.mixedPort)),
		SocksPort:      psPort,
		EgressRegion:   opts.psiphonRegion,
	}
	opts.psiphonMode = true
	opts.psiphonSocksPort = psPort

	var lastErr error
	for i, ce := range cands {
		if i > 0 {
			stageMsg(fmt.Sprintf("[%s] 基础端点 %s 不通，换下一个…", label, cands[i-1].Endpoint))
		}
		stageMsg(fmt.Sprintf("[%s] 连接基础端点 %s（第 %d/%d 个）…", label, ce.Endpoint, i+1, len(cands)))
		state, serr := connectPsiphonOn(ctx, opts, ce, run, bin, cDir, label, launch)
		if serr == nil {
			persistStateChecked(state)
			stageMsg(fmt.Sprintf("[%s] 连接成功（出口 = Psiphon）", label))
			// A CLI connect returns while both cores keep serving, so the session
			// outlives this process and needs exactly one watcher. The guard is
			// Psiphon-aware: it repairs a Psiphon session by restarting Psiphon,
			// never by rotating the underlay (see psiphon_health.go).
			emitStatusAndGuard(state, opts, false, opts.tunMode && runtime.GOOS != "linux")
			return nil
		}
		lastErr = serr
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("基础端点 %s: %v", ce.Endpoint, serr)))
		// Deliberately NOT markEndpointDead: a Psiphon tunnel failure does not
		// prove the underlay endpoint is dead (Psiphon owns its own servers),
		// and evicting a healthy WARP endpoint here would poison the cache.
	}
	// Every candidate failed: the scan snapshot is stale as a whole. Rescan
	// once (as runConnectCmd does) instead of reporting a dead network — a
	// fresh sweep is what finds endpoints the last one missed.
	if shouldRescanAllFailed(opts.pick, opts.scanNow) {
		stageMsg(fmt.Sprintf("[%s] 基础端点全部不通，重新扫描端点…", label))
		opts.scanNow = true
		return runConnectPsiphon(ctx, opts)
	}
	return fmt.Errorf("connect failed: Psiphon 隧道验证失败于 %d 个基础端点: %w", len(cands), lastErr)
}

// runConnectOpenVPN wires the V2 OpenVPN exit into the same two-axis shape as
// Psiphon: the base protocol (WG/AWG/MASQUE) comes up first and carries the
// exit's dials, then mihomo's native openvpn outbound — pointed at one VPN Gate
// relay — becomes the client's final egress. No external OpenVPN binary and no
// sidecar SOCKS port: dialer-proxy chains the outbounds inside one core.
func runConnectOpenVPN(ctx context.Context, opts options) error {
	applyDefaultPorts(&opts)
	// The relay rides the base protocol, so a nested base would need a third
	// outbound for no benefit. Refuse it here, exactly like Psiphon does.
	if protoChained(opts.proto) || opts.through != "" {
		return fmt.Errorf("OpenVPN 出口暂不支持与嵌套协议（GOOL / MASQUE in MASQUE）组合：请用 wg / awg / masque 作为基础协议")
	}
	// VPN Gate relays are IPv4-only, and mihomo's openvpn outbound cannot carry
	// an IPv6 tunnel. Forcing v4 here also keys the scan cache correctly and
	// keeps verifyTunnel from demanding an IPv6 round-trip the exit cannot do.
	opts.family = famV4
	opts.ipv6 = false
	outer = nil
	// An interactive connect shops for a usable exit; the health repair builds
	// its own options and deliberately leaves this off.
	opts.openvpnSpeedGate = true

	label := protoLabel(opts.proto) + "+OpenVPN"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先起基础协议，再经 VPN Gate 节点出站…", label))

	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	stageMsg(fmt.Sprintf("[%s] 账号就绪，读取/扫描基础端点…", label))
	results, run, err := runCachedScan(ctx, opts)
	if err != nil {
		if openvpnFallbackEligible(opts) {
			return runMasqueFallback(ctx, opts)
		}
		return fmt.Errorf("scan failed: %w", err)
	}
	cands, err := selectCandidateEndpoints(results, opts.pick)
	if err != nil {
		return err
	}
	if len(cands) == 0 {
		if openvpnFallbackEligible(opts) {
			return runMasqueFallback(ctx, opts)
		}
		if !opts.scanNow {
			stageMsg(fmt.Sprintf("[%s] 无可用基础端点，重新扫描…", label))
			opts.scanNow = true
			return runConnectOpenVPN(ctx, opts)
		}
		return fmt.Errorf("no working endpoint found")
	}
	if openvpnFallbackEligible(opts) && noEndpointSpeedMeasured(cands) {
		// runMasqueFallback 自己会打回退提示，这里不再重复一行（旧日志连续
		// 两条「改用 MASQUE-H2」读起来像失败两次）。
		return runMasqueFallback(ctx, opts)
	}
	stageMsg(fmt.Sprintf("[%s] 基础端点 %d 个可用", label, len(cands)))

	cDir, err := coreDir()
	if err != nil {
		return err
	}
	stageMsg(fmt.Sprintf("[%s] 准备 Clash 核心…", label))
	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		return fmt.Errorf("Clash 核心不可用（应位于 %s）：%w；请放入 mihomo.exe 或用底栏「核心」按钮下载", core.CoreInDir(cDir), err)
	}
	if !protoSupportedBy(bin, cDir, opts.proto) {
		return fmt.Errorf("当前 Core 不支持 %s 协议配置，请升级 Core（Mihomo 官方最新版）", protoLabel(opts.proto))
	}
	if !protoSupportedBy(bin, cDir, probeOpenVPNProto) {
		return fmt.Errorf("当前 Core 不支持 OpenVPN 出站配置，请升级 Core（Mihomo 官方最新版）")
	}
	stageMsg(fmt.Sprintf("[%s] Clash 核心就绪，协议配置校验通过", label))
	// Reap anything a previous session left behind: the core outlives the CLI,
	// and its pid would otherwise keep the mixed port and the state file busy.
	// Killing only the recorded pid is not enough here: a session that failed
	// before saving state leaves no pid behind, and that core then answers
	// every later connect with "port 7890 still in use" — on all six relay
	// combinations alike, which is how this used to burn half a minute and
	// then fail anyway.
	sweepStaleProcesses(bin, label, opts.mixedPort, opts.apiPort)
	if st, lerr := loadState(); lerr == nil {
		if st.Connected && !st.TUN && len(st.ProxySnap) > 0 {
			var snap core.ProxySnapshot
			if json.Unmarshal(st.ProxySnap, &snap) == nil {
				_ = core.UnsetSystemProxy(&snap)
			}
		}
		if st.CorePID > 0 {
			if kerr := core.KillByPID(st.CorePID, core.CoreInDir(cDir)); kerr == nil {
				fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale core (pid %d)", st.CorePID)))
			}
		}
	}

	// The relay pool: cached list first, live fetch otherwise. VPN Gate is often
	// blocked from this network directly, so the fetch can ride the base scan's
	// netstack (fetchVPNGateViaWARP) before any session exists.
	nodes, err := vpnGateNodesFor(ctx, results, run, opts.scanNow)
	if err != nil {
		return fmt.Errorf("获取 VPN Gate 节点失败: %w", err)
	}
	relays := vpnGateCandidates(ctx, nodes, opts.openvpnRegion, opts.openvpnNodePin, vpnGateConnectNodes)
	// Reconnects should reuse the relay that last carried traffic instead of
	// walking the class/latency ladder again. A manual pin always wins, and a
	// region that still has relays of its own is not overridden.
	relays = preferLastGoodVPNGate(relays, opts.openvpnNodePin, opts.openvpnRegion)
	if len(relays) == 0 {
		if opts.openvpnRegion != "" {
			return fmt.Errorf("VPN Gate 当前没有 %s 地区的可用节点，请换一个出口地区", opts.openvpnRegion)
		}
		return fmt.Errorf("VPN Gate 节点列表为空，请稍后重试")
	}
	measured := 0
	for _, n := range relays {
		if n.MeasuredBps > 0 {
			measured++
		}
	}
	if measured > 0 {
		stageMsg(fmt.Sprintf("[%s] 中继速度记忆：%d 个有实测记录，排序已按实测速度优先", label, measured))
	}
	stageMsg(fmt.Sprintf("[%s] 出口候选：%d 个基础端点 × %d 个 VPN Gate 节点（最多尝试 %d 组）",
		label, len(cands), len(relays), min(openvpnMaxAttempts, len(cands)*len(relays))))

	var lastErr error
	tried := 0
	slowRejects := 0
	for _, ce := range cands {
		for i := range relays {
			if tried >= openvpnMaxAttempts {
				break
			}
			// A cancelled attempt must stop the retry loop here: without this
			// the loop kept going, started core after core, and finally
			// reported success for an attempt the user had already abandoned.
			if err := ctx.Err(); err != nil {
				return err
			}
			tried++
			node := relays[i]
			opts.openvpnNode = &node
			stageMsg(fmt.Sprintf("[%s] 基础端点 %s + 出口节点 %s（%s，组合 %d/%d）…",
				label, ce.Endpoint, node.id(), node.CountryShort, tried, min(openvpnMaxAttempts, len(cands)*len(relays))))
			state, serr := startAndVerify(ctx, opts, ce, run, bin, cDir, label, nil)
			if serr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				var slow *slowRelayError
				if errors.As(serr, &slow) {
					// The relay works; only its throughput is unusable. Keep it
					// out of the failure memory — the speed memory already ranks
					// it behind everything else — and spend the next attempt on a
					// different relay.
					lastErr = serr
					slowRejects++
					stageMsg(fmt.Sprintf("[%s] 出口速度过慢（≈%d KB/s），换下一个中继…", label, slow.bps/1024))
					if slowRejects >= openvpnSpeedRetries {
						opts.openvpnAcceptSlow = true
						stageMsg(fmt.Sprintf("[%s] 已连续 %d 个中继偏慢，后续优先保持连接、不再因速度换节点", label, slowRejects))
					}
					continue
				}
			}
			if serr == nil {
				clearVPNGateFailure(node.id())
				rememberLastGoodVPNGate(node)
				persistStateChecked(state)
				stageMsg(fmt.Sprintf("[%s] 连接成功（出口 = VPN Gate %s）", label, node.CountryShort))
				// Say it out loud when the session landed somewhere else: the
				// region is a preference, so a fallback is legitimate — but a
				// silent one looks like the selector is broken.
				if opts.openvpnRegion != "" && !strings.EqualFold(node.CountryShort, opts.openvpnRegion) {
					stageMsg(fmt.Sprintf("[%s] 注意：所选地区 %s 的节点都没连上，本次已改用 %s",
						label, opts.openvpnRegion, node.CountryShort))
				}
				emitStatusAndGuard(state, opts, false, opts.tunMode && runtime.GOOS != "linux")
				return nil
			}
			lastErr = serr
			fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("组合 %s + %s: %v", ce.Endpoint, node.id(), serr)))
			// A port conflict says nothing about this relay: every remaining
			// combination would wait the same five seconds and fail the same
			// way, and the rescan at the end would waste another minute or two.
			// Report the real cause (who holds the port) instead.
			if errors.Is(serr, core.ErrPortInUse) {
				return fmt.Errorf("connect failed: %w", serr)
			}
			// Deliberately NOT markEndpointDead: a relay failure says nothing
			// about the WARP underlay, and evicting a healthy endpoint here would
			// poison the scan cache for every later session.
			if serr != nil && strings.Contains(serr.Error(), "base endpoint") {
				// A dead underlay fails every relay; move on to the next base
				// instead of burning the remaining combinations on it.
				break
			}
			// The relay itself failed; the phone client's 10-minute memory keeps
			// the next attempt (or the automatic retry scan) off this node.
			markVPNGateFailed(node.id())
		}
		if tried >= openvpnMaxAttempts {
			break
		}
	}
	// Every combination failed: move a UDP-family base to the MASQUE-H2
	// underlay first (the current network can handshake UDP yet drop its data
	// plane), then fall back to the old fresh-scan behaviour once that rescue
	// has already been spent.
	if openvpnFallbackEligible(opts) {
		return runMasqueFallback(ctx, opts)
	}
	if shouldRescanAllFailed(opts.pick, opts.scanNow) {
		stageMsg(fmt.Sprintf("[%s] 全部组合失败，重新扫描基础端点并刷新 VPN Gate 节点…", label))
		opts.scanNow = true
		return runConnectOpenVPN(ctx, opts)
	}
	return fmt.Errorf("connect failed: OpenVPN 出口在 %d 个组合上均未通过验证: %w", tried, lastErr)
}

// warmupOpenVPN keeps triggering the chained openvpn outbound until it really
// carries a request. mihomo's inbound gives up on a dial after 5s while the
// outbound keeps its handshake alive for handshake-timeout seconds, so the
// first requests through a fresh session are expected to fail; verifyTunnel
// would otherwise see a dead-looking tunnel on a perfectly healthy relay.
func warmupOpenVPN(ctx context.Context, mixedPort int, label string) error {
	proxyURL := mustParseURL("http://127.0.0.1:" + strconv.Itoa(mixedPort))
	client := &http.Client{
		Timeout: openvpnWarmupReqTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}
	// Plain HTTP on purpose: the exit only has to prove it forwards bytes, and
	// a TLS handshake through a 1s-RTT relay adds time to every attempt.
	target := probePlainURL()
	deadline := time.Now().Add(openvpnWarmupWindow)
	started := time.Now()
	attempts := 0
	fastFails := 0
	var lastErr error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		attempts++
		reqStart := time.Now()
		resp, err := client.Get(target)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent || (resp.StatusCode >= 200 && resp.StatusCode < 400) {
				stageMsg(fmt.Sprintf("[%s] OpenVPN 中继握手完成（第 %d 次探测，%ds）", label, attempts, int(time.Since(started).Seconds())))
				return nil
			}
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		lastErr = err
		// P3-lite：亚秒级失败 = 出站拨号被瞬间拒绝（握手进行中时请求会阻塞
		// 等 runLock，不可能秒回），连续达到阈值说明端口拒绝、重试无意义，
		// 提前放弃把时间让给下一个中继。
		if aborted := warmupFastFail(&fastFails, time.Since(reqStart)); aborted {
			return fmt.Errorf("OpenVPN 中继端口拒绝连接（连续 %d 次秒级失败），提前放弃: %w", fastFails, lastErr)
		}
		if attempts%3 == 0 {
			stageMsg(fmt.Sprintf("[%s] OpenVPN 中继握手中…（%ds）", label, int(time.Since(started).Seconds())))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有请求完成")
	}
	return fmt.Errorf("OpenVPN 中继握手超时（%s 内未建链）: %w", openvpnWarmupWindow, lastErr)
}

// warmupFastFail folds one warmup failure's cost into the consecutive
// instant-failure counter and reports whether the relay is condemned. Any
// slow attempt resets the streak: a slow failure may be a handshake timeout
// that a retry still survives, only instant refusals are definitive.
func warmupFastFail(streak *int, cost time.Duration) bool {
	if cost <= openvpnFastFailCost {
		*streak++
		return *streak >= openvpnFastFailLimit
	}
	*streak = 0
	return false
}

// watchOpenVPNLogs follows mihomo's log stream and reports terminal relay
// events: credential rejection (AUTH_FAILED — a handshake timeout may still
// succeed on a retry, an AUTH_FAILED never does), and the outbound's own
// handshake completion. The success line is a Debugln in mihomo's openvpn
// outbound ("[OpenVPN](<name>) handshake complete: …"), so the stream must
// subscribe at debug level; the info-level stream never shows it. The stream
// disappearing (old core, no API) is harmless: warm-up then falls back to its
// time window and its HTTP probes.
func watchOpenVPNLogs(ctx context.Context, apiPort int, name string) (<-chan string, <-chan struct{}, func()) {
	fatal := make(chan string, 1)
	linked := make(chan struct{})
	streamCtx, cancel := context.WithCancel(ctx)
	go func() {
		url := "http://127.0.0.1:" + strconv.Itoa(apiPort) + "/logs?level=debug"
		req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, url, nil)
		if err != nil {
			return
		}
		client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 4096), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if reason := vpnAuthFailure(line); reason != "" {
				select {
				case fatal <- reason:
				default:
				}
				return
			}
			if openVPNLinkedLine(name, line) {
				close(linked)
				return
			}
		}
	}()
	return fatal, linked, cancel
}

// openVPNLinkedLine matches mihomo's openvpn outbound handshake-completion
// debug line for this specific outbound: "[OpenVPN](<name>) handshake complete:".
func openVPNLinkedLine(name, line string) bool {
	marker := "[OpenVPN](" + name + ") handshake complete"
	return strings.Contains(line, marker)
}

// vpnAuthFailure recognises a definitive OpenVPN credential rejection. This
// must stay narrow: a handshake timeout may still succeed on a retry, an
// AUTH_FAILED never does.
func vpnAuthFailure(line string) string {
	low := strings.ToLower(line)
	if strings.Contains(low, "auth_failed") || strings.Contains(low, "openvpn authentication failed") {
		return "AUTH_FAILED"
	}
	return ""
}

// connectPsiphonOn runs one two-axis attempt: render the base-protocol + Psiphon
// config, start mihomo, let startAndVerify's hook bring Psiphon up behind it and
// wait for a real tunnel, then verify traffic through the mixed port (which now
// exits via Psiphon). The base protocol is never verified on its own — the only
// thing that matters is that the final exit passes real traffic.
func connectPsiphonOn(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string, l psiphonLaunch) (clientState, error) {
	ps := &Psiphon{}
	state, err := startAndVerify(ctx, opts, ce, run, bin, cDir, label, func() error {
		// Fail fast. The scan verifies an endpoint inside its own netstack, which
		// says nothing about whether mihomo's outbound can actually forward
		// through it — and a dead underlay must cost seconds, not the whole
		// Psiphon tunnel wait. Probe the underlay inbound once before Psiphon.
		under := underlaySocksPort(opts.mixedPort)
		if err := probeUnderlaySocks(ctx, under, 8*time.Second); err != nil {
			return fmt.Errorf("underlay 数据面不可用 (socks 127.0.0.1:%d): %w", under, err)
		}
		stageMsg(fmt.Sprintf("[%s] underlay 数据面可用，启动 Psiphon（上游 %s）…", label, l.Upstream))
		if err := ps.Start(ctx, l); err != nil {
			return fmt.Errorf("psiphon start: %w", err)
		}
		if err := ps.WaitForSocks(ctx, 60*time.Second); err != nil {
			return fmt.Errorf("psiphon socks not ready: %w", err)
		}
		stageMsg(fmt.Sprintf("[%s] Psiphon SOCKS 127.0.0.1:%d 就绪，等待隧道…", label, ps.Port()))
		if err := ps.WaitForTunnel(ctx, psiphonTunnelWait); err != nil {
			return err
		}
		stageMsg(fmt.Sprintf("[%s] Psiphon 隧道已建立", label))
		return nil
	})
	if err != nil {
		_ = ps.Stop()
		return clientState{}, err
	}
	// Give Psiphon another draw when it landed on an unusably slow server: the
	// exit alone decides its throughput (measured spread ~150–700 KB/s behind the
	// same underlay). A restart reuses the SAME SOCKS port, so mihomo's rendered
	// config keeps pointing at it. Slow-but-working is accepted, never failed.
	for attempt := 0; ; attempt++ {
		bps := measureDownBps(opts.mixedPort, psiphonSpeedProbeBytes, psiphonSpeedProbeTimeout)
		if bps <= 0 {
			break
		}
		stageMsg(fmt.Sprintf("[%s] Psiphon 出口速度 ≈ %d KB/s", label, bps/1024))
		if bps >= psiphonMinBps || attempt >= psiphonSpeedRetries {
			break
		}
		stageMsg(fmt.Sprintf("[%s] 出口过慢（<%d KB/s），重启 Psiphon 换服务器…", label, psiphonMinBps/1024))
		if serr := ps.Stop(); serr != nil {
			break
		}
		if serr := ps.Start(ctx, l); serr != nil {
			break
		}
		if serr := ps.WaitForSocks(ctx, 60*time.Second); serr != nil {
			break
		}
		if serr := ps.WaitForTunnel(ctx, psiphonTunnelWait); serr != nil {
			break
		}
	}
	// startAndVerify already proved a real request completed through the mixed
	// port (which exits via Psiphon) — record that as the terminal lifecycle
	// state, distinct from "SOCKS up" and "tunnel established".
	ps.MarkRealTrafficReady()
	// Proto stays the base protocol (A1): the exit switch lives in PsiphonMode,
	// so a "WG" session with Psiphon on is Proto=wg + PsiphonMode=true, never a
	// fabricated "Psiphon" protocol that health/repair would mis-route.
	state.PsiphonMode = true
	state.PsiphonPID = ps.PID()
	state.PsiphonSocksPort = ps.Port()
	state.PsiphonRegion = opts.psiphonRegion
	return state, nil
}

// probeUnderlaySocks proves the underlay actually carries data end to end: it
// opens a SOCKS5 connection through the base protocol's dedicated localhost SOCKS
// and requires a real HTTP response. A bare SOCKS CONNECT is NOT enough — for a
// WireGuard-family outbound mihomo dials on the gVisor stack and can answer the
// CONNECT before any packet has crossed the tunnel, so "connect succeeded" is a
// false positive on exactly the dead underlay this check exists to catch.
func probeUnderlaySocks(ctx context.Context, port int, timeout time.Duration) error {
	if port <= 0 {
		return fmt.Errorf("underlay socks 端口未知")
	}
	addr, path, err := probeUnderlayTarget()
	if err != nil {
		return err
	}
	conn, err := socks5Dial(ctx, port, addr, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", path, addr); err != nil {
		return fmt.Errorf("underlay 写入失败: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("underlay 无响应（基础协议 outbound 未承载流量）: %w", err)
	}
	if !strings.HasPrefix(line, "HTTP/") {
		return fmt.Errorf("underlay 响应异常: %q", strings.TrimSpace(line))
	}
	return nil
}

// socks5Dial opens a no-auth SOCKS5 connection through the localhost SOCKS at
// socksPort to addr ("host:port"), sending the host as a domain name so the exit
// resolves it (SOCKS5h) — the probe then never depends on the host's resolver.
func socks5Dial(ctx context.Context, socksPort int, addr string, timeout time.Duration) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("probe addr %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("probe addr %q: %w", addr, err)
	}
	if host == "" || len(host) > 255 {
		return nil, fmt.Errorf("probe host %q invalid", host)
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(socksPort)))
	if err != nil {
		return nil, fmt.Errorf("连接 underlay SOCKS 失败: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	// Greeting: VER=5, NMETHODS=1, METHODS=[0x00] (no auth).
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		conn.Close()
		return nil, err
	}
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("underlay SOCKS 无响应: %w", err)
	}
	if greeting[0] != 0x05 || greeting[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("underlay SOCKS 未接受无认证 (% x)", greeting[:])
	}
	// CONNECT host:port with ATYP=0x03 (domain name).
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}
	req = append(req, host...)
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("underlay CONNECT 无响应: %w", err)
	}
	if head[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("underlay 拒绝 CONNECT (SOCKS code %d)", head[1])
	}
	// Drain the bound address that follows the reply head.
	var skip int
	switch head[3] {
	case 0x01:
		skip = 4 + 2
	case 0x04:
		skip = 16 + 2
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			conn.Close()
			return nil, err
		}
		skip = int(l[0]) + 2
	default:
		conn.Close()
		return nil, fmt.Errorf("underlay 响应地址类型未知 (%d)", head[3])
	}
	if _, err := io.ReadFull(conn, make([]byte, skip)); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// startAndVerify renders the config for one endpoint, starts the core, and
// proves the tunnel passes traffic through the local mixed port — all BEFORE
// the system proxy is touched, so the host is never pointed at a tunnel that
// does not pass traffic. Only after the data plane is verified is the proxy
// set (and a blocked proxy edit degrades to a warning, never a teardown of a
// working tunnel). On verification failure the core is stopped and nothing
// host-side was mutated, so the candidate loop retries on a clean machine.
// The optional afterReady hook runs once the core is listening but before the
// data plane is verified: the Psiphon exit uses it to bring its sidecar up (and
// wait for a real tunnel) so the verification below already exercises the final
// egress. Every non-Psiphon caller passes nil and the flow is unchanged.
// releaseSessionPorts clears whatever listens on the ports this session needs.
//
// The session owns its ports. A listener there is either a leftover core or
// another proxy app; waiting for it to leave on its own is what turned one
// stray process into a connect that could never succeed, so the connect ends it
// and logs which process it was. Foreign apps included on purpose: the user
// asked for the ports to be taken on connect, and a named line in the log beats
// a "port in use" dead end.
func releaseSessionPorts(label string, mixedPort, apiPort int) {
	for _, p := range []int{mixedPort, apiPort} {
		for _, who := range core.KillPortHolders(p) {
			stageMsg(fmt.Sprintf("[%s] 端口 %d 被 %s 占用，已结束该进程", label, p, who))
		}
	}
}

func startAndVerify(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string, afterReady func() error) (clientState, error) {
	// The carrier node is resolved here, after the endpoint is chosen and the
	// core is about to be rendered: fetching (or picking from cache) needs the
	// subscription only, and doing it before the render means a broken
	// subscription fails with its own message instead of as a core error.
	if err := resolveSubscriptionCarrier(&opts); err != nil {
		return clientState{}, err
	}
	if opts.fastAccept {
		// 秒连快路径：CONNECT-IP 握手已经成功，不再起 probe 实例跑
		// verifyTunnel。直接起最终会话（TUN 模式只起一个 TUN 内核），
		// 立即返回 Connected；数据面核验与自动换端点由后台 guard 承担。
		return startFastAccepted(ctx, opts, ce, run, bin, cDir, label)
	}
	// A TUN session is adopted in two steps, and this is the first: the probe
	// renderer drops the TUN inbound, so it starts a mixed port ONLY. A
	// candidate that fails the checks below leaves the LAN untouched - no
	// device, no route, no DNS edit. Before 2026-11-18 the TUN came up with
	// the core itself, so every failing attempt (and -hold makes the retries
	// continuous) put the whole house behind a tunnel that was still being
	// tested, with no way back short of killing the process.
	probeOpts := opts
	if opts.tunMode {
		probeOpts.tunMode = false
	}
	configYAML, err := renderClientConfig(probeOpts, ce, run)
	if err != nil {
		return clientState{}, err
	}
	c, err := core.New(core.Config{
		BinaryPath: bin,
		WorkDir:    cDir,
		MixedPort:  probeOpts.mixedPort,
		APIPort:    probeOpts.apiPort,
		TUN:        probeOpts.tunMode,
		// A coreLog is attached only by the GUI (its log panel tee): that is
		// exactly the session type whose core must die with the client. The
		// CLI connect returns and leaves the core serving on purpose.
		TieCoreToClient: opts.coreLog != nil,
		LogWriter:       opts.coreLog,
	})
	if err != nil {
		return clientState{}, err
	}
	if c.Running() {
		return clientState{}, fmt.Errorf("core already running - disconnect first")
	}
	stageMsg(fmt.Sprintf("[%s] 生成并写入 Clash 配置…", label))
	if err := c.WriteConfig(configYAML); err != nil {
		return clientState{}, err
	}
	stageMsg(fmt.Sprintf("[%s] 启动 Clash 核心…", label))
	if err := c.Start(); err != nil {
		return clientState{}, err
	}
	stageMsg(fmt.Sprintf("[%s] Core 已启动 (PID=%d)，等待隧道就绪…", label, c.PID()))
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.WaitReady(waitCtx); err != nil {
		_ = c.Stop()
		// A crash carries an actionable cause; say it here rather than leaving
		// the user with "not ready" five times in a row.
		var crash *core.CrashError
		if errors.As(err, &crash) {
			stageMsg(fmt.Sprintf("[%s] %s", label, crash.Hint()))
		}
		return clientState{}, err
	}
	stageMsg(fmt.Sprintf("[%s] 隧道就绪，开始数据面验证…", label))
	if afterReady != nil {
		if err := afterReady(); err != nil {
			_ = c.Stop()
			return clientState{}, err
		}
	}
	// The chained openvpn outbound handshakes lazily on its first dial and
	// outlives the inbound's 5s dial timeout, so the tunnel is warmed up with
	// repeated requests before verifyTunnel judges it. A relay that cannot link
	// within the window is a dead candidate, not a slow one.
	if opts.openvpnMode {
		stageMsg(fmt.Sprintf("[%s] 预热 OpenVPN 中继（握手窗口 %s）…", label, openvpnWarmupWindow))
		warmCtx, cancelWarm := context.WithCancel(ctx)
		defer cancelWarm() // 所有返回路径都要释放预热 context（fatal 分支会提前调用）
		fatalCh, linkedCh, stopWatch := watchOpenVPNLogs(warmCtx, opts.apiPort, mihomoOpenVPNName)
		warmDone := make(chan error, 1)
		go func() { warmDone <- warmupOpenVPN(warmCtx, opts.mixedPort, label) }()
		select {
		case werr := <-warmDone:
			stopWatch()
			if werr != nil {
				_ = c.Stop()
				return clientState{}, werr
			}
		case reason := <-fatalCh:
			// AUTH_FAILED is terminal for this relay: retrying the same node
			// only spends the rest of the window before rotating anyway.
			cancelWarm()
			stopWatch()
			_ = c.Stop()
			return clientState{}, fmt.Errorf("OpenVPN 出口认证被拒绝（%s），立即换节点", reason)
		case <-linkedCh:
			// The core's own debug line says the relay linked. Cut the warmup
			// here — often seconds before the next serial HTTP probe would
			// have noticed — and let verifyTunnel provide the real proof.
			cancelWarm()
			stopWatch()
			stageMsg(fmt.Sprintf("[%s] 中继握手完成（内核日志确认）", label))
		}
	}

	// mihomo listening says nothing about the tunnel: with a dead endpoint the
	// proxy accepts CONNECT, the dial through the dark tunnel times out, and
	// every page fails. Only completed round-trips through the mixed port
	// (HTTPS, DNS via the hostname, optional IPv6, exit IP) prove it. The
	// system proxy is still untouched here — a failed candidate leaves no
	// host mutation to undo.
	probe, perr := verifyTunnel(ctx, probeOpts, func(msg string) { stageMsg(fmt.Sprintf("[%s] %s", label, msg)) })
	if perr != nil {
		_ = c.Stop()
		return clientState{}, fmt.Errorf("数据面验证失败: %w", perr)
	}
	// 出口地区偏好：连接时核验实际落点（探测拿到的边缘 colo 国家）。候选的
	// 扫描 geo 可能过时，实际落点不符就换下一个候选；探测完全拿不到地理
	// 应答（只剩 IP 回显 / IPv6-only）不算不符，保持连接（上游同一语义）。
	if regionPrefApplies(opts) {
		if mismatch, known := regionMismatchResult(opts.countries, probe.NodeISO); known && mismatch {
			_ = c.Stop()
			return clientState{}, fmt.Errorf("出口地区不符：期望 %s，实际落点 %s（%s）",
				regionWantLabel(opts.countries), probe.NodeISO, probe.Colo)
		}
	}

	// A relay that passed every data-plane check can still be unusable: the
	// verification transfer also measured its throughput, and a VPN Gate relay
	// under the floor makes every page crawl. Remember the measurement for the
	// picker's ranking, then rotate — bounded by the loop, so a network where
	// every relay is slow still ends connected instead of failing.
	if opts.openvpnMode && opts.openvpnNode != nil && probe.MeasuredBps > 0 {
		bps := probe.MeasuredBps
		rememberVPNGateSpeed(opts.openvpnNode.id(), bps)
		stageMsg(fmt.Sprintf("[%s] 出口实测速度 ≈ %d KB/s", label, bps/1024))
		// A pinned relay is the user's choice: report its speed, never rotate
		// away from it on speed alone.
		if opts.openvpnSpeedGate && opts.openvpnNodePin == "" && bps < openvpnMinBps {
			if !opts.openvpnAcceptSlow {
				_ = c.Stop()
				return clientState{}, &slowRelayError{bps: bps}
			}
			stageMsg(fmt.Sprintf("[%s] 出口偏慢（低于 %d KB/s），但已无更快的候选，保留当前连接", label, openvpnMinBps/1024))
		}
	}

	// The exit carries real traffic; only now is adopting the LAN defensible.
	// The probe instance ran without the TUN inbound, so stopping it puts the
	// LAN back exactly where it was. The second instance takes the ports over
	// with the TUN inbound and owns the adoption from here on.
	if opts.tunMode {
		stageMsg(fmt.Sprintf("[%s] 出口已验证，切换到 TUN 接管整屋流量…", label))
		_ = c.Stop()
		c, err = adoptTun(ctx, opts, ce, run, bin, cDir, label)
		if err != nil {
			return clientState{}, err
		}
	}

	state := buildConnectedState(opts, ce, run, c, probe)
	return finalizeConnected(ctx, opts, state, label)
}

// startFastAccepted 是 MASQUE-H2「秒连」路径的落地：CONNECT-IP 握手已成功，
// 不再起 probe 实例做数据面验证，直接起最终会话并回报 Connected。TUN 模式
// 只启动一个带 TUN 入站的内核（省掉 probe 内核的启动/停止），非 TUN 模式
// 照常起本地混合端口。数据面是否真的通、端点要不要换，由 connect 成功后
// ensureSessionGuard 拉起的后台 guard（checkDataPlane + repairOnce）负责；
// guard 核验通过时还会把出口 IP/国家/机房回填进 state.json（界面的出口卡片
// 靠它显示）。
func startFastAccepted(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string) (clientState, error) {
	if opts.tunMode {
		stageMsg(fmt.Sprintf("[%s] 秒连：握手成功，直接启动 TUN 会话（数据面由守护进程后台核验）…", label))
		c, err := adoptTun(ctx, opts, ce, run, bin, cDir, label)
		if err != nil {
			return clientState{}, err
		}
		state := buildConnectedState(opts, ce, run, c, clientState{})
		return finalizeConnected(ctx, opts, state, label)
	}
	stageMsg(fmt.Sprintf("[%s] 秒连：握手成功，直接启动核心（数据面由守护进程后台核验）…", label))
	configYAML, err := renderClientConfig(opts, ce, run)
	if err != nil {
		return clientState{}, err
	}
	c, err := core.New(core.Config{
		BinaryPath:      bin,
		WorkDir:         cDir,
		MixedPort:       opts.mixedPort,
		APIPort:         opts.apiPort,
		TUN:             false,
		TieCoreToClient: opts.coreLog != nil,
		LogWriter:       opts.coreLog,
	})
	if err != nil {
		return clientState{}, err
	}
	if c.Running() {
		return clientState{}, fmt.Errorf("core already running - disconnect first")
	}
	if err := c.WriteConfig(configYAML); err != nil {
		return clientState{}, err
	}
	if err := c.Start(); err != nil {
		return clientState{}, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.WaitReady(waitCtx); err != nil {
		_ = c.Stop()
		var crash *core.CrashError
		if errors.As(err, &crash) {
			stageMsg(fmt.Sprintf("[%s] %s", label, crash.Hint()))
		}
		return clientState{}, err
	}
	state := buildConnectedState(opts, ce, run, c, clientState{})
	return finalizeConnected(ctx, opts, state, label)
}

// buildConnectedState 把一次成功会话的持久化字段装进 clientState。probe 在
// 秒连路径上是零值（没做数据面核验），出口 IP/国家/机房留待后台 guard 核验
// 成功后回填，其余字段与普通连接完全一致。
func buildConnectedState(opts options, ce cachedEndpoint, run protoRun, c *core.Core, probe clientState) clientState {
	// The user-facing protocol: a dialer-proxy chain is WARP-in-WARP or MASQUE
	// in MASQUE, not the carrier it happens to be rendered as.
	protoName := run.name
	if chainUserProto != "" {
		protoName = chainUserProto
	} else if opts.through != "" {
		protoName = protoWWarp
	}
	state := clientState{
		Proto:              protoName,
		Endpoint:           ce.Endpoint,
		Country:            ce.Country,
		Colo:               ce.Colo,
		NodeCity:           ce.NodeCity,
		LatencyMS:          ce.EpPingMS,
		TunLatMS:           ce.TunPingMS,
		LatencyMeasured:    ce.EpPingMS > 0,
		TunLatencyMeasured: ce.TunPingMS > 0,
		Connected:          true,
		MixedPort:          opts.mixedPort,
		APIPort:            opts.apiPort,
		CorePID:            c.PID(),
		TUN:                opts.tunMode,
		AllowLan:           opts.allowLan,
		Family:             opts.ipFamily(),
		NoProxy:            opts.noProxy,
		StartedAt:          time.Now().Format(time.RFC3339),
		// Recorded so a health repair rebuilds the same session, not a default
		// one: see clientState.ProxyMode.
		ProxyMode:    opts.proxyMode,
		DNS:          opts.dns,
		SubCarrier:   opts.subCarrier,
		SubURL:       opts.subURL,
		SubNode:      opts.subNode,
		DNSLeak:      opts.dnsLeak,
		DomainDirect: strings.Join(opts.domainDirect, ","),
		DomainProxy:  strings.Join(opts.domainProxy, ","),
		// 地区偏好随会话落盘：guard 修复只凭 state 重建会话，丢了它
		// 一次自动修复就会悄悄连到别的地区。
		ExitCountries: strings.Join(opts.countries, ","),
	}
	state.MeasuredBps = probe.MeasuredBps
	// The exit descriptor travels in state: health repair rebuilds the session
	// from state.json alone, and without the relay it would silently drop the
	// OpenVPN exit and reconnect to the bare underlay.
	//
	// It also carries the exit's own geo, because ce.Country/ce.Colo describe
	// the WARP *carrier*. When the probe below only reaches an IP echo (VPN
	// Gate exits occasionally cannot reach Cloudflare), leaving the carrier's
	// country in place painted the underlay's flag on the home page while the
	// exit was Thai.
	if opts.openvpnMode && opts.openvpnNode != nil {
		node := *opts.openvpnNode
		state.OpenVPNMode = true
		state.OpenVPNRegion = opts.openvpnRegion
		state.OpenVPNNode = &node
		if cc := strings.ToUpper(node.CountryShort); cc != "" {
			state.Country = cc
		}
		state.Colo = ""
		state.NodeCity = ""
	}
	// The exit IP may legitimately stay empty when every probe URL refuses
	// this egress (CN nodes 403 speed.cloudflare.com): the round-trip itself
	// proved the tunnel. The status loop keeps filling the fields in live.
	state.ExitIP = probe.ExitIP
	if probe.Country != "" {
		state.Country = probe.Country
	}
	if probe.Colo != "" {
		state.Colo = probe.Colo
	}
	if probe.NodeCity != "" {
		state.NodeCity = probe.NodeCity
	}
	if probe.NodeISO != "" {
		state.NodeISO = probe.NodeISO
	}
	return state
}

// finalizeConnected 在数据面通过（或秒连路径握手成功）之后把主机指向刚起来
// 的隧道：设置系统代理、macOS 接管 DNS。任何一条失败路径都不会走到这里。
func finalizeConnected(ctx context.Context, opts options, state clientState, label string) (clientState, error) {
	// Data plane proven — now, and only now, point the host at the tunnel.
	// TUN mode leaves the proxy untouched (the tun device routes everything),
	// and -no-proxy skips the WinINET edit entirely (manual/headless setups
	// point apps at the mixed port themselves).
	// Last checkpoint: the tunnel is up and verified, but if the user cancelled
	// while that was happening, pointing the host at it would be a session
	// nobody asked for. Returning here leaves the core to the caller's cleanup.
	if err := ctx.Err(); err != nil {
		return clientState{}, err
	}
	// macOS captures traffic with the tun device only: it routes everything at
	// the network layer, so the system/browser proxy never needs editing - and
	// undoing a proxy edit on every exit (and losing direct LAN/中国网络 access
	// while connected) is precisely what users asked us to stop doing. The
	// proxy edit stays available on Windows, where WinINET capture is the norm.
	if hostProxyManaged() && !opts.tunMode && !opts.noProxy {
		if opts.fastAccept {
			stageMsg(fmt.Sprintf("[%s] 秒连：设置系统代理…", label))
		} else {
			stageMsg(fmt.Sprintf("[%s] 数据面验证通过，设置系统代理…", label))
		}
		snap, err := core.SetSystemProxy(opts.mixedPort)
		if err != nil && proxyHelperAllowed() {
			// Security software on some hosts blocks every non-elevated
			// write path (registry, wininet API, even reg.exe). The elevated
			// daemon takes over: one UAC prompt now, and every later proxy
			// edit this session (switch, disconnect, exit) is silent.
			stageMsg(fmt.Sprintf("[%s] 代理写入被拦截，启动后台授权服务（仅本次需要 UAC 确认）…", label))
			if herr := core.SetSystemProxyElevated(opts.mixedPort); herr == nil {
				err = nil
			} else {
				stageMsg(fmt.Sprintf("[%s] 后台授权失败: %v", label, herr))
			}
		}
		if err != nil {
			// The core is up and the mixed port serves verified traffic; a
			// blocked host-side proxy edit (antivirus proxy-hijack heuristic,
			// locked-down machine) must not tear down a working tunnel. Stay
			// connected and surface a warning with the manual fallback.
			state.ProxyWarn = err.Error()
			stageMsg(fmt.Sprintf("[%s] 系统代理设置被拦截：请手动把系统/浏览器代理指向 127.0.0.1:%d", label, opts.mixedPort))
		} else if raw, err := json.Marshal(snap); err == nil {
			state.ProxySnap = raw
		}
		if err == nil {
			// Say WHICH interface carries it: "proxy set" on a service traffic
			// does not use is the exact shape of "connected but no internet".
			stageMsg(fmt.Sprintf("[%s] 系统代理已生效（%s → 127.0.0.1:%d）", label, core.ActiveServiceName(), opts.mixedPort))
		}
	}
	// TUN routes packets, not names. The system resolver still asks the LAN
	// gateway, whose poisoned answers point blocked domains at blackhole IPs —
	// traffic then enters a working tunnel aimed at the wrong address, which
	// reads as "connected but YouTube won't load". Point the resolver at the
	// core so answers come from the same exit the packets use.
	//
	// This is the only host setting TUN mode writes on macOS; the proxy is
	// deliberately left alone.
	if opts.tunMode && runtime.GOOS == "darwin" {
		if svc := core.ActiveServiceName(); svc != "" && svc != "未知网络服务" {
			state.DNSService = svc
			// Snapshot the resolvers we are replacing. Our own address is
			// stripped: on a reconnect the service is already pointing at the
			// core, and recording 127.0.0.1 as the "original" would make
			// disconnect restore a dead listener instead of DHCP — the whole
			// machine loses DNS the moment the core dies.
			state.DNSSnap = withoutLocalDNS(core.SystemDNSServers(svc))
			if derr := core.SetSystemDNS(svc, []string{core.LocalDNSAddr}); derr != nil {
				stageMsg(fmt.Sprintf("[%s] 系统 DNS 接管失败（%s）：%v", label, svc, derr))
			} else {
				stageMsg(fmt.Sprintf("[%s] 系统 DNS 已接管（%s → %s），解析走隧道", label, svc, core.LocalDNSAddr))
			}
		}
	}
	return state, nil
}

// adoptTun starts the TUN session proper, once the probe instance has proved
// the exit carries traffic.
//
// The probe ran with tunMode=false, so stopping it restores the LAN exactly.
// Everything here is a local operation (device creation, route insertion)
// except the final round-trip, which is why the window in which the house
// depends on a brand-new core is seconds long instead of the whole candidate
// loop. The LAN is NOT touched if this returns an error.
func adoptTun(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string) (*core.Core, error) {
	cfg, err := renderClientConfig(opts, ce, run)
	if err != nil {
		return nil, err
	}
	c, err := core.New(core.Config{
		BinaryPath:      bin,
		WorkDir:         cDir,
		MixedPort:       opts.mixedPort,
		APIPort:         opts.apiPort,
		TUN:             true,
		TieCoreToClient: opts.coreLog != nil,
		LogWriter:       opts.coreLog,
	})
	if err != nil {
		return nil, err
	}
	if err := c.WriteConfig(cfg); err != nil {
		return nil, err
	}
	stageMsg(fmt.Sprintf("[%s] 启动 TUN 会话…", label))
	if err := c.Start(); err != nil {
		return nil, err
	}
	wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.WaitReady(wctx); err != nil {
		_ = c.Stop()
		var crash *core.CrashError
		if errors.As(err, &crash) {
			stageMsg(fmt.Sprintf("[%s] %s", label, crash.Hint()))
		}
		return nil, err
	}
	// The controller answering says nothing about the device: auto-route runs
	// after it, and the LAN is not actually adopted until the interface
	// exists. Reporting "connected" on a device that never appeared is exactly
	// the shape of the 2026-11-18 outage.
	if !waitTunDevice(ctx, 10*time.Second) {
		_ = c.Stop()
		teardownTunDevice()
		return nil, fmt.Errorf("TUN 接管超时：%s 未出现", tunDeviceName())
	}
	// An OpenVPN exit handshakes lazily on its first dial, and the restart
	// above threw away the handshake the probe already paid for. Warm it up
	// again before judging the adoption, otherwise a healthy relay reads as
	// dead and the loop rotates away from a good node.
	if opts.openvpnMode {
		stageMsg(fmt.Sprintf("[%s] 重新预热 OpenVPN 中继…", label))
		if werr := warmupOpenVPN(ctx, opts.mixedPort, label); werr != nil {
			_ = c.Stop()
			teardownTunDevice()
			return nil, werr
		}
	}
	// One more round-trip through the mixed port. The exit just passed a full
	// verification, so a failure here means the restart broke something - the
	// caller retries this same endpoint rather than declaring it bad.
	// 秒连路径（fastAccept）握手成功即宣告 Connected，这里不做阻塞探测：
	// 数据面由后台 guard 核验，不通则自动换端点（repairOnce）。
	if opts.fastAccept {
		stageMsg(fmt.Sprintf("[%s] 秒连：跳过接管后数据面验证（守护进程后台核验）", label))
	} else if _, perr := fetchExitProbe(ctx, opts.mixedPort); perr != nil {
		if !sleepCtx(ctx, verifyRetryDelay) {
			_ = c.Stop()
			teardownTunDevice()
			return nil, ctx.Err()
		}
		if _, perr = fetchExitProbe(ctx, opts.mixedPort); perr != nil {
			_ = c.Stop()
			teardownTunDevice()
			return nil, fmt.Errorf("接管后数据面不通: %w", perr)
		}
	}
	// LAN 保底（2026-11-19 第三次断网事故）。本机代理端口通了不代表接管层
	// 通了：auto-route 已经吸走默认路由，防火墙 zone 落地前 fw4 会丢掉所有
	// LAN→TUN 的转发。init.d post_up 加完 zone 会留就绪标记，等它出现后再
	// 探测一次真实数据面（不带源绑定的本机流量会被 auto-route 规则捕获进
	// TUN，等效于验证整条出国链路）——不过关就立刻回滚，绝不带着坏接管
	// 进入 connected。注意探测绝不能绑定源地址：绑定源的包不匹配 auto-route
	// 规则，从 WAN 明文出去访问被墙端点，必然超时（v1.10.1 真机教训）。
	if serviceManaged() && tunDeviceName() != "" {
		stageMsg(fmt.Sprintf("[%s] 等待接管层就绪（防火墙/DNS）…", label))
		if !waitRouterReadyFlag(ctx, 90*time.Second) {
			_ = c.Stop()
			teardownTunDevice()
			return nil, fmt.Errorf("接管层未就绪：init.d 未确认防火墙 zone 与 DNS（90 秒）")
		}
		if opts.fastAccept {
			// 秒连路径：接管层结构（TUN 设备/防火墙 zone/DNS）已就绪，数据面
			// 交给 guard 每轮 checkDataPlane + lanPlaneProbe/dnsPlaneProbe 判定：
			// 端点死 → repairOnce 换端点；接管层坏 → 自动 stopRouterService。
			stageMsg(fmt.Sprintf("[%s] 秒连：接管层已就绪，跳过局域网数据面验证（守护进程后台核验）", label))
			return c, nil
		}
		stageMsg(fmt.Sprintf("[%s] 验证局域网数据面…", label))
		var lanErr, dnsErr error
		for i := 0; i < 4; i++ {
			lanErr = lanPlaneProbe(ctx, 12*time.Second)
			dnsErr = dnsPlaneProbe(ctx, 8*time.Second)
			if lanErr == nil && dnsErr == nil {
				break
			}
			// fw zone / dnsmasq 刚落地，conntrack 清表后首包可能慢，给几轮机会
			if !sleepCtx(ctx, 5*time.Second) {
				break
			}
		}
		if lanErr != nil || dnsErr != nil {
			_ = c.Stop()
			teardownTunDevice()
			if lanErr != nil {
				return nil, fmt.Errorf("局域网数据面验证失败（保底回滚）: %w", lanErr)
			}
			return nil, fmt.Errorf("全屋 DNS 链路验证失败（保底回滚）: %w", dnsErr)
		}
	}
	return c, nil
}

// teardownTunDevice removes the pinned tunnel interface and the policy rules
// that mihomo's auto-route installed for it.
//
// mihomo is supposed to undo both on exit, and on ImmortalWrt 24.10 it does
// not: a graceful disconnect logs `disconnected`, the core vanishes, and ace0
// is still UP with its ip rules intact (measured on hardware 2026-11-18). With
// table 2022 empty the leftover rules are inert, which is worse than broken -
// nothing looks wrong until something refills that table, and then every
// matching packet disappears without a trace. The init script sweeps them too;
// this is the layer that also covers a CLI disconnect nobody wraps in stop.
func teardownTunDevice() {
	dev := tunDeviceName()
	if dev == "" {
		return
	}
	// Rules first: deleting the link drops the routes it owned, but never the
	// rules that point at the table those routes lived in.
	if out, err := exec.Command("ip", "rule", "show").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, "lookup 2022") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			pref := strings.TrimSuffix(fields[0], ":")
			_ = exec.Command("ip", "rule", "del", "pref", pref, "lookup", "2022").Run()
		}
	}
	if exec.Command("ip", "link", "show", dev).Run() == nil {
		_ = exec.Command("ip", "link", "del", dev).Run()
	}
}

// waitTunDevice waits for the pinned tunnel interface to appear. On macOS the
// name is kernel-assigned (empty here), and the core's own readiness is the
// only available signal.
func waitTunDevice(ctx context.Context, timeout time.Duration) bool {
	dev := tunDeviceName()
	if dev == "" {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat("/sys/class/net/" + dev); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if !sleepCtx(ctx, 200*time.Millisecond) {
			return false
		}
	}
}

// markEndpointDead persists a tunnel-verification failure in the scan cache so
// later connects skip straight past the endpoint instead of timing out on it
// again. Endpoints CF has silenced for this network only recover on a fresh
// scan, which is also the only thing that un-does the mark.
func markEndpointDead(opts options, ce cachedEndpoint) {
	store, err := cache.Open(cache.Options{TTL: scanTTL})
	if err != nil {
		return
	}
	// scanKeyFor, not opts.proto: a chained connect must mark the endpoint
	// dead in the chain's own cache (wwarp), not in the outer carrier's plain
	// cache where it never gets looked up again.
	key := scanCacheKey(scanKeyFor(opts), opts.ipv6)
	raw, ok := store.Get(key)
	if !ok {
		return
	}
	var cs cachedScan
	if json.Unmarshal(raw, &cs) != nil {
		return
	}
	changed := false
	for i := range cs.Results {
		if cs.Results[i].Endpoint == ce.Endpoint && cs.Results[i].Working {
			cs.Results[i].Working = false
			changed = true
		}
	}
	if !changed {
		return
	}
	if raw, err := json.Marshal(cs); err == nil {
		_ = store.Put(key, raw)
	}
}

// pickOuterEndpoint resolves the outer carrier endpoint for a WARP-in-WARP
// connect: it runs (or loads) the ordinary cached scan for the outer protocol
// and returns its best working endpoint. The outer half of a chain is just a
// plain tunnel, so its scan is the plain one — never the chained scan, which
// is what the inner half uses.
func pickOuterEndpoint(ctx context.Context, opts options) (string, error) {
	outerOpts := opts
	outerOpts.proto = opts.outerProto
	outerOpts.through = ""
	// Inherit scanNow: a fresh-scan retry (every inner candidate died on this
	// outer) must rescan the outer pool too, or the same dead endpoint wins
	// the re-pick straight from the stale cache.
	outerOpts.scanNow = opts.scanNow
	outerOpts.pick = ""
	results, _, err := runCachedScan(ctx, outerOpts)
	if err != nil {
		return "", fmt.Errorf("outer endpoint scan failed: %w", err)
	}
	best, ok := pickBest(results)
	if !ok {
		return "", fmt.Errorf("no working outer endpoint for %s: run a scan first", opts.outerProto)
	}
	return best.Endpoint, nil
}

// restoreHostProxy puts WinINET back the way it was before the session, and
// falls back to simply switching it off when no snapshot was persisted: a
// connect that died before saving one still left the proxy pointing at a port
// that is about to stop listening, and "no internet after quitting" is exactly
// that leftover.
func restoreHostProxy(state clientState) {
	if !hostProxyManaged() || state.TUN || state.NoProxy {
		return
	}
	var snap core.ProxySnapshot
	if len(state.ProxySnap) > 0 && json.Unmarshal(state.ProxySnap, &snap) == nil {
		err := core.UnsetSystemProxy(&snap)
		if err == nil {
			return
		}
		if proxyHelperAllowed() && core.RestoreSystemProxyElevated(&snap) == nil {
			return
		}
		fmt.Fprintln(os.Stderr, errPal.warn("restore system proxy: "+err.Error()))
	} else if core.SystemProxyEnabledAt(state.MixedPort) {
		// No snapshot: the proxy is ours, so switch it off rather than leave the
		// host pointed at a dead port.
		off := &core.ProxySnapshot{}
		if err := core.UnsetSystemProxy(off); err != nil {
			if proxyHelperAllowed() {
				_ = core.RestoreSystemProxyElevated(off)
			}
			fmt.Fprintln(os.Stderr, errPal.warn("clear system proxy: "+err.Error()))
		}
	}
	if core.SystemProxyEnabledAt(state.MixedPort) {
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf(
			"系统代理仍指向 127.0.0.1:%d，请手动关闭系统代理，或以管理员身份运行本程序后断开", state.MixedPort)))
	}
}

// restoreHostDNS puts the resolver back where it was before the session. TUN
// mode pointed it at the core's own listener; with the core gone that address
// answers nothing, so leaving it behind takes the whole machine offline —
// browsers fail every lookup while the network itself looks fine.
func restoreHostDNS(state clientState) {
	if !state.TUN || state.DNSService == "" {
		return
	}
	if !core.DNSPointsAtLocal(state.DNSService) {
		// Someone (or an earlier restore) already moved it; do not clobber
		// whatever is there now.
		return
	}
	var err error
	if len(state.DNSSnap) > 0 {
		err = core.SetSystemDNS(state.DNSService, state.DNSSnap)
	} else {
		err = core.RestoreSystemDNS(state.DNSService)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, errPal.warn("恢复系统 DNS 失败: "+err.Error()))
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf(
			"系统 DNS 仍指向 %s，请手动改回自动（网络设置 → %s → DNS）", core.LocalDNSAddr, state.DNSService)))
	}
}

// disconnect stops the core and restores the system proxy.
func runDisconnectCmd(ctx context.Context, opts options) error {
	state, err := loadState()
	if err != nil {
		return err
	}
	cDir, err := coreDir()
	if err != nil {
		return err
	}
	bin := core.CoreInDir(cDir)
	if opts.corePath != "" {
		bin = opts.corePath
	}
	c, err := core.New(core.Config{
		BinaryPath: bin,
		WorkDir:    cDir,
		MixedPort:  state.MixedPort,
		APIPort:    state.APIPort,
		TUN:        state.TUN,
	})
	if err != nil {
		return err
	}
	// The host proxy goes first. It is a local registry write, and leaving it
	// pointing at a mixed port whose core is about to die is the failure users
	// actually feel — every page times out until they find the Windows proxy
	// settings. Restoring before the process kills means a wedged kill (or the
	// caller's timeout) cannot strand it.
	restoreHostProxy(state)
	// Then the resolver. TUN mode pointed it at the core's listener; once that
	// process dies 127.0.0.1:53 answers nothing and the machine loses DNS
	// entirely. Put it back before the kill for the same reason as the proxy.
	restoreHostDNS(state)

	if state.CorePID > 0 {
		// The core was started by an earlier connect (CLI: a different process,
		// GUI: a different Core instance), so only the recorded pid can reach
		// it. The image path is verified before the kill: a reused pid must
		// never take an unrelated process down with it.
		if err := core.KillByPID(state.CorePID, bin); err != nil {
			fmt.Fprintln(os.Stderr, errPal.warn(err.Error()))
		}
	} else if err := c.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, errPal.warn("stop core: "+err.Error()))
	}
	// The core is gone; sweep what it owned. Scoped by state.TUN on purpose:
	// ace0 is a fixed name, so an unconditional sweep here would let a
	// proxy-only session (a debug connect on another port, an OpenVPN test run)
	// delete the device belonging to the live service. That is not theoretical
	// - it happened on 2026-11-19 and left the LAN on the direct path while the
	// plugin still reported "connected".
	if state.TUN {
		teardownTunDevice()
	}
	// A cancelled connect starts a core and only writes it to state when the
	// session succeeds, so clicking 断开 mid-connect finds CorePID == 0 and the
	// kill above has nothing to do. Free the session's own ports instead of
	// sweeping every process named like the core: only a listener on the ports
	// this session was going to use can be the leftover of that attempt, and a
	// mihomo the user runs elsewhere must not be collateral damage.
	if state.CorePID <= 0 {
		for _, p := range []int{state.MixedPort, state.APIPort} {
			for _, who := range core.KillPortHolders(p) {
				fmt.Fprintln(os.Stderr, errPal.ok(fmt.Sprintf("reaped leftover %s on port %d", who, p)))
			}
		}
	}
	// Stop the external Psiphon process before restoring the host proxy, so no
	// traffic is left pointing at a dead localhost SOCKS listener.
	if state.PsiphonMode && state.PsiphonPID > 0 {
		if pexe, perr := resolvePsiphonExe(opts, cDir); perr == nil {
			if kerr := core.KillByPID(state.PsiphonPID, pexe); kerr != nil {
				fmt.Fprintln(os.Stderr, errPal.warn("stop psiphon: "+kerr.Error()))
			}
		} else {
			fmt.Fprintln(os.Stderr, errPal.warn("psiphon exe not found: "+perr.Error()))
		}
	}
	// Commit the disconnect against the latest on-disk state: the kill/restore
	// above is slow, and another bridge could have written a newer session.
	_ = mutateState(func(cur *clientState) error {
		cur.Connected = false
		// Zero the recorded pid so a later connect does not "kill" it again
		// (KillByPID treats an already-dead pid as success).
		cur.CorePID = 0
		cur.PsiphonMode = false
		cur.PsiphonPID = 0
		cur.PsiphonSocksPort = 0
		// Clear the OpenVPN exit too: otherwise a later health repair or
		// reconnect can resurrect a relay the user already disconnected.
		cur.OpenVPNMode = false
		cur.OpenVPNRegion = ""
		cur.OpenVPNNode = nil
		// The resolver is back to DHCP; keeping the takeover record would make
		// the next disconnect try to restore a service it no longer owns.
		cur.DNSService = ""
		cur.DNSSnap = nil
		return nil
	})
	fmt.Fprintln(os.Stderr, errPal.ok("disconnected"))
	return nil
}

// runStatusCmd reports the recorded connection plus whether it is actually
// carrying traffic right now. A recorded state alone is not evidence of
// anything: an endpoint torn down after connect leaves connected:true in the
// file while every page the user opens times out, which is exactly the report
// this command must never give.
func runStatusCmd(ctx context.Context, opts options) error {
	state, err := loadState()
	if err != nil {
		return err
	}
	// A session whose core process is gone is not a session. SIGKILL from
	// Activity Monitor, memory pressure, or a force quit leaves connected:true
	// on disk with nothing serving the tunnel; the UI then shows "connected"
	// for a connection that does not exist, and the resolver may still be
	// pointed at a listener that is no longer there — the machine has no DNS
	// while claiming to be online. Status is the only command that runs
	// against a session in that state, so it is where the lie gets corrected.
	if state.Connected && state.CorePID > 0 && !processAlive(state.CorePID) {
		restoreHostDNS(state)
		_ = mutateState(func(cur *clientState) error {
			cur.Connected = false
			cur.CorePID = 0
			cur.DNSService = ""
			cur.DNSSnap = nil
			return nil
		})
		state.Connected = false
		state.CorePID = 0
	}
	// A live run can report the current exit even if state was lost.
	if state.Connected && state.MixedPort > 0 {
		// A connected session must never be left unattended, and status is the
		// one command run against a session that may have gone wrong: if the
		// guard is gone (killed, crashed, its claim stale), a successor starts
		// here. No-op when the session already has an owner.
		ensureSessionGuard(state)
		if probe, perr := fetchExitProbe(ctx, state.MixedPort); perr == nil {
			state.ExitIP = probe.ExitIP
			if probe.Country != "" {
				state.Country = probe.Country
			}
			if probe.Colo != "" {
				state.Colo = probe.Colo
			}
		} else {
			// The file says connected and the data plane says nothing - say
			// both, and say it in the status line, not only afterwards.
			fmt.Fprintln(os.Stdout, "connected (tunnel up, INTERNET UNAVAILABLE)")
			fmt.Fprintf(os.Stdout, "  %-18s %v\n", "data-plane", perr)
			fmt.Fprintf(os.Stdout, "  %-18s %s\n", "hint", "端点可能已失效，运行 disconnect 后重新 connect 会自动换端点")
			rows := [][2]string{
				{"session", state.sessionLabel()},
				{"protocol", state.Proto},
				{"endpoint", state.Endpoint},
				{"relay", relayRow(state)},
				{"mixed port", strconv.Itoa(state.MixedPort)},
			}
			for _, r := range rows {
				if r[1] == "" || r[1] == "?" {
					continue
				}
				fmt.Fprintf(os.Stdout, "  %-18s %s\n", r[0], r[1])
			}
			return nil
		}
	}
	fmt.Fprintln(os.Stdout, state.statusLine())
	if state.Connected {
		rows := [][2]string{
			{"session", state.sessionLabel()},
			{"protocol", state.Proto},
			{"endpoint", state.Endpoint},
			{"relay", relayRow(state)},
			{"exit IP", state.ExitIP},
			{"country", state.Country},
			{"colo", state.Colo},
			{"node city", state.NodeCity},
			{"endpoint latency", latencyStr(time.Duration(state.LatencyMS) * time.Millisecond)},
			{"in-tunnel latency", latencyStr(time.Duration(state.TunLatMS) * time.Millisecond)},
			{"mixed port", strconv.Itoa(state.MixedPort)},
			{"tun", strconv.FormatBool(state.TUN)},
			{"started", state.StartedAt},
		}
		for _, r := range rows {
			if r[1] == "" || r[1] == "?" {
				continue
			}
			fmt.Fprintf(os.Stdout, "  %-18s %s\n", r[0], r[1])
		}
	}
	return nil
}

// runListCmd prints the cached scan results for the selected protocol.
func runListCmd(ctx context.Context, opts options) error {
	store, err := cache.Open(cache.Options{TTL: scanTTL})
	if err != nil {
		return err
	}
	key := scanCacheKey(opts.proto, opts.ipv6)
	raw, ok := store.Get(key)
	if !ok {
		fmt.Fprintf(os.Stdout, "no cached scan for proto=%s ipv6=%t\n", opts.proto, opts.ipv6)
		return nil
	}
	var cs cachedScan
	if err := json.Unmarshal(raw, &cs); err != nil {
		return fmt.Errorf("cache corrupt: %w", err)
	}
	fmt.Fprintf(os.Stdout, "cached scan: proto=%s ipv6=%t at=%s (%d endpoints)\n", cs.Proto, cs.IPv6, cs.At.Format(time.RFC3339), len(cs.Results))
	fmt.Fprintf(os.Stdout, "%-24s %-10s %-12s %-6s %-8s %-8s %-8s\n", "ENDPOINT", "COUNTRY", "COLO", "NODE", "EP-PING", "TUN-PING", "LOSS")
	for _, ce := range cs.Results {
		fmt.Fprintf(os.Stdout, "%-24s %-10s %-12s %-6s %-8s %-8s %.0f%%\n",
			ce.Endpoint, ce.Country, ce.Colo, ce.NodeCity,
			latencyStr(time.Duration(ce.EpPingMS)*time.Millisecond),
			latencyStr(time.Duration(ce.TunPingMS)*time.Millisecond),
			ce.Loss,
		)
	}
	return nil
}
