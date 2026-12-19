# openwrt-ace 技术债台账

> 规则：每条带代码证据、后果、修复方向。修一条勾一条，注明提交号。
> 起因（2026-12-19）：Ace 提醒「这些都是以前的你写的，要负责任」——诊断出问题就认账、跟进、销账，不许当别人的烂摊子轻飘飘吐槽。

分级：**P0** 会炸 / **P1** 维护成本失控 / **P2** 架构错位 / **P3** 慢性风险。

**里程碑基线：`v1.23.1`（提交 `0ea82a2`）** —— 从此处开始下一轮打磨。tag 说明记录了基线包含的内容；本台账里所有「待办」都是基线之后要销的账。

---

## 待办

- [ ] **D1 · connect.go 四套连接路径重复**（P1）
  - 证据：`engine/connect.go` 2323 行，`runConnectInner` / `runConnectPsiphon` / `runConnectOpenVPN` / `runConnectTunnet` 四套。阶段文案、端点重试、内核清理、验证逻辑各写各的。
  - 后果：改一处要同步四处，漏一处就是「某个出口模式特有的 bug」。TunNet 已移除，实际剩三套，重复仍在。
  - 方向：抽出「探测 → 起核 → 验数据面 → 接管」的公共骨架，出口差异用策略对象注入。**大工程，单独排期，不跟小改动混做。**

- [ ] **D2 · 事故驱动开发，教训靠注释传**（P1）
  - 证据：58 处「事故 / 踩坑 / 曾经」注释；2026-11-19 单日 16 次提交。典型：`lanplane.go` 给探测包绑 LAN IP 想模拟客户端 → 包不匹配 auto-route → 从 WAN 明文出去访问 gstatic → 误杀好端点 → connect 无限循环。
  - 后果：真机防火墙 / 路由层的行为测试覆盖不到，同一个坑可能再踩。
  - 方向：给关键事故场景补集成测试（哪怕用 fake 命令模拟 `ip` / `nft`）；README 事故复盘保持更新。

- [ ] **D3 · 平台职责混在一起**（P2）
  - 证据：31 个 `//go:build windows`，`gui_native_windows.go` 2671 行；同一二进制同时是 OpenWrt 路由器服务、Windows GUI、macOS 壳的后端。
  - 后果：改网络逻辑要同时考虑三个前端，编译矩阵复杂。
  - 方向：把 GUI 拆成独立 cmd / 模块，engine 只留纯后端。**大重构，需评估兼容性。**

- [ ] **D4 · 配置双写**（P2）
  - 证据：`state.json` + `settings.json` 两份，write-rename + filelock + 两进程共享；注释自承「GUI 每 2 秒读一次」，截断写入曾让界面闪断连状态。
  - 后果：缓存一致性问题，只缓解未根治。
  - 方向：统一为单一真相源 + 事件通知；保留 write-rename 和 filelock 的教训。

- [ ] **D5 · 状态机补丁堆**（P3）
  - 证据：6 分钟连接总预算 + health 看门狗 + owner lock + 三层安全网 + LAN 失联自愈重启。每层都是事故后加的。
  - 后果：互相耦合，改一处可能破坏另一处的安全网。
  - 方向：**不动现有逻辑**。只在补全测试（D2）后再考虑收敛，宁可留着补丁也不要在没测试时重构。

- [ ] **D6 · 明文 HTTP 外联**（P3，部分豁免）
  - 证据：`vpngate.go:ipAPIEndpoint` = `http://ip-api.com/batch`；`gui_native_windows.go` 的 `http://ip-api.com/json`。
  - 豁免理由：ip-api.com 免费版没有 HTTPS；注释明说这是「CF TLS 不可达时的兜底」，且用于 IP / 地区归类，不传凭证。**不改**，除非换付费服务或自建端点。
  - 方向：如要消除，换成可配的 HTTPS 端点，保留 HTTP 兜底作 last resort。

- [ ] **D7 · 探活基准依赖外部**（P3）
  - 证据：`http://www.gstatic.com/generate_204` 作为连通性 / 出口验证基准；代理规则把它送出国。
  - 后果：该端点不可达时误判。
  - 方向：允许配置多个基准 URL，任一通即可。

---

## 已销账

- `8f9ae64` — **Go 版本漂移**（P3）：`go.mod` 从 `go 1.26.3` 提到 `go 1.27`，与 CI 的 `go-version: "1.27"` 和本地工具链 `1.27.4` 对齐。
- `8f9ae64` — **镜像源硬编码**（P3）：`download.go` / `geodata.go` 的 `ghfast.top` / `ghproxy.net` 改为 `downloadMirrors()` 统一读取，支持 `ACE_MIRRORS` 环境变量覆盖（逗号分隔，空值禁用镜像、仅走官方源）。默认行为不变，已加 `TestDownloadMirrors`。
- `04b485f` 之前 — **TunNet 跨端分裂**（原 P0）：桌面端 `ACE-Mac` 与引擎 `openwrt-ace` 两侧的 TunNet 接入全部删除，两端零残留，`go vet` / `go build` / `go test ./...` 全过。
- `04b485f` 之前 — **本地无 remote**（原 P0）：已配 `origin` = `https://github.com/bluepebblex-dev/openwrt-ace.git`，`main` 跟踪 `origin/main`。

---

**powered by ACE ♥️ & Polaris** ✨
