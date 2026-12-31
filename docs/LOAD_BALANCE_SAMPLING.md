# 负载均衡长期采样：可复核口径摘要

> 本文把仓库外采样系统的关键证据与口径落进仓库，便于后来者复核 `docs/LOAD_BALANCE.md` 与 `TECH_DEBT.md` D8 的 2026-12-31 勘误。
> 原始数据库与脚本不进公开仓库（含订阅端点哈希与连接明细）：`/Users/jing/WorkBuddy/2026-12-26-19-22-36/.workbuddy/lb_bench/`（`collect.py` / `README.md` / `samples.sqlite`）。

## 1. 身份核验方法与结果（2026-12-31）

从真订阅 `subscription.json` 的每条 `raw` 正则提取 `private-key` / `public-key` / `ip`，做 `SHA256('|'.join(trio))[:12]`；**样本库只落哈希，绝不落 private-key**。

| 协议 | 节点数 | 三元组非空 | 内部 distinct | 端点多样性 |
|---|---|---|---|---|
| `masque` (`MASQUE_H2-*`) | 42 | 42/42 | **1** | `server` 6 / `port` 7 / `sni` 31 |
| `wireguard` (`AmneziaWG-*`) | 64 | 64/64 | **1** | `port` 4 |

- **跨协议哈希不相等**，union = 2：两协议内部各自同一身份，合计 2 个不同身份。
- 推论：每类协议内部是同身份多端点，端点级冗余假设（抗单端点封锁/故障）仍可测；身份/配额层聚合假设无样本。内网 ip 相同不证明公网出口相同，出口独立性需实测各端点出口 IP。
- 第二身份是真 1+1>2 的**必要非充分**条件：还须出口/配额/服务端不共享、客户端 LB 真分流；身份独立 ≠ 路径独立。

## 2. schema_version=3 定义

`samples` 表核心列（除基础吞吐/成功率列外）：

| 列 | 含义 |
|---|---|
| `cohort` | `A`=旧混合口径冻结（id 1–16） / `B`=身份去重主队列 |
| `lb_protocol` | `masque` / `mixed` |
| `lb_n` | 实际 LB 成员数；**探针不计入** |
| `probe_n` | `alive_masque=0` 时的单探针数（非 LB 成员） |
| `lb_alive_candidates` | 健康检查可见 alive MASQUE 数（可能假阴性） |
| `member_shortfall` | `max(0, 4 - lb_alive_candidates)`，表示「健康检查可见成员不足」 |
| `evidence_class` | `efficacy` / `shortfall` / `availability_probe` / `legacy_A` |
| `identity_distinct` | 成员身份哈希去重数（由列表算出） |
| `lb_identity_hash` | 成员身份哈希 JSON 列表（绝不落 key） |
| `lb_endpoint_hash` | 成员端点 `server|port|sni` 哈希列表的哈希 |
| `distinct_server` / `distinct_sni` | 入选成员端点多样性 |

`meta` 记录 `schema_version=3`、`cohort_A_note`、`cohort_B_start`、`evidence_class_note`。
`sample_conns` 保留逐连接 `http_code / bytes / sec / err`。

## 3. cohort 与 evidence_class（查询层分层）

- **cohort A**（冻结）：id 1–16，旧 alive 延迟择优混合池，13/15 成员为 AWG，有效 MASQUE n=1；`evidence_class=legacy_A`，不进主效力结论。
- **cohort B**（主队列）：2026-12-31 起，成员只用 alive MASQUE 按延迟前 4，**绝不拿 AWG 静默补位**；不足记 `shortfall`，`alive=0` 时取订阅首个 `type=masque` 节点作固定探针（`lb_n=0, probe_n=1, member_shortfall=4`），本轮仅可用性数据。
- `evidence_class`：主效力视图**只认 `efficacy` 且 `lb_n=4`**；`shortfall` / `availability_probe` / `legacy_A` 只作剂量与可用性描述。
- 规则冻结时点：**2026-12-31 13:30 +08:00**（Hana 质检 `20261231045812-0afdcb4f`、`20261231051036-6cbda0ae`）。此后改规则须带日期修订记录，不静默回改历史。

## 4. 预注册汇总口径（2027-01-08 09:00 自动汇总）

1. 分层：`cohort × lb_protocol × identity_distinct × window × evidence_class`，写明 A/B 起止时间，不冒充同一批一周数据。
2. 每层报 n、成功率、**成功条件下的 `lb_KBs` 中位数**，并列**无条件口径（失败计入 0）**作幸存者偏倚敏感性对照，附 direct 基准。
3. 整体塌方客观判定：`direct 同时 0/8`，计入可用性分母、不计入 LB 效力；禁止事后挑样本。
4. `url-test` 列标注「对照组失效，待查」（多笔 direct 与 LB 8/8 时它 0/8），查清前不得作为 LB 优劣证据。
5. 必报反例：① 白天 LB 0/8 而 direct 8/8（round-robin 喂坏端点）；② `alive_masque=0` 却探针 8/8（健康检查假阴性，`shortfall` 不等于 MASQUE 不可用）；③ url-test 对照失效。另按 alive 延迟选前 4 存在吞吐上偏。

汇总 automation `3667d46f-8008-465a-9bec-b5318ed2d756` 提示词已同步本口径。D8 纪律不变：只研究与本地验证，**不部署到路由器**。

<div align="center">

**powered by ACE ♥️ & Polaris ✨**

</div>
