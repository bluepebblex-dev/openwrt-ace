# openwrt-ace 技术债台账

> 规则：每条带代码证据、后果、修复方向。修一条勾一条，注明提交号。
> 起因（2026-12-19）：Ace 提醒「这些都是以前的你写的，要负责任」——诊断出问题就认账、跟进、销账，不许当别人的烂摊子轻飘飘吐槽。

分级：**P0** 会炸 / **P1** 维护成本失控 / **P2** 架构错位 / **P3** 慢性风险。

**里程碑基线：`v1.24.0`** —— 从此处开始下一轮打磨。tag 说明记录了基线包含的内容；本台账里所有「待办」都是基线之后要销的账。上一基线 `v1.23.1`（提交 `0ea82a2`）。

---

## 范围边界（已判定，不再重复排查）

- **LuCI 不接 VPN Gate 节点级收藏/排序**（2026-12-19 取证结论）：控制器 `files/usr/lib/lua/luci/controller/ace.lua` 的 `api_vpn()` 只有 `refresh` / `status` 两个动作；视图只暴露「使用 OpenVPN 出口」「出口地区（国家级下拉）」「刷新节点」。引擎的 `vpn_favorite` 命令与 `vpn_nodes.sort` 参数只由 ACE-Mac 经 bridge 消费。这是 `ace.lua` 开头写明的刻意设计——「只做三件事：渲染页面、把 state.json 变成 JSON、转发 start/stop；真正的连接逻辑在引擎里，这里不复制任何一份」。路由器 UI 按国家级自动挑最快节点，不做逐节点选择。要补属于新增产品需求（需读 1MB 节点缓存 + 新 API + 整套节点列表 UI），不是 bug 修复，未立项不动。

---

## 待办

- [ ] **D1 · connect.go 三套连接路径重复**（P1）— **部分推进，未销账**
  - 证据：`runConnectInner` / `runConnectPsiphon` / `runConnectOpenVPN` 三套（TunNet 已移除）。阶段文案、端点重试、内核清理、验证逻辑各写各的。
  - 后果：改一处要同步三处，漏一处就是「某个出口模式特有的 bug」。
  - 方向（2026-12-19 骨架归一专轮修正）：**探测 → 起核 → 验数据面 → 接管已在 `startAndVerify`（301 行）归一，三套共用**；attempt 编排层（重试循环 + 失败分类）是语义差异，不是重复代码，不用策略对象注入硬合——Inner 单层 + 标 dead + 预算 + PortInUse 短路，Psiphon/OpenVPN 故意不标 dead，OpenVPN 还是双层（端点×中继）+ slowRelay 速度门 + 中继失败记忆。硬合只会把事故防御藏进回调里。继续归「逐字相同的骨架块」，差异显式留在调用方。
  - **已完成（第一批安全抽取）**：新增 `connect_common.go`，抽出 `applyDefaultPorts()`（端口默认值填充，6 行 ×3）和 `selectCandidateEndpoints()`（pick/Working/截断筛选，逐字重复 ×3）；重扫分支因各套入口不同留在调用方。配 9 项纯函数测试，全量回归通过。
  - **已完成（D2 测试网铺底）**：新增 `defense.go`，把防御判定抽成纯函数并逐字等价替换三套路径——`shouldRescanAllFailed()`（重扫判定 ×3）、`connectBudgetError()`（预算看门狗）；`lanplane.go` 的 `routerDeployedAt()` / `stopRouterServiceAt()` 可注入 seam。配 12 项测试钉死「固定端点不重扫 / 防递归 / 预算边界 / 失败即自我下线 / 端点标 dead 的链式 key」。
  - **已完成（骨架归一专轮）**：新增 `connect_skeleton.go`，抽出三套逐字相同的骨架块——`sweepStaleProcesses()`（清理残留内核 + 释放本会话端口，×3）、`persistStateChecked()`（状态落盘 + 告警，×3）、`emitStatusAndGuard()`（状态行 + 代理拦截提示 + TUN 提示 + 会话守护，×3）。差异（Inner 的 ProxyWarn/GOOS 判断，Psiphon/OpenVPN 不提示）由 `proxyWarn` / `tunWarn` 参数显式留在调用方。新增 2 项输出契约测试 + 突变验证（去掉 proxyWarn 闸门，测试立刻红）。`connect.go` 净减 37 行。
  - **已完成（编排层契约测试）**：新增 `engine/connect_contract_test.go`，用 `go/ast` 解析 connect.go（注释自动忽略），钉死三套决策差异——Inner 独享预算/标 dead/PortInUse/ctx/外层重选；Psiphon 零标 dead、零预算、零 ctx；OpenVPN 双层中继 + 中继失败记忆 + slowRelay 速度门但不标 dead。另钉死三套都走公共骨架。**突变验证**：在独立 worktree 重做「强制合并 Psiphon」实验——原先 190+ 行为测试全绿，这条契约测试立刻红（markEndpointDead / ErrPortInUse / Err 全部命中）。补上了行为测试抓不住跨出口漂移的盲区。
  - **剩余（不合并，有理由）**：重试循环本体与失败分类——语义差异（见上「方向」），属事故防御核心，保持三套各自实现。`startAndVerify` / `adoptTun` / `probeUnderlaySocks` 已是公共层,不动。
  - 判定：骨架层已归一到安全边界，本条**仍未完全销账**（编排层刻意保留三套），除非将来有实测证明三套行为完全一致，否则不再尝试合并循环。

