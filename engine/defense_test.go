package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bluepebblex-dev/openwrt-ace/engine/internal/cache"
)

// ===== 决策层：骨架归一前必须钉死的防御判定 =====

// 缓存全失败重扫的判定：只有「未固定端点 && 非重扫本身」才重扫。
// 固定端点失败必须如实报错（重扫无意义），重扫自己失败必须停下（否则无限递归）——
// 这两条是骨架归一时最容易改坏的分支。
func TestShouldRescanAllFailed(t *testing.T) {
	cases := []struct {
		name    string
		pick    string
		scanNow bool
		want    bool
	}{
		{"未固定+非重扫 → 重扫", "", false, true},
		{"固定端点 → 不重扫", "a:1", false, false},
		{"已是重扫 → 不重扫(防递归)", "", true, false},
		{"固定+重扫 → 不重扫", "a:1", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := shouldRescanAllFailed(c.pick, c.scanNow); got != c.want {
				t.Fatalf("shouldRescanAllFailed(%q,%v)=%v, want %v", c.pick, c.scanNow, got, c.want)
			}
		})
	}
}

// 预算看门狗边界：2026-11-19 晚高峰事故的直接产物。
// 到点即停、错误写明耗时与已试端点数；未到点不误伤；budget<=0 视为不设限。
func TestConnectBudgetError(t *testing.T) {
	start := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)
	budget := 6 * time.Minute

	// 未到点：5 分 59 秒，必须放行。
	if err := connectBudgetError(start, start.Add(5*time.Minute+59*time.Second), 7, budget); err != nil {
		t.Fatalf("预算未到点不应报错, got %v", err)
	}

	// 恰好到点：等于预算不算超（原逻辑用 > 不是 >=），保持逐字等价。
	if err := connectBudgetError(start, start.Add(budget), 8, budget); err != nil {
		t.Fatalf("恰好等于预算不应报错(与原 > 判定一致), got %v", err)
	}

	// 超一点：6 分 1 秒，必须停，且错误写明已试端点数。
	err := connectBudgetError(start, start.Add(budget+time.Second), 9, budget)
	if err == nil {
		t.Fatal("超出预算必须报错")
	}
	if !strings.Contains(err.Error(), "6 分钟") || !strings.Contains(err.Error(), "9 个端点") {
		t.Fatalf("错误须写明耗时与已试端点数, got %q", err.Error())
	}

	// budget<=0 不设限（防御性）。
	if err := connectBudgetError(start, start.Add(24*time.Hour), 99, 0); err != nil {
		t.Fatalf("budget<=0 应视为不设限, got %v", err)
	}
}

// ===== 系统层：fake 命令 / env，不改生产逻辑 =====

// serviceManaged 判定：只有 init.d 注入 ACE_LAN_BYPASS=1 才是托管会话。
// 普通 CLI 会话不该干等 /var/run/ace-ready 标记——误判会让每次连接都多等超时。
func TestServiceManagedEnvGate(t *testing.T) {
	t.Setenv("ACE_LAN_BYPASS", "1")
	if !serviceManaged() {
		t.Fatal("ACE_LAN_BYPASS=1 应判为托管会话")
	}
	for _, v := range []string{"", "0", "true", "yes"} {
		t.Setenv("ACE_LAN_BYPASS", v)
		if serviceManaged() {
			t.Fatalf("ACE_LAN_BYPASS=%q 不应判为托管会话", v)
		}
	}
}

// routerDeployedAt：只有 init.d 脚本存在才算跑在路由器上。
func TestRouterDeployedAt(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "ace-missing")
	if routerDeployedAt(missing) {
		t.Fatal("脚本不存在时应判未部署")
	}
	script := filepath.Join(dir, "ace")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !routerDeployedAt(script) {
		t.Fatal("脚本存在且可执行时应判已部署")
	}
}

// stopRouterServiceAt 的事故回归：托管会话失败时，ace 必须真的调
// `/etc/init.d/ace stop` 把自己下线（保底还原 LAN / 恢复 dnsmasq、清防火墙 zone）。
// 用 fake 脚本把 stop 调用落盘，验证「部署了就调、没部署就不调」两条分支。
func TestStopRouterServiceCallsFakeInitScript(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "stop-called")
	script := filepath.Join(dir, "ace")
	body := "#!/bin/sh\n[ \"$1\" = stop ] && printf 'stopped' > " + marker + "\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	var logged []string
	stopRouterServiceAt(script, func(s string) { logged = append(logged, s) })

	// 命令在 goroutine 里、带 500ms drain，轮询等标记落盘。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "stopped" {
		t.Fatalf("fake init.d 未收到 stop 调用: err=%v data=%q", err, data)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "保底生效") {
		t.Fatalf("应记录保底日志, got %v", logged)
	}
}

