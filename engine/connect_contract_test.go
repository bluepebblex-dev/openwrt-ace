package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// 编排层契约：三套 connect 路径的失败分类是语义差异，不是重复代码。
//
// 用 AST 而非文本匹配——注释会被 parser 自动忽略，所以 Psiphon/OpenVPN 里
// 那句 "Deliberately NOT markEndpointDead" 不会被误算成一次调用。
//
// 来源：一次强制合并实验。把 Psiphon 的失败分类真的换成 Inner 那套后，
// 编译通过、190+ 个行为测试全绿，但 markEndpointDead 会把健康的 WARP 端点
// 从缓存里标死（实测 working: true -> false）。行为测试抓不住跨出口漂移，
// 所以把差异钉死在 CI 里，谁动编排层就红。

func connectFuncBody(t *testing.T, name string) *ast.BlockStmt {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "connect.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn.Body
		}
	}
	t.Fatalf("connect.go 里找不到函数 %s", name)
	return nil
}

func nameCounts(body *ast.BlockStmt) map[string]int {
	counts := map[string]int{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			counts[x.Name]++
		case *ast.SelectorExpr:
			counts[x.Sel.Name]++
		}
		return true
	})
	return counts
}

func TestConnectFailureClassificationContracts(t *testing.T) {
	inner := nameCounts(connectFuncBody(t, "runConnectInner"))
	psiphon := nameCounts(connectFuncBody(t, "runConnectPsiphon"))
	openvpn := nameCounts(connectFuncBody(t, "runConnectOpenVPN"))

	// Inner：6 分钟预算 + 失败端点标 dead + PortInUse 短路 + ctx 取消即停。
	for _, name := range []string{"connectBudgetError", "markEndpointDead", "ErrPortInUse", "Err", "outerAutoPicked"} {
		if inner[name] == 0 {
			t.Errorf("Inner 缺少 %s —— 编排层语义被改动", name)
		}
	}

	// Psiphon：故意不标 dead / 不做预算 / 不查 ctx 或 PortInUse。
	// 隧道失败不证明底层端点死了，标 dead 会毒化缓存、影响后续所有会话。
	for _, name := range []string{"connectBudgetError", "markEndpointDead", "ErrPortInUse", "Err"} {
		if psiphon[name] != 0 {
			t.Errorf("Psiphon 不应出现 %s（got %d）—— 会把健康端点标死或改停止语义", name, psiphon[name])
		}
	}

	// OpenVPN：双层中继重试 + 中继失败记忆 + slowRelay 速度门 + PortInUse + ctx；
	// 但和 Psiphon 一样故意不标 dead（中继失败不说明底层端点死了）。
	for _, name := range []string{"markVPNGateFailed", "slowRelayError", "slowRejects", "rememberLastGoodVPNGate", "relays", "ErrPortInUse", "Err"} {
		if openvpn[name] == 0 {
			t.Errorf("OpenVPN 缺少 %s —— 双层重试/速度门语义被改动", name)
		}
	}
	if openvpn["markEndpointDead"] != 0 {
		t.Errorf("OpenVPN 不应调用 markEndpointDead（got %d）", openvpn["markEndpointDead"])
	}
}

// 上一轮骨架归一的成果也钉死：三套都必须走公共清理头/落盘/收尾。
func TestConnectSkeletonSharedByAllExits(t *testing.T) {
	for _, fn := range []string{"runConnectInner", "runConnectPsiphon", "runConnectOpenVPN"} {
		counts := nameCounts(connectFuncBody(t, fn))
		for _, shared := range []string{"sweepStaleProcesses", "persistStateChecked", "emitStatusAndGuard"} {
			if counts[shared] == 0 {
				t.Errorf("%s 未调用公共骨架 %s —— 骨架归一被破坏", fn, shared)
			}
		}
	}
}