- [x] **D2 · 事故驱动开发，教训靠注释传**（P1）— 已销账并扩网，见下「已销账」

- [ ] **D3 · 平台职责混在一起**（P2）
  - 证据：31 个 `//go:build windows`，`gui_native_windows.go` 2671 行；同一二进制同时是 OpenWrt 路由器服务、Windows GUI、macOS 壳的后端。
  - 后果：改网络逻辑要同时考虑三个前端，编译矩阵复杂。
  - 方向：把 GUI 拆成独立 cmd / 模块，engine 只留纯后端。**大重构，需评估兼容性。**

- [ ] **D4 · 配置双写**（P2）— **部分推进，未销账**（`e8ef8f6`）
  - 证据：`state.json` + `settings.json` 两份，write-rename + filelock + 两进程共享；注释自承「GUI 每 2 秒读一次」，截断写入曾让界面闪断连状态。
  - 后果：缓存一致性问题，只缓解未根治。
  - **已完成（双桥丢更新堵漏）**：`filelock` 只防截断不防丢更新——两个 bridge 各自 load 整份 settings.json 再全量写回，后写的会冲掉先写的字段。`mergeSettings()` 改为在同一把锁内 load→按 key overlay→normalize→原子写，`settings_set` 切到补丁语义；全字段 payload 仍逐字节等价于旧行为。3 项测试 + 突变验证。`e8ef8f6`。
  - **剩余（未销账）**：`state.json` / `settings.json` 仍是两个独立文件、无事务；GUI 侧 `u.mutateSettings` 仍是改内存快照再全量写，跨进程竞态只在 bridge 入口堵住。统一单一真相源 + 事件通知仍是方向，属架构级改动，需单独立项评估；保留 write-rename 和 filelock 的教训。

- [ ] **D5 · 状态机补丁堆**（P3）
  - 证据：6 分钟连接总预算 + health 看门狗 + owner lock + 三层安全网 + LAN 失联自愈重启。每层都是事故后加的。
  - 后果：互相耦合，改一处可能破坏另一处的安全网。
  - 方向：**不动现有逻辑**。只在补全测试（D2）后再考虑收敛，宁可留着补丁也不要在没测试时重构。

- [ ] **D6 · 明文 HTTP 外联**（P3，部分豁免）
  - 证据：`vpngate.go:ipAPIEndpoint` = `http://ip-api.com/batch`；`gui_native_windows.go` 的 `http://ip-api.com/json`。
  - 豁免理由：ip-api.com 免费版没有 HTTPS；注释明说这是「CF TLS 不可达时的兜底」，且用于 IP / 地区归类，不传凭证。**不改**，除非换付费服务或自建端点。
  - 方向：如要消除，换成可配的 HTTPS 端点，保留 HTTP 兜底作 last resort。