func TestStopRouterServiceSkipsWhenNotDeployed(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "stop-called")
	script := filepath.Join(dir, "ace-missing")
	// 即使脚本不存在，也不能panic、不能记录日志、不能写标记。
	called := false
	stopRouterServiceAt(script, func(string) { called = true })
	time.Sleep(100 * time.Millisecond)
	if called {
		t.Fatal("未部署时不应记录保底日志")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("未部署时不应产生 stop 标记")
	}
}

// seedDeadMarkCache 往指定 key 写一条含 working 端点的扫描缓存。
func seedDeadMarkCache(t *testing.T, key string, results []cachedEndpoint) {
	t.Helper()
	store, err := cache.Open(cache.Options{TTL: scanTTL})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cachedScan{Proto: protoWG, At: time.Now(), Results: results})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(key, raw); err != nil {
		t.Fatal(err)
	}
}

func readDeadMarkCache(t *testing.T, key string) cachedScan {
	t.Helper()
	store, err := cache.Open(cache.Options{TTL: scanTTL})
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := store.Get(key)
	if !ok {
		t.Fatalf("key %q 不存在", key)
	}
	var cs cachedScan
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

// markEndpointDead 把这次失败的端点标 dead，避免重扫把它当 working 又捡回来。
// 踩过的坑：链式连接必须标在 chain 自己的缓存（wwarp），不是外层载体的普通
// 缓存——标错地方，下次连接照样从普通缓存拿到已死端点。这个测试钉死这一点。
func TestMarkEndpointDeadPlainCache(t *testing.T) {
	withCacheHome(t)
	key := scanCacheKey(protoWG, false)
	seedDeadMarkCache(t, key, []cachedEndpoint{
		mkCE("good:1", true), mkCE("bad:2", true),
	})

	markEndpointDead(options{proto: protoWG}, mkCE("bad:2", true))

	cs := readDeadMarkCache(t, key)
	if cs.Results[0].Working != true || cs.Results[1].Working != false {
		t.Fatalf("只应把 bad:2 标 dead, got %+v", cs.Results)
	}
}

func TestMarkEndpointDeadUsesChainCacheKey(t *testing.T) {
	withCacheHome(t)
	// 链式 opts：through 非空 → scanKeyFor 返回 wwarp。
	chainOpts := options{proto: protoWG, through: "outer:443"}
	chainKey := scanCacheKey(scanKeyFor(chainOpts), chainOpts.ipv6)
	if chainKey != scanCacheKey(protoWWarp, false) {
		t.Fatalf("链式 key 应为 wwarp, got %q", chainKey)
	}
	seedDeadMarkCache(t, chainKey, []cachedEndpoint{mkCE("bad:2", true)})
	// 普通缓存里放同名端点，若标错 key 这里会被误改。
	plainKey := scanCacheKey(protoWG, false)
	seedDeadMarkCache(t, plainKey, []cachedEndpoint{mkCE("bad:2", true)})

	markEndpointDead(chainOpts, mkCE("bad:2", true))

	if cs := readDeadMarkCache(t, chainKey); cs.Results[0].Working {
		t.Fatal("链式缓存里的端点应被标 dead")
	}
	if cs := readDeadMarkCache(t, plainKey); !cs.Results[0].Working {
		t.Fatal("普通缓存不应被链式连接误改")
	}
}

// markEndpointDead 对已 dead 的端点、不存在的端点必须幂等，不产生无谓写入。
func TestMarkEndpointDeadIdempotent(t *testing.T) {
	withCacheHome(t)
	key := scanCacheKey(protoWG, false)
	seedDeadMarkCache(t, key, []cachedEndpoint{mkCE("bad:2", false)})

	markEndpointDead(options{proto: protoWG}, mkCE("bad:2", true))
	markEndpointDead(options{proto: protoWG}, mkCE("ghost:9", true))

	cs := readDeadMarkCache(t, key)
	if len(cs.Results) != 1 || cs.Results[0].Working {
		t.Fatalf("已 dead 端点应保持 dead, 不应新增条目, got %+v", cs.Results)
	}
}
