package main

import (
	"fmt"
	"time"
)

// 防御判定 seam —— 骨架归一前的安全网。
//
// connect.go 三套连接路径里散落着一批事故后加的判定：缓存全失败要不要重扫、
// 连接总预算到没到。这些判定本身是纯函数，但内联在 400 行的 connect 函数里，
// 没法单独回归。这里把它们抽成纯函数，connect.go 逐字替换为调用——逻辑不变，
// 只是让「失败就老实重扫」「到点即停」这类保底行为能被测试钉死。
//
// 骨架归一（D1）要动三套路径的控制流时，这些测试就是回归网：改完跑一遍，
// 保底行为若被改坏立刻红。

// shouldRescanAllFailed 判断「缓存端点全部失活」后是否要重新扫描。
//
// 三个条件缺一不可：
//   - pick 为空：用户没有固定端点。固定端点失败要如实报错，重扫毫无意义。
//   - scanNow 为假：当前不是重扫自己。否则重扫后再失败会无限递归。
//
// 三套路径（Inner / Psiphon / OpenVPN）原本各写一遍 `opts.pick == "" &&
// !opts.scanNow`，逐字等价收敛到这里。
func shouldRescanAllFailed(pick string, scanNow bool) bool {
	return pick == "" && !scanNow
}

// connectBudgetError 检查连接总预算是否已耗尽，耗尽则给出如实报错。
//
// 2026-11-19 晚高峰事故：WARP 整段不可用时，端点列表 × 每端点多轮验证会把
// UI 挂成无限转圈。到点即停，错误写明已试几个端点、耗时多久。
//
// 参数显式传入 now 和 start，测试才能用假时间验证边界，不必真等 6 分钟。
// budget <= 0 表示不设预算（防御性：调用方永远传 connectBudget 常量）。
func connectBudgetError(start, now time.Time, tried int, budget time.Duration) error {
	if budget <= 0 {
		return nil
	}
	if elapsed := now.Sub(start); elapsed > budget {
		return fmt.Errorf(
			"连接总超时：%.0f 分钟内已试 %d 个端点均未通过验证（链路持续不可用）",
			elapsed.Minutes(), tried)
	}
	return nil
}