- [x] **D7 · 探活基准依赖外部**（P3）— 已销账，见下「已销账」

- [ ] **D8 · 晚高峰带宽聚合（真负载均衡，非 url-test 选优）**（P1，2026-12-30 Ace 定调）
  - **目标**：Ace 原话「我做负载均衡的目的是 1+1>2」「痛点是晚高峰网速波动极大，有可能到只有几十 K」。要的是**多条线路带宽叠加**，突破单条 WARP 线路晚高峰塌到几十 K 的天花板；不是从 N 条里挑最快的一条。
  - **纠偏**：此前把「组模式」做成了 mihomo `url-test` + `dialer-proxy` 指向单个最优节点（`⚡ 自动选择`），实测 `URLTest alive=True now=AmneziaWG-17 members=106`，本质是**自动选优 + 故障转移**，吞吐上限仍等于单条线路。TunNet 订阅里也没有 `load-balance` 组。这个实现**不算达成目标**，不能再拿它当「负载均衡已生效」汇报。
  - **可行方向（待实测选型，不为凑功能上）**：
    1. mihomo 原生 `type: load-balance`（`strategy: round-robin` / `consistent-hashing`）作 `dialer-proxy` 上游。注意：**连接级分流**，单条 TCP 仍只走一条线，大文件/单连接提速有限，但多连接并发能聚合；且需确认 mihomo 对 `wireguard`/`amnezia-wg`/`masque` 作 dialer-proxy 链的支持。
    2. 多拨/多 WARP 账号 + 策略路由按连接哈希分流，路由器侧多出口聚合（不依赖订阅组）。
    3. 单连接内聚合需真 Multipath（MPTCP / ML-VPN 类），mihomo 无此能力，成本最高，先排除。
  - **验收口径**：必须在 1 网段干净环境、晚高峰或可复现限速下，用**多连接并发下载**（如 aria2 / 多线程测速）对比「单节点」与「聚合组」的总吞吐；只有聚合总吞吐明显高于最快单节点，才算 1+1>2。单连接测速不作为验收依据。
  - **2026-12-30 深夜真 mihomo 实测（本地 v1.19.32，真订阅 151 节点 / 106 成员组）**：
    - `load-balance`（`strategy: round-robin`）配置 `-t` 通过，确实把 8 条连接轮询分散到 6 个不同 `AmneziaWG-*`；但**不跳过无延迟成员**，全部撞上当时不通的 WireGuard，TLS 全失败（0/8）。同一时刻 `url-test` 选中的 `MASQUE_H2-7` 8/8 成功（16MB/28.6s ≈ 546 KB/s）。
    - 只放「有延迟样本的 28 个 MASQUE」重测：7/8 在 10–13s 内各完成 2MB（≈160 KB/s/连接，聚合约 1.1 MB/s，**接近 url-test 的两倍**），1 条超时；下一轮晚高峰波动加剧后两组一起塌（6/6 TLS 失败，路由器自身 WARP 出口也 502），证明**单靠分组策略救不了出口整体塌方**，且 round-robin 会把新连接喂给刚变坏的线路。
    - 订阅里 64 个 `AmneziaWG-*` 共用同一 `private-key` / `public-key` / `ip: 172.16.0.2`，只是端口不同：属同一 WARP 设备的多端点，**不能当成 64 条独立线路做带宽叠加**。
    - **结论（选型）**：真 1+1>2 的必要条件是「多个独立身份/独立出口的线路 + 按实时健康度动态选成员」。mihomo 原生 `load-balance` 只做连接级轮询、无延迟感知；直接套在 WARP 单设备多端点上不但不提速，反而在波动时把流量分给坏线。**下一步方向**：按 `/proxies` 延迟样本动态生成/刷新成员白名单（只保留 alive MASQUE/WG），或对真多身份出口用一致性哈希分流；单连接内聚合（MPTCP）mihomo 不支持，排除。
    - **2026-12-31 节点数与内存预算实测（详见 `docs/LOAD_BALANCE.md`）**：N=2/4/6/8/12 两轮 8 并发×1MB 矩阵，**拐点 N=4**（两轮 8/8、1.44–1.58 MB/s）；N=6/12 反降。同窗口单节点 `url-test` 一次 0/8 塌方、一次 1486 KB/s 8/8 → 本订阅下 LB 主要收益是**抗单线塌方**，不是稳定带宽翻倍（64 个 AmneziaWG 共用同一 WARP 设备身份）。mihomo `load-balance` 不跳过无延迟成员，必须先按实时延迟筛 alive 成员、控在 **2–4 个**，健康检查 `interval: 150`；256MB 路由建议 2–4、512MB 建议 4（最多 6）。等 Ace 提供第二个独立机场链接后再验真带宽叠加。
    - **纪律**：桌面端 ACE-Mac 由 Ace 亲测成熟后再谈移植路由端；本条只做研究与本地验证，**不部署到路由器**。
    - **2026-12-31 勘误（Hana 质检；原文保留、结论降级；详见 `docs/LOAD_BALANCE_SAMPLING.md`）**：按 `private-key|public-key|ip` 哈希核验真订阅：**42 个 MASQUE 内部 distinct=1、64 个 AmneziaWG 内部 distinct=1，跨协议哈希不等（合计 2 个身份）**，即每类协议内部是同一身份多端点，端点差异在 server(6)/port(7)/sni(31)。故上文「N=4 拐点」「LB 主要收益是抗单线塌方」降级为**同身份多端点轮询的初步观察**，不能当独立线路选型依据；端点冗余假设仍可测，身份/配额层聚合假设无样本。直接反例：一周采样 10:39–12:09 白天连续 4 笔 LB 0/8 而 direct 8/8（round-robin 会喂坏端点）；另有 `alive=0` 却探针 8/8 的健康检查假阴性反例。长期采样已分 cohort A（旧 16 笔冻结，13/15 为 AWG、有效 MASQUE n=1）/ cohort B（仅 alive MASQUE、不静默补位、按 `evidence_class` 分层、记身份与端点哈希），`url-test` 列标注「对照组失效，待查」。真 1+1>2 的必要非充分条件是 Ace 再提供第二个独立身份订阅（还须出口/配额/服务端不共享、客户端 LB 真分流）。

