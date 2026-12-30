# 翻车认证档案（Postmortem）

> 记录每一次「升级后把人搞丢」的真实事故：症状、根因、证据、修复、防复发检查项。
> 用途有两个：一是以后排错直接对照，不用从零复现；二是每次发版前照着「防复发清单」过一遍，**绝不让 Ace 再提心吊胆一次**。

---

## PM-001 · v1.31.20：一连上就把管理会话掐断

- **日期**：2026-12-30
- **影响版本**：`v1.31.20`（修复于 `v1.31.21`）
- **症状**：引擎界面显示已连接，但 Ace 与助手的云端会话立刻断（`502 connect ECONNREFUSED 162.14.3.241:443`）；路由器 SSH、局域网 DNS、管理页全部正常，只有本机到云端 / GitHub 的 TCP 建立不起来。停掉 ACE 服务后立刻恢复。
- **严重度**：高 —— 直接造成「升级一次、丢一次助手」，不是单纯代理不通。

### 根因（两个独立 bug 叠加，都是 v1.31.20 自己埋的）

**A. TUN 抢路由早于隧道就绪（约 20 秒黑洞窗口）**

v1.31.20 新增 `-exclude-node DME` 让旧缓存端点全部作废，触发 14 个端点 + 1 秒隧道内耐久复检的全量重扫。mihomo 在 `04:44:46` 就装上 `ace0` 的 `auto-route`（`ip rule 9002` 把 LAN 全部公网流量劫进 TUN），但 WARP 隧道与上游 DNS 到 `04:45:01` 还没通。此时 `tun.route-exclude-address` 只排了私网，国内公网 IP 也进了 gVisor TUN；core.log 每秒刷 `wb.tencentbuddy.com:443 match GeoSite(cn) using DIRECT`，但直连出站根本建不起来。

**B. `fw_zone_add` 漏写 `lan→ace` forwarding**

v1.31.20 把 `uci set 'firewall.@forwarding[-1].src=lan'` 改成用 `uci add` 返回的 `cfgXXXXXX` 内部名去 `uci set "$fwd.src=lan"`。OpenWrt 匿名 section 这么写报 `Entry not found`，整条转发静默没写进去；且 `zone` 存在即 `return 0`，永远不补回。结果 LAN 经 TUN 的境外 TCP 被 fw4 默认 drop + 3ms TCP RST（GitHub 502 就是这么来的）。

### 被证伪的假设（别再走弯路）

| 假设 | 结论 |
|---|---|
| 硬件/软件 Flow Offloading 与 TUN 冲突 | **证伪**：受控实验临时关掉流卸载（1/1 → 0/0）后断连照样复现 |
| `geosite:cn` 漏收录 `tencentbuddy.com` | **证伪**：`geosite.dat` 确实收录，DNS 也正常走 `223.5.5.5` |
| DNS 污染 | **证伪**：断连窗口内 DNS 一直正常，且 `ip route get` 明确指向 `ace0` |

### 关键证据（以后对照着看）

```sh
# 1) 本机每秒监控：断连窗口内 DNS 与路由器 SSH 都正常，只有云端 TCP 断
12:41:43 router=OK cloud=000 dns=39.156.126.215 proxy162=FAIL
...
12:42:01 router=OK cloud=200 dns=... proxy162=OK   # 服务一停立刻恢复

# 2) 真机接管瞬间（决定性证据）
ip route get 162.14.3.241 from <LAN_IP> iif br-lan
  → via 198.18.0.2 dev ace0 table 2022   # 国内会话 IP 被黑洞
logread / core.log
  → match GeoSite(cn) using DIRECT 但 dial WARP context canceled / dns resolve failed

# 3) 境外 TCP 3ms 被拒（不是超时）
curl --noproxy '*' --resolve github.com:443:<ip> -v https://github.com
  → Connection refused in 3ms
nft list chain inet fw4 forward_lan   # 缺 jump accept_to_ace
uci show firewall | grep "dest='ace'" # 空
```

