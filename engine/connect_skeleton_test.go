package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// captureStderr 捕获一次骨架调用写到 stderr 的文本。不并行运行：os.Stderr
// 是进程全局，测试默认串行。
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = old }()
	fn()
	_ = w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return string(out)
}

// emitStatusAndGuard 的三套调用点传了不同的 proxyWarn / tunWarn：Inner
// 传 true + (tunMode && GOOS != linux)，Psiphon/OpenVPN 传 false + tunMode。
// 这组测试把「差异留在调用方」这件事钉死——骨架归一时最容易犯的错就是
// 把 Inner 的代理拦截提示误传给另两套，或反过来漏掉。
func TestEmitStatusAndGuardProxyWarnGate(t *testing.T) {
	st := clientState{
		Connected: true,
		Proto:     "wg",
		Endpoint:  "1.2.3.4:51820",
		MixedPort: 7890,
		ProxyWarn: "AV blocked registry write",
	}
	o := options{mixedPort: 7890, noGuard: true}

	shown := captureStderr(t, func() { emitStatusAndGuard(st, o, true, false) })
	if !strings.Contains(shown, "系统代理设置被拦截") || !strings.Contains(shown, st.ProxyWarn) {
		t.Fatalf("proxyWarn=true 应打印拦截提示，got %q", shown)
	}
	if !strings.Contains(shown, "127.0.0.1:7890") {
		t.Fatalf("拦截提示应带 mixedPort，got %q", shown)
	}
	if !strings.Contains(shown, "connected") {
		t.Fatalf("状态行应先打印，got %q", shown)
	}

	hidden := captureStderr(t, func() { emitStatusAndGuard(st, o, false, false) })
	if strings.Contains(hidden, "系统代理设置被拦截") {
		t.Fatalf("proxyWarn=false 即使 state 带 ProxyWarn 也不应打印，got %q", hidden)
	}
	if !strings.Contains(hidden, "connected") {
		t.Fatalf("状态行仍应打印，got %q", hidden)
	}
}

func TestEmitStatusAndGuardTunWarnGate(t *testing.T) {
	st := clientState{Connected: true, Proto: "wg", Endpoint: "1.2.3.4:51820"}
	o := options{mixedPort: 7890, noGuard: true}

	shown := captureStderr(t, func() { emitStatusAndGuard(st, o, false, true) })
	if !strings.Contains(shown, "TUN mode requires running with administrator rights") {
		t.Fatalf("tunWarn=true 应打印 TUN 提示，got %q", shown)
	}
	hidden := captureStderr(t, func() { emitStatusAndGuard(st, o, false, false) })
	if strings.Contains(hidden, "TUN mode requires running with administrator rights") {
		t.Fatalf("tunWarn=false 不应打印 TUN 提示，got %q", hidden)
	}
}