---

## 已销账

- `e8ef8f6` — **D4 双桥 settings 丢更新堵漏**（P2 部分推进，非 D4 完全销账）：`settings_set` 从「整份覆盖」改为「按 key 合并」。新增 `mergeSettings()`，在同一把 filelock 内完成 load → overlay 显式 key → normalize → 原子写；`writeSettingsFile` / `writeSettingsUnlocked` 拆分避免 flock 不可重入。全字段 payload（所有现有客户端都发全字段）结果与 `saveSettings` 逐字节一致。3 项测试钉死：部分补丁保留未提及字段、全字段 payload 等价、非对象 payload 拒绝且文件不变；突变验证去掉 overlay 后测试立刻红。`go test ./...` / `go vet` / `go build` / `GOOS=windows` 交叉编译全绿。
- `2094bae` — **编排层契约测试**（P1，补测试盲区）：新增 `engine/connect_contract_test.go`，用 go/ast 解析三套路径的 AST（注释自动忽略），钉死失败分类差异与公共骨架调用。**突变验证**：独立 worktree 重做强制合并 Psiphon 实验，190+ 行为测试全绿而契约测试立刻红（3 项命中）。这是"行为测试抓不住跨出口漂移"这个盲区的直接补丁。
- `7b2b73f` — **D1 骨架归一专轮**（P1 部分推进）：新增 `engine/connect_skeleton.go`，抽出三套 connect 路径里逐字相同的骨架块——`sweepStaleProcesses()`（清理残留内核 + 释放会话端口，×3）、`persistStateChecked()`（状态落盘 + 告警，×3）、`emitStatusAndGuard()`（状态行 + 代理拦截提示 + TUN 提示 + 会话守护，×3）。Inner 的 ProxyWarn/GOOS 差异由 `proxyWarn` / `tunWarn` 参数显式留在调用方，Psiphon/OpenVPN 传 false，行为逐字不变。`connect.go` 净减 37 行。新增 2 项输出契约测试；突变测试去掉 proxyWarn 闸门测试立刻红、恢复全绿，网有效。**重试循环与失败分类刻意不合并**（语义差异，见 D1「方向」），编排层仍三套。
- `44a6bd7` — **D2 网第二批：事故相关纯函数补网**（P1，零生产代码改动）：新增 `engine/defense_pure_test.go`，给事故复盘里写了却零覆盖的纯判定补测试——`domesticDNS`/`foreignDNS`/`isDomesticResolver`（DNS 不抢53 事故的分流核心）、`parseEchoSeq`/`parseEchoSeqFor`（ICMP 数据面回包解析，含 v4/v6 族匹配）、`isV6Addr`、`pingSummary`/`lossFraction`。8 个测试函数含 20+ 子测试。做突变测试验证网有效：把 `domesticDNS` 判定注入一个字符的 bug，5 个用例立刻红，恢复后全绿。骨架归一仍未开始。
- `8410b29` — **D2 集成测试网铺底**（P1，为 D1 骨架归一准备安全网）：新增 `engine/defense.go`（`shouldRescanAllFailed()` / `connectBudgetError()` 纯函数）与 `defense_test.go`（12 项）；`lanplane.go` 加 `routerDeployedAt()` / `stopRouterServiceAt()` 可注入 seam。三套 connect 路径的重扫判定 ×3、预算判定 ×1 逐字等价替换为函数调用，行为不变。覆盖：固定端点不重扫 / 重扫防递归 / 预算边界 / 托管会话失败即 init.d stop 自我下线 / markEndpointDead 端点标 dead 的链式 key。骨架归一仍未开始，本条只铺网。
- `a542401` — **D1 第一批安全抽取**（P1 部分推进）：新增 `connect_common.go`，抽出 `applyDefaultPorts()` / `selectCandidateEndpoints()`，三套 connect 路径各替换两处；净减 53 行，9 项纯函数测试 + 全量回归通过。骨架归一未完成，台账待办里如实标注。
- `40bbae8` — **D7 探活基准依赖外部**（P3）：新增 `engine/probe.go` 统一基准 URL，支持 `ACE_PROBE_URLS`（逗号分隔，空白修剪，非法项丢弃，全非法/未设置回退历史默认值）。`lanPlaneProbe` 遍历多个基准，任一通即通过、全失败返回最后一个错误；明文基准 `probePlainURL()` 供 warmup / mihomo url-test / underlay 手写 SOCKS5 / Windows GUI 使用，默认行为与改造前完全一致。`TestProbe*` 6 项覆盖。
- `40bbae8` — **D2 事故教训靠注释传**（P1）：`lanplane_test.go` 补 3 组事故回归测试——① 基准单点故障不误杀好端点（httptest 模拟 500 + 204）；② `lanIPv4()` 优先 `ip` 命令的 br-lan 地址而非双 NAT 下的 WAN（fake `ip` 脚本）；③ `/var/run/ace-ready` 就绪标记晚到 / 超时 / ctx 取消三种结局。就绪判断拆出可注入路径的 `waitReadyFlag()`。
- `8f9ae64` — **Go 版本漂移**（P3）：`go.mod` 从 `go 1.26.3` 提到 `go 1.27`，与 CI 的 `go-version: "1.27"` 和本地工具链 `1.27.4` 对齐。
- `8f9ae64` — **镜像源硬编码**（P3）：`download.go` / `geodata.go` 的 `ghfast.top` / `ghproxy.net` 改为 `downloadMirrors()` 统一读取，支持 `ACE_MIRRORS` 环境变量覆盖（逗号分隔，空值禁用镜像、仅走官方源）。默认行为不变，已加 `TestDownloadMirrors`。
- `04b485f` 之前 — **TunNet 跨端分裂**（原 P0）：桌面端 `ACE-Mac` 与引擎 `openwrt-ace` 两侧的 TunNet 接入全部删除，两端零残留，`go vet` / `go build` / `go test ./...` 全过。
- `04b485f` 之前 — **本地无 remote**（原 P0）：已配 `origin` = `https://github.com/bluepebblex-dev/openwrt-ace.git`，`main` 跟踪 `origin/main`。

---

**powered by ACE ♥️ & Polaris** ✨