**判读口诀**：`3ms Connection refused` = 本地 nft RST，不是远端超时；`DNS 正常 + SSH 正常 + 只有特定 TCP 断` = 路由/防火墙接管问题，别查 DNS；`ip route get` 是唯一能一锤定音的命令。

### 修复（`v1.31.21`）

1. `engine/geoip.go`：复用本地 `geoip.metadb` 的 MMDB reader 遍历 IPv4 搜索树，提取 **4771 条 CN 最小 CIDR 覆盖（实测 39ms）**；`engine/client.go` 在 bypass 模式注入 `tun.route-exclude-address`，`run.sh` 导出 `ACE_LAN_BYPASS=1`。国内公网与 LAN 流量在内核层直接走主表 WAN，根本不进 `ace0`。
2. `files/etc/init.d/ace`：`fw_zone_add` 改回 `@forwarding[-1]` 索引写入，并**幂等检查** `lan→ace` 是否存在、缺失即补齐，回滚只删本次新增项。
3. 新增单测 `TestSortCIDRStrings`、`TestCNCIDRsMissingDB`。

### 真机复验结果

- `EXCLUDE=4785 / TUN=1`
- `162.14.3.241` → `via 192.168.1.1 dev eth2.1`（直出）；`8.8.8.8` → `via 198.18.0.2 dev ace0 table 2022`（走隧道）
- 删除 `lan→ace` forwarding 后 restart 自动补回，`forward_lan` 出现 `jump accept_to_ace`
- 本机云端会话全程 0 断连，GitHub 200，连接稳定；用户原流卸载 `1/1` 与 crontab 已复原，测试保险与诊断日志全清

---

## 升级前防复发清单（每次发版必过）

发版或真机部署前**逐条实跑**，任何一条不通过就不发布：

```sh
# 1. 防火墙转发必须存在且幂等（防 PM-001-B）
uci show firewall | grep "dest='ace'"
nft list chain inet fw4 forward_lan | grep accept_to_ace

# 2. CN 段与管理会话 IP 必须直出，不能进 ace0（防 PM-001-A）
grep -c '^    - ' /etc/ace/core/config.yaml        # 应 ≈ 4785（4771 CN + 私网）
ip route get 162.14.3.241 from <LAN_IP> iif br-lan   # 必须走 eth2.1/主表，不是 ace0
ip route get 8.8.8.8 from <LAN_IP> iif br-lan       # 必须走 ace0 table 2022

# 3. 会话与出口连通（本机跑）
curl -s -o /dev/null -w '%{http_code}\n' https://wb.tencentbuddy.com   # 200
curl -s -o /dev/null -w '%{http_code}\n' https://github.com            # 200

# 4. 预检 / 保险 / 残留干净
cat /var/run/ace-preflight
crontab -l | grep selftest      # 应为空（正式版无测试保险）
```

**红线**：
- 动 `fw_zone_add` / `route-exclude-address` / 端点缓存失效逻辑后，**必须先架自动回退保险再启动**（240 秒定时 `stop` 的脚本式 cron，注意 cron 里 `%` 需转义，直接写脚本更稳），并同时跑每秒连通性监控。
- 排障别用 `pkill -f '/usr/bin/ace-engine'` —— 那条 pattern 会连带杀掉执行它的 SSH shell，把自己踢下线。
- 端点缓存大规模失效（换 `-exclude-node`、改扫描参数）会自动拉长全量重扫窗口，等价于一次接管风险，**按高危变更对待**。

---

## 模板（下次翻车照抄）

```
## PM-00X · v1.31.xx：一句话症状
- 日期 / 影响版本 / 修复版本 / 严重度
- 症状：谁断、什么断、什么没断
- 根因：A / B（标注是哪次提交埋的）
- 被证伪假设：表格
- 关键证据：命令 + 输出 + 判读口诀
- 修复：具体文件与机制
- 真机复验：可量化结果
```
