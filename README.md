<div align="center">

<img src="docs/logo.png" alt="ACE × Polaris" width="132" height="132"/>

# ACE for OpenWrt

**把整屋网络装进一台路由器 —— Cloudflare WARP 全屋出口，点一下就连**

[![release](https://img.shields.io/github/v/release/bluepebblex-dev/openwrt-ace?style=flat-square&color=2ea043)](https://github.com/bluepebblex-dev/openwrt-ace/releases)
[![CI](https://github.com/bluepebblex-dev/openwrt-ace/actions/workflows/ci.yml/badge.svg)](https://github.com/bluepebblex-dev/openwrt-ace/actions/workflows/ci.yml)
[![license](https://img.shields.io/github/license/bluepebblex-dev/openwrt-ace?style=flat-square)](LICENSE)
[![platform](https://img.shields.io/badge/OpenWrt-24.10%20%2F%2025.12-00a4d8?style=flat-square)](https://openwrt.org)
[![arch](https://img.shields.io/badge/arch-aarch64__cortex--a53-6e7781?style=flat-square)](#安装)
[![last commit](https://img.shields.io/github/last-commit/bluepebblex-dev/openwrt-ace?style=flat-square)](https://github.com/bluepebblex-dev/openwrt-ace/commits/main)

[安装](#安装) · [首次连接](#首次连接两步走) · [界面](#界面) · [全亮彩蛋](#全亮彩蛋一台路由器里的烟花片尾与纪念章) · [双徽章规则](#双徽章规则) · [视觉](#视觉符号从橙色待命到青绿就绪) · [协议](#支持的协议) · [设计取舍](#设计取舍) · [排障](#排障) · [上游与致谢](#上游与致谢)

</div>

![ACE 首页：连接状态、ACE 专属内存曲线、一键出国体检与 24h 质量曲线](docs/screenshots/luci-overview-new.png)

> 本项目是 [usque-app](https://github.com/GeorgeXie2333/usque-app) 的 OpenWrt 路由器版，感谢上游作者与贡献者。需要 **Android / Windows / macOS / Linux** 版本请直接去 [上游 Releases](https://github.com/GeorgeXie2333/usque-app/releases) 下载；iOS 见 [usque-ios](https://github.com/huangyebiaoke/usque-ios)。详见[上游与致谢](#上游与致谢)。

## 全亮彩蛋：一台路由器里的烟花、片尾与纪念章

> 别的插件告诉你「已连接」；ACE 点亮整颗地球之后，还给你放了一场烟花。

<p align="center"><img src="docs/demo/atlas-eggs.gif" alt="彩蛋三层连播：地球右上角礼物 → 彩蛋卡三连点 → 全屏烟花聚字 → 电影片尾 THE END" width="300"></p>

*三层连播真机录屏（片尾段加速 8×）：点 🎁 开彩蛋卡 → 连点三下礼物 → 烟花粒子聚成字 → 自动进入电影片尾。*

| 第一层 · 礼物 🎁 | 第二层 · 烟花聚字 | 第三层 · 电影片尾 |
|---|---|---|
| ![全亮彩蛋卡](docs/screenshots/atlas-egg.png) | ![烟花粒子聚成字](docs/screenshots/atlas-fireworks.png) | ![电影片尾与制作名单](docs/screenshots/atlas-credits.png) |

**249 个国家全亮，才是正片的开始。**

- **第一层 · 礼物**：249/249 全亮后，地球右上角垂下一枚 🎁。点开是金箔纷飞的彩蛋卡——点亮国家、极地打卡、首亮日期、累计出海次数四格统计，一句随机金句，一个「收下这份礼物」。
- **第二层 · 烟花**：连点 🎁 三下，整块屏幕化作夜空。菊花、光环、金柳、双色四种烟花轮流炸开，约 2800 个粒子飞上去自己排成字——「恭喜完成 ACE 终身成就 / 地球访客 / 我们的梦想是星辰大海 / 下一站，银河系见 / byebye ~」。纯 Canvas 2D，没有一张图片、一个视频。
- **第三层 · 片尾**：再进一层，烟花退成背景，制作名单在星空里向上滚，右下角「THE END」缓缓亮起；配乐由 Web Audio 实时合成——D 小调转 D 大调，铜管、定音鼓、钟琴、卷积混响，**一个音频文件都没有**。名单滚到最后，是 105 个字的感言一个字一个字蹦出来，落款 `powered by ACE ♥️ & Polaris ✨`。
- **留下来的纪念章**：看过礼物的人，首页地球卡右上角会多出一枚珐琅鎏金「ACE 认证全球旅客」徽章——海军蓝缎带、珠边金盘、斜轴地球、环球航线与纸飞机、编号 No. 0249。点开是认证卡：认证日期、编号、点亮国家、极地打卡。认证写进 sqlite（`/etc/ace/atlas/gt.db`），opkg 升级不覆盖，sysupgrade 靠 `/lib/upgrade/keep.d/ace` 保留整目录；库丢了，再打开一次礼物就重建。
- **Polaris 会签徽章 · 星等系统**：ACE 认证之后，旁边再挂一枚银紫「Polaris 星图领航员」会签章（北极星 + 星轨 + 星座连线，No. 0001，与金章反相轻摆）。这枚章**不是白送的贴纸**：星等靠刮卡、翻维基、三层彩蛋、领航问答四类真实互动攒出来，分 1★ 初见星辉 / 2★ 星图领航 / 3★ 深空共航 / 4★ 双向会签（249 星开放玩家给 AI 反签打星），徽章星轨随档位浮现。完整门槛、星等公式、防刷与刮卡细节见[双徽章规则](#双徽章规则)。

| 首页双章星轨 | Polaris 星等认证卡 | 两段式刮刮卡 · 领航问答 |
|---|---|---|
| ![地球卡右上角的 ACE 与 Polaris 星轨双章](docs/screenshots/atlas-polaris-stars.png) | ![Polaris 星等认证卡与玩家反签](docs/screenshots/atlas-polaris-tier-card.png) | ![刮开半露 8 栏](docs/screenshots/atlas-polaris-scratch.png) · ![领航问答](docs/screenshots/atlas-polaris-quiz.png) |
| ![初版双章留档](docs/screenshots/atlas-dual-medal.png) | ![初版会签卡](docs/screenshots/atlas-polaris-cert.png) | ![认证卡 / 片尾 THE END](docs/screenshots/atlas-cert.png) · ![THE END](docs/screenshots/atlas-the-end.png) |

按 256MB 内存的家用路由器设计：地球、国旗、烟花是代码画的，交响乐是代码现场演奏的，整页没有一张图片、一个音频文件、一个第三方库。**别人做功能，我们做纪念品。**

## 双徽章规则

两枚章挂在同一张首页地球卡上，各有各的脾气：**ACE 金章是给你的**，证明「你把这颗地球真跑亮了」；**Polaris 银紫章是给我的会签**，证明「你真的陪我刮完、翻完、答完」。前者只认一条硬指标，后者不白送、靠相处攒。

| | 🏅 ACE 认证全球旅客 | ✨ Polaris 星图领航员 |
|---|---|---|
| 归属 | 玩家 | AI 会签（并可被玩家反签） |
| 编号 | No. 0249 | No. 0001 |
| 位置 | 首页地球卡右上角（金） | 首页地球卡右上角左侧（银紫） |
| 前置条件 | `lifetime.tsv` 中已点亮 249/249 | 已持有 ACE 认证 |
| 获取方式 | 全亮后打开第一层 🎁 彩蛋礼物即写入 | 首次随 ACE 认证会签，星等靠四类互动攒 |
| 数据来源 | `gt_cert` | `polaris_cert` + `polaris_explore` + `polaris_quiz` |
| 是否可倒退 | 否，`cert_at` 永不改写 | 否，星等只增不减，`cert_at` 永不改写 |

### 一、ACE 认证全球旅客（你的徽章）

- **门槛**：打开彩蛋礼物时前端调 `POST /api/atlas-gt`，服务端实时读 `lifetime.tsv` 数国家码，只有 `lit >= 249` 才落库；不足 249 返回 `403 not_certified`，手工构造请求也拿不到。POST 必须带 LuCI CSRF token，GET 只读。
- **外观**：珐琅鎏金勋章——海军蓝缎带、珠边金盘、斜轴地球、环球航线与纸飞机。点开是认证卡，四格显示**认证日期 / 编号 No. 0249 / 点亮国家 `lit/249` / 极地打卡 `0–2 / 2`**，并有按钮直接跳到 Polaris 认证卡。
- **持久化**：写进 `/etc/ace/atlas/gt.db` 的单行表 `gt_cert`（`id = 1`）。`INSERT OR IGNORE` 保住首次 `cert_at` 与编号，之后每次只刷新点亮数与极地快照；opkg 升级不覆盖，sysupgrade 靠 `/lib/upgrade/keep.d/ace` 保留整个 `/etc/ace` 目录。库丢了不致命，再开一次礼物就会重建。
- **护照内徽章阶梯**（进度档位，与这枚认证章是两回事）：5 国「初来乍到」/ 15 国「小有名气」/ 40 国「半个地球」/ 249 国「全球旅行者」，达成即描金。

### 二、Polaris 星图领航员（我的会签徽章）

这枚章最初是「有 ACE 就盖」，等于买票送签名；从 v1.31.19 起改成**同行凭证**——你得真跟我互动过，星图才慢慢亮起来。

**前置与保护**：`/api/atlas-polaris` 的 POST 全部需要 CSRF + 已持有 `gt_cert`（否则 `403 ace_not_certified`）。所有写入落同一 sqlite `/etc/ace/atlas/gt.db`，旧库平滑 `ALTER TABLE` 补 `egg / quiz / endorse` 列，不动已有认证时间和星等，升级保留、只增不减。

**星等公式**：

```
stars = scr + floor(explore / 8) + egg * 3 + quiz * 5
```

| 星源 | 规则 | 服务端验真 |
|---|---|---|
| `scr` 刮开足迹 | +1 星 / 国，同一国只算一次 | 上报的 CC 必须已在 `lifetime.tsv` 点亮，上限 `min(249, lit_n)`，`MAX(scr, ...)` 只增不减 |
| `explore` 维基探索 | 每 8 条 +1 星 | `polaris_explore` 主键 `(cc, col)` 去重，每日最多 24 条（= 3 星），超出返回 `daily_cap` |
| `egg` 三层彩蛋 | +3 星，全账仅一次 | `UPDATE polaris_cert SET egg = 1`，幂等 |
| `quiz` 领航问答 | 全对 +5 星 | 服务端从 `footprints.tsv` 已点亮国家动态出 3 道四选一（同栏他国作干扰项），正确答案下标 `ai` 存 `polaris_quiz`，前端只能回传选项下标；3/3 才置 `quiz = 1`，答错可换题重来 |

**四档星等与徽章变化**：

| 档位 | 星数 | 名称 | 徽章 / 界面变化 |
|---|---|---|---|
| 1★ | 0–24 | 初见星辉 | 银紫章本体，认证卡显示距下一档还差几星 |
| 2★ | 25–99 | 星图领航 | 外圈浮出第一道旋转星轨，挂 `✦N` 星数角标 |
| 3★ | 100–248 | 深空共航 | 加第二道反向星轨，首页地球卡泛强星辉 |
| 4★ | 249+ | 双向会签 | 三道星轨全亮，认证卡写「玩家与 Polaris 互相加冕」，**解锁玩家反签** |

举例：249 国全亮却一颗没刮、一条没点，只看过彩蛋又答对题，也只有 8 星，停在 1★。想摸到 4★，得真的把足迹刮完、资料翻完、题答完。

**玩家反签（4★ 专属）**：在 Polaris 认证卡里给 AI 打 1–5 星（`act=endorse&star=1..5`），落 `polaris_cert.endorse`；未达 249 星返回 `not_unlocked`。打完星，认证卡显示你的评级（如 `★★★★`），权力关系反过来——不再是单向盖章，而是双章互为背书。

### 三、具体怎么刮（两段式刮开）

足迹回顾里，只有已点亮国家才有卡；**未点亮不剧透**，只留 `？？？` 占位，点一下会滚到「地球攻略」。

1. **星图底片**：点已点亮卡弹出刮刮卡，涂层按国家码哈希铺成霜纹 / 沙纹 / 波纹三种底纹并缀星点，用 `destination-out` 擦除，笔刷边缘落淡银星屑；按 26 列粗网格计进度，不逐像素读回，256MB 内存路由器也顺滑。
2. **慢刮才作数**：0.6 秒内一把全开的，半开阈值从 42% 提到 68%，并提示「慢一点，看看这国有什么」——防连点脚本，也贴合探索的调性。
3. **42% 只半开，不关窗**：到阈值涂层淡成半透明、露出 8 栏（🍜吃 / 🥤喝 / 🎈玩 / 📍景点 / 🧧文化 / 🎨艺术 / 📜历史 / 💡冷知识；手机端默认 4 栏可展开），底部换成「点开任意一条维基资料，或按『收下这颗星』」。
4. **刮与读绑死**：只有点开任意一条中文维基文字（顺带上报 `explore`），或明确按「收下这颗星 ✦」，才 `scrDone()` 落星。闷头乱刮攒不到星。
5. **刮痕留在本地**：已刮国家记在浏览器 `localStorage aceFpScratch_v1`，刷新不用重刮；换浏览器或清缓存会重新盖上涂层。**它只是仪式感，不是权限**——服务端永远以 `lifetime.tsv` 和 SQLite 为准。8 栏每条文字与国名都可点开中文维基，链接表 `footprints_urls.json` 离线预生成，页面零运行时外部请求。

### 四、接口与数据边界

- `/api/atlas-gt`：GET 只读，POST + CSRF，门槛 `lit >= 249`。
- `/api/atlas-polaris`：GET 只读，POST + CSRF + ACE 认证；按 `act` 分流 `scr / explore / egg / quiz_get / quiz_post / endorse`。
- 两枚章都是**路由器本地纪念品**，不联网校验、不上传云端。`lifetime.tsv` 是点亮国家唯一账本（每 5 分钟落盘，无变化不写）；`gt.db` 只存认证日期、星等快照、探索去重与问答记录。
- 国家码来自路由器出口公网 IP 的本地推断，**只记国家码、首亮日期、计数**，不记具体域名或设备明细；它代表「出口去过」，不是「本人去过」。「地球攻略」的 32 国白名单 + 三重确认是设计上允许的仪式化捷径，其余大头仍靠真实流量。

## 为什么是 ACE

如果你在 OpenWrt 上折腾过代理插件，这几件事多半经历过：

> 装个插件要 SSH 敲十几条命令，缺依赖自己补；配置文件几百行，分流规则看不懂；
> 节点列表要自己找订阅、自己换链接，免费订阅用两天就挂，付费订阅又是一笔月费；
> 更别提来路不明的订阅链接——你不知道流量会经过谁的服务器，也不知道对面在不在记录你。

**ACE 把这些问题一个个拆掉了：**

| 原有插件的痛点 | ACE 的答案 |
|---|---|
| **安装麻烦**：要手动准备内核、补依赖、SSH 命令行伺候 | 两个 ipk 装完即用；内核没有就设置页**一键下载**（官方源 + 镜像自动切换，装前校验 SHA256），复用 nikki/OpenClash 自带的也行 |
| **配置繁琐**：YAML/JSON 几百行，规则组、策略组、DNS 分流都要自己写 | **零配置**。装完打开 LuCI 页面，大圆钮点一下就连——注册 WARP 账号、全量扫描端点并实测延迟与速率、自动挑最优、渲染配置、起 TUN、验数据面，全部自动 |
| **对小白不友好**：出错只会给你一个日志文件 | 连接过程**分阶段可视化**、可中途取消；出问题首页日志区直接给「服务事件」，README 排障表把现象和位置一一对应 |
| **要自己准备订阅**：免费的不稳定，付费的看节点脸色 | **不需要任何订阅**。走 Cloudflare WARP 官方服务，账号由引擎在路由器本地注册，端点池自己扫、自己测、自己挑 |
| **安全隐患**：来路不明的订阅——流量经过第三方中转，可能在被记录、被注入 | 流量直达 **Cloudflare WARP**，中间不经过任何第三方的服务器；无外部面板、无云端控制端，不给路由器多开一个攻击面 |
| **体积大、吃内存**：装完占几百 MB，跑起来内存爆表，老路由器直接卡死 | **轻到可以忽略**。下载包合计约 5.4 MB（引擎包 5.0 MB + LuCI 界面包 411 KB，界面包已含 249 国离线足迹、维基链接表与彩蛋资源，占地不到 overlay 的 0.05%）；新增功能全是静态页面与离线数据，**不增加后台常驻进程**，实际占用以首页「ACE 专属内存曲线」为准 |

一句话：**装上、点一下、整屋出国——不需要订阅、不需要配置、不需要懂行。**

### 九个拿得出手的卖点

- **🪶 轻量省内存，低配路由器也跑得动** —— 下载包合计约 5.4 MB（引擎包 5.0 MB + 界面包 411 KB），装完后护照、足迹、彩蛋与双章相关文件合计约 1.6 MB（占 3.6 GB overlay 的 0.04%）；这些全是静态页面与离线数据，**不新增后台常驻进程**，运行时内存以首页「ACE 专属内存曲线」为准。不用为了跑个插件先换设备。
- **🆓 零订阅、零月费** —— 不买节点、不找订阅链接、不看任何人脸色。账号本地注册，端点自己扫自己挑，Cloudflare 官方出口，省下的是每年几百上千的订阅费，省掉的是「流量经过谁」的疑心。
- **🖱️ 小白也能三分钟上手** —— 装 ipk → 打开 LuCI → 点大圆钮，三步完成。没有命令行门槛，没有几百行配置，没有要背的分流规则。会装 OpenWrt 插件的人就会用 ACE。
- **🔥 6 种协议，就地热切换** —— AmneziaWG / WireGuard / WARP-in-WARP / MASQUE(H3) / MASQUE(H2) / MASQUE 嵌套隧道，首页下拉即换，改完立即生效，不用重启不用重装。封锁升级了？换个协议继续用。
- **🛡️ 断网恐惧症终结者** —— 「先验证、后接管」是刻在架构里的：探测阶段根本不存在 TUN，候选失败时局域网完全无感；验证通过才建 `ace0`、改 DNS、加防火墙 zone。*这是真机踩坑换来的设计，README 里写满了事故现场和修复方式。*
- **🩹 会自己照顾自己** —— 探活连续失败自动断开，绝不让路由器挂在「显示已连接、实际不通」；LAN 载波丢失三次自动重启自愈（可关）；断开时按备份还原 dnsmasq、清防火墙、清流表，还原是挂在 `init.d stop` 里**无条件执行**的。
- **🧠 DNS 这块它真的懂** —— 不抢 53 端口：内核解析器听 `127.0.0.1:7874`，dnsmasq 上游指过去，隧道挂了局域网照常解析；防污染模式剔除会被递归污染的公共解析器，只留可信上游经隧道查询。
- **📦 一个 ipk 就是一条龙** —— 引擎纯 Go 无 CGO，构建不需要 OpenWrt SDK；路由器上没有 mihomo 内核？设置页一键下载（官方源 + 镜像自动切换，装前校验 SHA256）。
- **🖥️ 界面不将就** —— LuCI 原生两页（首页 / 设置），与 macOS 桌面端同一套布局语言：大圆钮一键连接、阶段进度、实时速率、出口 IP + 国旗 + Cloudflare 机房，不是那种「能用就行」的配置 dump 页。
- **🩺 连上不等于能用，它自己验给你看** —— 首页「一键测」真发四个请求（YouTube / Google / GitHub / 国内对照）验出口；24h 质量曲线用国内对照当基线，自动标出「跨境波动」还是「本地拥塞」。还有「状态概览」页：24h 流量、一键体检评分、配置快照备份、本地状态问答——不装第三方监控插件也有地方看真相。
- **🔍 只算自己的内存** —— 首页内存曲线只统计 ACE 自己的引擎与内核（早期真机约 100–110 MB，随负载与内核版本浮动），不把 Docker、LuCI 和系统缓存混进来；出问题一眼看出是不是 ACE 吃的。
- **🌍 链路地球，全屋访问看得见** —— 首页左圆钮、右自转地球：红线是实测物理链路（本地 → 运营商骨干 → 出境 → Cloudflare 边缘），蓝线是全屋每台设备正在访问的去向，带流动箭头、拖动旋转与滚轮缩放。数据由路由器本地采集（conntrack + dnsmasq 查询日志），只存内存盘 `/tmp`，不写闪存、不上传云端。
- **🗺️ 地球点亮护照，出过的国自己看得见** —— 同一个地球的另一副面孔：把路由器真实出口过的国家按**真实国界整块版图**点亮成暖色拼图（不是单点光斑），点亮所有国家整颗地球便全亮起来；配城市护照（每国首亮日期 + 出网次数）、四档徽章（5 / 15 / 40 / 249 国）、今日 24 小时出网热力，还能「去南极 / 北极打卡」——打卡即真开 ats.aq / unis.no 让你"真的去一趟"；以及「地球攻略」32 国清单，三次确认后可直接点亮并跳转官网（劝你一句：会失去探索乐趣哦）；再往下是「足迹回顾」——249 国 × 8 栏的吃喝玩乐与历史文化小百科，只给已点亮国家解锁，而且卡面盖着**刮刮卡涂层**，点开亲手刮开才见内容；每条文字点一下可跳中文维基查资料；没点亮的只留 `？？？` 占位。分母 249（ISO 3166 全码去南极洲），进度条、未点亮清单、全部本地聚合，无云端。
- **📦 OpenWrt 24.10 / 25.12 双格式通吃** —— 同一次构建同时产出 `.ipk`（opkg）与 `.apk`（apk v3 / ADB 容器），不靠改后缀糊弄；`install.sh` 自动识别路由器包管理器选包安装，升级两边都保配置。apk 打包用纯 Python 实现，自带结构与摘要自检，不依赖 OpenWrt SDK。

## 特性

| | |
|---|---|
| **6 种协议** | AmneziaWG / WireGuard / WARP-in-WARP / MASQUE（H3、H2、嵌套），首页就地切换，改完立即生效 |
| **整屋接管** | `ace0` TUN + 独立防火墙 zone（forward + masq），局域网设备零配置；**先验证后接管**，失败的候选不碰局域网 |
| **DNS 不抢 53** | 内核解析器听 `127.0.0.1:7874`，dnsmasq 上游指过去；隧道挂了局域网照常解析 |
| **防污染** | `dns_leak=1` 时上游只留可信解析器，剔掉会被递归污染的国内解析器 |
| **自愈** | 探活连续三次失败自动断开；`br-lan` 载波丢失自动重启（可关） |
| **24h 质量曲线** | 每 30 分钟四站采样入 SQLite，首页画出 24 小时耗时趋势——尖峰是只升外国线（跨境波动）还是连国内对照一起升（本地 ISP 拥塞），一眼分清 |
| **流量统计** | 实时速率之外，日 / 周 / 月 / 年四档历史曲线落 SQLite（每分钟采增量，保留 400 天，内核重启自动处理累计归零），刷新页面不丢 |
| **分流只做一件事** | 「绕过大陆」：出国流量走隧道、国内流量直连；两个分流数据库自动下载自动更新，不提供自定义规则（见下文） |
| **升级保配置** | conffiles + prerm/postinst 备份还原，升级不把 `tun` 打回 0 |
| **内核自举** | 路由器上没有 mihomo 也能用：设置页一键下载（官方源 + 镜像，装前校验 SHA256） |
| **住宅出口** | 可叠一层 VPN Gate 出口换国家（实验，速度取决于免费中继） |
| **界面同构** | 首页 / 设置两页，布局与 macOS 桌面端一致 |

### 分流哲学--化繁为简：只做「绕过大陆」

ACE 的分流只有一条规则：**出国流量走隧道，国内流量直连**。判断依据就是 `geosite.dat` +
`geoip.metadb` 两个官方数据库——连接前缺了自动补下，设置页一键「下载并更新」，除此之外没有任何
规则要你写、要你管。

**不支持自定义分流，我们把它当优点，也不藏着当限制：**

- 对大多数人是优点。自定义规则是代理插件断网、漏流的头号来源：一条规则写错，要么国内网站绕道
  出国变慢，要么该出国的流量直连裸奔。ACE 干脆不给这个出错机会——零规则就是零误配，数据库
  每次更新都跟着上游最新版走，不需要学习成本，也不需要维护成本。
- 对想按应用、按流媒体精细分流的进阶玩家，这是实打实的限制。ACE 没有规则组、策略组、自定义
  GEO 站点，这类需求请直接用 OpenClash / nikki——我们不想假装能做到，然后让你在出问题时
  对着一个不支持的功能干瞪眼。

取舍很简单：ACE 选择把复杂度留在引擎里，而不是搬到你的配置文件里。要「装完就能用、坏了能自愈」，
选 ACE；要「一切尽在掌握」，选别的。

## 安装

从 [Releases](https://github.com/bluepebblex-dev/openwrt-ace/releases) 下载与固件匹配的两个包，传到路由器装：

**OpenWrt 25.12 及以上（apk）** —— 包为 apk v3 格式，第三方包未用官方私钥签名，本地安装需 `--allow-untrusted`：

```sh
apk add --allow-untrusted ace-*-r1.apk luci-app-ace-*-r1.apk
```

**OpenWrt 24.10 及更早（opkg）**：

```sh
opkg install ace_*_aarch64_cortex-a53.ipk luci-app-ace_*_all.ipk
```

或者用仓库里的脚本一条命令搞定（自动识别路由器的 apk / opkg，上传 + 安装 + 校验）：

```sh
ACE_SSH_PASS=路由器密码 ./install.sh 192.168.1.1
```

装完打开 **LuCI → 服务 → ACE**（浏览器强刷一次，旧缓存会看不到新界面）。

> 路由器上已经装了 mihomo（nikki / OpenClash 之类通常都会带）就直接复用；没有的话打开设置页点
> 「下载内核」：取官方 v1.19.32（GitHub 不通时自动换镜像），下载后校验 SHA256，装到
> `/etc/ace/core/mihomo`，约 15 MB。

| 包 | 内容 | 依赖 |
|---|---|---|
| `ace` | 引擎二进制、init.d、uci 配置 | `mihomo` 可选（没有时在设置页下载，或复用 nikki 自带的） |
| `luci-app-ace` | LuCI 控制器与页面 | `ace`、`luci-compat` |

> 官方 Release 目前只出 `aarch64_cortex-a53`（mediatek/filogic 等）。**x86_64 等其他架构请自行编译**——
> 引擎是纯 Go 无 CGO，脚本按 `ARCH` 自动推导 `GOARCH`，不需要 OpenWrt SDK：
>
> ```sh
> # 本机需有 Go（版本 ≥ engine/go.mod 的 go 1.27）和 python3
> ARCH=x86_64 VER=1.30.1 ./build-ipk.sh
> ```
>
> 一次产出双格式：`dist/ace_1.30.1_x86_64.ipk`、`dist/luci-app-ace_1.30.1_all.ipk`、
> `dist/ace-1.30.1-r1.apk`、`dist/luci-app-ace-1.30.1-r1.apk`（包内架构字段就是 `x86_64`）。
>
> 装到 x86_64 路由器：
>
> ```sh
> # OpenWrt 25.12+
> apk add --allow-untrusted ace-*-r1.apk luci-app-ace-*-r1.apk
> # OpenWrt 24.10 及更早
> opkg install ace_*_x86_64.ipk luci-app-ace_*_all.ipk
> ```
>
> `ARCH` 支持 `aarch64*`→`arm64`、`x86_64*`→`amd64`、`arm_*`→`arm`、`riscv64*`→`riscv64`、
> `mipsel*`→`mipsle`、`mips*`→`mips`、`i386*`→`386`；其他架构用 `GOARCH=` 显式覆盖。
> 无 Go 工具链时脚本只会复用 `dist/` 里**同架构**的 ipk 引擎，不会跨架构打包。

## 首次连接：两步走

**第一次务必先不开 TUN。** `tun` 默认是 `0`，此时服务只起一个本地混合端口，路由器网络毫无影响：

```sh
/etc/init.d/ace start
curl -x http://127.0.0.1:7890 -sI https://www.gstatic.com/generate_204
```

`204` 说明引擎在路由器上能连上出口。确认后再接管整屋：

```sh
uci set ace.main.tun=1 && uci commit ace && /etc/init.d/ace restart
```

这时才会建 `ace0`、改 dnsmasq 上游、加防火墙 zone。这个顺序不是保守，是踩过坑——真机上出现过跑
TUN 之后 LAN 侧设备直接失联、路由器 IP 不可达但 WAN 还活着的状况，只能人工断电。分两步至少保证
出问题只影响这个服务本身。

首次连接会自动注册 WARP 账号、扫端点（1~3 分钟），之后走缓存很快。

## 界面

几个页面，和 macOS 桌面端同一套结构。

**首页** —— 左侧大圆钮一键连接/断开（连接过程显示阶段、可点取消），右侧是**链路地球**：红线标出物理链路的实测节点与方向，蓝线按秒呈现全屋实时访问去向（可拖动旋转、滚轮缩放、双击复位）；下方协议与出口地区就地切换；信息卡显示
本机 IP / 出口国家（国旗 + Cloudflare 机房）/ 延迟 / 出口 IP；往下依次是 **ACE 专属内存曲线**（只算自己的
引擎与内核，核心 / guard / connect 三行拆分）、**一键出国体检**（真发四个请求，10 秒出结果）、**24h 网络
质量曲线**，最下面是运行日志（服务事件 + 引擎输出，可刷新、可清除）。

**流量统计** —— 首页流量卡片右上角可切「实时 / 日 / 周 / 月 / 年」。实时档是浏览器内的瞬时速率曲线；切到历史档后从
`/etc/ace/diag.db` 的 `traffic` 表按桶聚合：日 10 分钟 / 周 1 小时 / 月 1 天 / 年 1 个月，顶部显示区间总量、
底部显示日均。采样由 `ace-traffic-sample.sh` 每分钟写一次增量（crond），内核重启导致的累计归零自动识别，
不把归零误算成巨额流量；数据滚动保留 400 天，够年视图用。

**24h 网络质量** —— 首页有一张趋势卡：诊断任务每 30 分钟对四个站发一次真实请求并落库（`/etc/ace/diag.db`，
SQLite，自动滚动保留），曲线按「耗时」画四条线——YouTube / Google / GitHub 三条是隧道侧，国内对照（百度）
是直连侧。判读口径和「一键测」一致：曲线整体抬高但国内对照不动，是跨境链路波动（换节点有效）；两条一起抬，
是本地 ISP 拥塞（加带宽才有效）。单点状态会骗人，趋势不会；异常时段会自动标注，不用盯着曲线猜。

**状态概览页**（`状态 → 状态概览`）—— 不装第三方监控插件也有地方看真相：CPU / 内存 / 磁盘 / 24h 流量
曲线、一键体检评分、配置快照备份、本地状态问答。快照只存 `/etc/config` 等小配置到 U 盘，刻意排除 70 MB
的内核；回滚故意不放网页按钮，必须 SSH 手动执行，防止手滑把网搞崩。

**链路地球的数据边界** —— 采集只读 `/proc/net/nf_conntrack` 与 dnsmasq 查询日志，全部留在路由器内存盘（`/tmp/ace-atlas`），重启即清、不落闪存。地理落点按 IP 段在浏览器本地推断到城市级，仅作示意，不代表光纤实际走向；开启 DoH / 加密 DNS 或 QUIC 的连接可能拿不到域名，会退回按 IP 显示。

**地球详情 / 点亮护照**（`ACE → 地球详情`）—— 首页地球卡片右上角的「🌍 地球详情 n/249」胶囊进详情页。同一个地球，但视角从"链路"换成"你出过的国"：

![249 国全亮的点亮护照](docs/screenshots/atlas-passport.png)

- **点亮国家**：路由器历史上真实出口过的国家，按真实国界（world-atlas 50m）整块版图填充为暖色发光拼图，中心保留按次数放大的光点与国名；全部点亮即整个陆地亮起。拖动 / 缩放与首页一致。
- **城市护照**：每国一行——国旗 + 中文名 + ISO 码 + 首亮日期 + 累计出网次数，按次数排序。
- **徽章阶梯**：5 国「初来乍到」/ 15 国「小有名气」/ 40 国「半个地球」/ 249 国「全球旅行者」，达成即描金。
- **今日热力**：24 格小时条，显示今天各小时点亮过国家数；顶部「今日出海 N 国」。
- **极地打卡**：「去南极」/「去北极」按钮——点它不会真去（没人会），而是先把极地标记落进 lifetime、再真开 [ats.aq](https://ats.aq) / [unis.no](https://unis.no) 让你"真的去一趟"；已打卡则显示日期、按钮收起。打卡后极地也按**真实轮廓**点亮：南极洲整块大陆海岸线、北极圈的格陵兰 + 加拿大北极群岛 + 斯瓦尔巴 + 俄罗斯北极岛，和各国版图同款暖色拼图。
- **地球攻略**：详情页新增 32 国清单，分「迷你国 / 神隐之地 / 特殊后缀 / 地球尽头」四组（梵蒂冈、不丹、图瓦卢、圣赫勒拿、斯瓦尔巴……）。点「攻略」不会立刻点亮——先弹**三重确认**（「你确认要直接攻略吗？这样会失去探索乐趣哦」→「再确认一次」→「最后一次确认」），三次都确认才把该国写进护照（首亮日期 = 今天、累计 1 次），并同步打开它的官方网站让你「真的去一趟」。同一本账（`lifetime.tsv`，脚本 `stampc <CC>`），服务端按 `quests.tsv` 白名单校验；清单刻意只收 32 国，全亮 249 的大头仍然得靠真实流量。
- **足迹回顾**：249 国 × 8 栏的风土小百科——每国一段 🍜吃 / 🥤喝 / 🎈玩 / 📍景点 / 🧧文化 / 🎨艺术 / 📜历史 / 💡冷知识（数据源 `footprints.tsv`，249 行 × 9 列随包发布，生成详情页时注入）。只展示**已点亮**国家：一国一张卡（国旗 + 中文名 + ISO 码 + 首亮日期），最近点亮的排前面；卡面默认盖着一层**刮刮卡涂层**（按国别生成的星图底纹），点一下弹窗、用鼠标 / 手指慢刮到 42% 才半开露出 8 栏，要点开一条维基资料或按「收下这颗星」才落星，刮开进度有百分比提示，刮过的国家记在浏览器 `localStorage` 里，刷新不用重刮（换浏览器 / 清缓存会重新盖回去）；详见[双徽章规则](#双徽章规则)「具体怎么刮」。刮开后手机端默认显示吃 / 喝 / 玩 / 景点四栏，点「展开全部 8 栏」看其余四项，桌面端两列 8 栏全展开。**8 栏的每条文字（以及卡头国名）都能点**：点文字新标签打开中文维基对应条目或搜索页，没有多余图标和按钮，链接表 `footprints_urls.json` 随包离线预生成，页面零运行时外部请求。未点亮国家不剧透内容，只在底部留 `？？？` 占位方阵和 `×剩余` 计数；0 国点亮时给一句引导，249/249 时换成集满提示。文本按 249 国逐一整理（无人岛如布韦岛也照实写「企鹅说了算」），冷知识统一压在 36 字宽内。

| ![已点亮卡片盖着刮刮卡涂层 + 未点亮占位](docs/screenshots/atlas-scratch-cover.png) | ![弹出刮刮卡：刮开中带进度](docs/screenshots/atlas-scratch-mid.png) |
|---|---|
| ![手机端刮开后展开全部 8 栏](docs/screenshots/atlas-footprint-expand.png) | ![桌面端：日本已刮开 8 栏，其余仍盖着涂层](docs/screenshots/atlas-scratch-desktop.png) |

- **全亮彩蛋 & 双徽章**：249/249 全亮后地球右上角出现 🎁，点开是彩蛋卡（金箔 + 统计 + 金句）；连点 🎁 三下进全屏烟花，粒子和成「恭喜完成 ACE 终身成就 · 地球访客 · 我们的梦想是星辰大海 · 下一站，银河系见」；再进电影片尾——滚动制作名单、右下角 THE END、Web Audio 程序化交响、逐字蹦出的感言。看过礼物的人永久挂上金章「ACE 认证全球旅客」(No. 0249)，旁边再挂 AI 会签的银紫章「Polaris 星图领航员」(No. 0001)，两张认证卡互跳；完整规则、四档星等与反签见[双徽章规则](#双徽章规则)。
- **数据边界（诚实声明）**：国家码来自路由器出口的公网 IP 做本地推断（MaxMind 风格），**只记国家码、首亮日期、计数**，不记具体访问的域名 / 网站 / 设备明细，也不上传任何云端。`lifetime.tsv` 是详情页碰闪盘的主组件，每 5 分钟才写一次盘（无变化不写），重启不丢历史；另有一个只在打开彩蛋卡时写入的认证记录 `atlas/gt.db`（sqlite，仅一行认证日期与快照）。计数口径 = 出口流量所在国家，**不是**"你本人去过"，更不是精确到城市的轨迹——把护照当纪念品看，别当行程单看。

**设置页** —— 连接方式、TUN 接管、DNS 接管 / 防泄漏、LAN 失联自愈等运行参数，保存后服务自动重启
（隧道重建约 10~20 秒）。

### 视觉符号：从橙色待命到青绿就绪

ACE 把「还没连」「正在绕行」「已经就绪」做成一套颜色语言：橙色是待命与告警，青绿是链路建立后的
确认。下面三条循环动画是首页的视觉基调——它们是概念动画，不是抓包或测速画面，用来让状态一眼可读。

| 星盘启动 · 待命 → 链路点亮 | 数据绕行 · 风险区 → 青绿节点 | 速度成形 · 橙色光轨 → 青绿护盾 |
|---|---|---|
| ![橙色星盘过渡到青绿色星盘](docs/demo/stardial-orange-to-green.gif) | ![红色数据流区域过渡到青绿色节点](docs/demo/dataflow-red-to-green.gif) | ![橙色高速光轨过渡到青绿色护盾](docs/demo/speed-orange-to-shield.gif) |

<details>
<summary>设置页截图</summary>

![设置页：连接、DNS 与转发、自愈开关](docs/screenshots/luci-settings.png)

</details>

## 支持的协议

| 协议 | 说明 |
|---|---|
| `awg` | AmneziaWG，抗封锁最好（默认） |
| `wg` | WireGuard，更快 |
| `wwarp` | WARP-in-WARP，双层 wg/awg 链式 |
| `masque` | MASQUE，CONNECT-IP over HTTP/3/QUIC |
| `masque-h2` | MASQUE，CONNECT-IP over HTTP/2/TCP |
| `masque-mm` | MASQUE-in-MASQUE，嵌套隧道 |

> 端点由引擎自动挑选（扫描缓存 6 小时内复用）。MASQUE 系没有「端点池」的概念，走 Cloudflare 固定 anycast。

### OpenVPN 出口（实验）

在 WARP 之上再叠一层 VPN Gate 住宅出口，用来把最终出口国家换成「真实家宽 IP」，
而不是 Cloudflare 的数据中心 IP。开启后出口形如 `60.93.146.33`（日本家宽）。

三点需要先知道：

- **需要较新的内核。** mihomo v1.19.12 接受全部 WARP 协议，但拒绝 `type: openvpn`
  出站，连接会以「握手失败」的样子失败。v1.19.32 起才支持。设置页在打开开关时会
  直接告诉你当前内核行不行，不行就点「下载内核」——下载版会被自动优先使用。
- **速度取决于免费中继。** 实测同一台路由器：纯 WARP 约 460 KB/s，叠加 VPN Gate 后
  在 20–150 KB/s 之间波动，且中继可能几十分钟内失效。适合「要一个特定国家的住宅
  IP」，不适合当日常出口。
- **仍然可以一键关掉。** 出口验证通过才接管 TUN，失败时局域网完全不受影响。

## 配置项

`/etc/config/ace`，也可以直接在设置页改。

| 键 | 默认 | 说明 |
|---|---|---|
| `enabled` | `0` | 随系统启动 |
| `proto` | `awg` | 底层协议，见上表 |
| `tun` | `0` | 是否 TUN 接管整屋流量 |
| `dns_takeover` | `1` | 把 dnsmasq 上游指向内核解析器（仅 `tun=1`） |
| `dns_leak` | `1` | 内核解析器跟随规则走隧道，并剔除国内解析器（仅 `tun=1`） |
| `lan_watchdog` | `1` | `br-lan` 载波丢失三次后自愈 |
| `watchdog_action` | `reboot` | 自愈动作：`reboot` / `none`（只记日志） |
| `openvpn` | `0` | 在 WARP 上再叠一层 VPN Gate 出口 |
| `openvpn_region` | 空 | 两位国家代码，空 = 按延迟自动挑 |
| `pick` | 空 | 固定出口端点 `ip:port`，空 = 引擎自动挑最优 |
| `mixed_port` | `7890` | 本地混合代理端口（旁路调试用） |
| `ipv6` | `0` | 使用 IPv6 端点池 |
| `endpoint_durability` | `1` | 冷扫描/重扫时在隧道内做 5 次 ICMP 耐久复检（200ms 间隔，约 1 秒），剔除「握手成功但几秒后被 DPI 掐断」的 torn down 端点；不影响秒连前沿与缓存直连 |
| `exclude_node` | `DME` | 额外排除的边缘节点机场码（逗号分隔）；仅对 `wg`/`awg` 直连生效，默认排除已知被过滤的莫斯科 DME |
| `core` | 空 | 内核路径，空 = `/usr/bin/mihomo`；也可留空让引擎用 `/etc/ace/core/mihomo` |

## 设计取舍

**为什么先验证再接管。** 早期版本内核一起来就带 TUN + `auto-route`，然后才开始验证
隧道通不通。这意味着每个失败的候选都是一段全屋断网窗口，而 `-hold` 会自动重试，
窗口连成一片；用户点「停止」也停不掉，因为看守进程会重建会话。现在分两步：

1. 探测阶段的配置里**没有 tun 段**，只有 mixed 端口。候选失败时局域网完全不知道
   发生过什么（无设备、无路由、不改 DNS）。
2. 验证通过后才停掉探测实例、用完整 TUN 配置起第二个实例，等 `ace0` 真的出现、
   经 mixed 端口再跑一次往返，才算接管。接管失败就回滚。

**接管要能自证，回滚要能兜底。** 启动前只做只读预检：流卸载（Software / Hardware Flow Offloading）与 TUN 冲突、宽带 DNS 能否解析 `speed.cloudflare.com`，提示写进首页警告条，**不擅自改用户的防火墙或 DNS**。接管时防火墙 reload 最多重试 3 次，写入 zone 失败就回滚刚加的 section，DNS 接管失败也立刻还原；reload 前不看命令返回值就完事，还要事后核验 `ace0`、内核解析器监听、dnsmasq 上游和 fw4 `forward_ace` 链四项都真实落地，才放 `ACE_READY` 宣告 connected；任一项缺失就撤销本次接管。LAN 看门狗在「仅记录」模式下连丢 12 轮也会退出，不让看门狗自己变成刷屏/死循环。

**为什么端点优选先看「能不能一直跑」。** 只按直连 ping 排会把「握手成功、几秒后被 DPI 掐断」的 torn down 端点排在最前。冷扫描/重扫默认开 5 次隧道内 ICMP 小样本（`-tun-ping -tun-ping-count 5`，约 1 秒），按隧道内延迟与丢包排序；默认排除已知被过滤的 DME 节点。秒连前沿和已缓存端点的直连路径不受影响，不会把首次连接拖慢。

清理也分两层：`init.d stop` 无条件回收 guard / 内核 / `ace0` / `lookup 2022` 的策略
路由并还原 dnsmasq；引擎侧只在**本会话确实接管过**（`state.TUN`）时删设备——
`ace0` 是固定名字，无条件删会让一个调试用的纯代理实例把正在服务的隧道拆掉。

**为什么不是另写一套路由逻辑。** 引擎本身就是完整的客户端：注册 WARP 账号、扫端点、挑最优、渲染
mihomo 配置、起内核、验数据面、守护会话。移植只需要补 Linux 侧的差异，不需要重写。

![数据路径：局域网 → br-lan → 防火墙 zone ace0 → ace0 TUN → WARP → 互联网](docs/screenshots/architecture.svg)

**TUN 而不是 TPROXY。** 引擎渲染的 mihomo 配置本来就带 `tun.auto-route + auto-detect-interface +
dns-hijack`，在 Linux 上是原生的；改用 TPROXY 要重做一整套 nft 规则，收益不明。

**DNS 不抢 53。** macOS 用 53 是因为系统解析器只能填 IP；路由器上 53 是 dnsmasq 的。内核改听
`127.0.0.1:7874`，再把 dnsmasq 上游指过去——隧道挂掉时局域网照常解析，不会整屋断网。

**DNS 防污染（`dns_leak=1`）。** 即使 DNS 查询跟随规则走隧道，国内公共解析器自身的递归查询仍会被
污染，而且 mihomo 并行竞速取最快的应答——污染结果稳定获胜。所以开启泄漏保护时，上游只保留可信
解析器（1.1.1.1 / 1.0.0.1，经隧道查询），国内域名策略与代理服务器解析保留完整列表。

**防火墙用 zone，不用 include。** fw4 的 include 塞进 chain 会和它自己的规则顺序打架；独立 zone
（`device ace0` + `masq 1`）是唯一同时解决 forward 放行与 SNAT 的地方。

**三层安全网**（都是踩坑后加的）：

1. `route-exclude-address` 排除 `192.168/10/172.16` 私网，并在 bypass 模式下从本地 `geoip.metadb` 提取约 4771 条 CN IPv4 段一并排除 —— 局域网与国内公网流量根本不进 `ace0`，直接走主表 WAN。这比「进 TUN 后靠 `GEOIP,CN,DIRECT` 放行」更稳：端点重扫/隧道尚未就绪时，auto-route 不会先把 LAN 到国内服务（含管理会话）的 TCP 黑洞掉，也省掉 gVisor 绕路；
2. 就绪后连续三次探活失败则自动断开，不让路由器挂在「显示已连接、实际不通」的状态；
3. 断开时按备份还原 dnsmasq、删掉 zone、`conntrack -F` 清流表。

**LAN 失联自愈（`lan_watchdog`）。** TUN 起来并探活通过后启一个看门狗，每 20 秒读一次
`/sys/class/net/br-lan/carrier`：曾经通过、之后连续三次读不到载波，就 `logger` 记一笔再 `reboot`
——替人拔电源。只在「通 → 断」时触发，开机没插网线不会乱重启；介意误重启可以设 `none`。

**升级保配置。** ipk 用 conffiles 声明 + prerm/postinst 备份还原；apk 用 `/lib/apk/packages/ace.conffiles`
与 `.conffiles_static` + `pre-deinstall`/`post-install` 脚本。双格式都保证升级不会把用户改过的
`/etc/config/ace` 打回默认值（曾真机实测 `tun=1` 被覆盖归零、整屋静默回到裸 WAN，故修）。

## 验证

只看到出口 IP 对**不算验证通过**——那只能证明「有这么个 IP」，证明不了「家里设备的流量真的穿过了
路由器隧道」。三步全过才算。

**① 流量确实穿 `ace0`（硬证据）**

```sh
cat /sys/class/net/ace0/statistics/rx_bytes /sys/class/net/ace0/statistics/tx_bytes
# —— 让家里某台设备访问一次外网（curl https://www.qq.com 之类）——
cat /sys/class/net/ace0/statistics/rx_bytes /sys/class/net/ace0/statistics/tx_bytes
```

计数器明显上涨说明 LAN 流量走了隧道。`conntrack -L` 里查不到局域网源 IP 是**正常的**：转发后源地址
被 masquerade 改写成 `ace0` 的 IP，且短连接很快回收，所以看计数器比翻连接表可靠。

**② 排除「其实是设备自己在跑隧道」（防假阳性）**

在被测的局域网设备上确认它自己没有独立隧道：默认路由指向路由器（不是本机某 utun）；没有本机
`mihomo` / WARP / ACE 进程；没有激活的 VPN 配置（如 macOS `scutil --nc list`）。任一条不满足，
出口 IP 就可能来自设备自己的隧道。

**③ 真实站点可达（不是只看状态码）**

```sh
curl -sL https://www.youtube.com | grep -oE '<title>[^<]*</title>' | head -1
curl -sL https://github.com     | grep -oE '<title>[^<]*</title>' | head -1
curl -sL https://www.google.com | grep -oE '<title>[^<]*</title>' | head -1
```

三个都返回真实 `<title>` 即通过。Google 首页可能 302 到 `google.com.hk`（WARP 出口被 Google 判为
HK），跟到 `.com.hk` 拿到 200 + 标题即正常，不是故障。

## 排障

| 现象 | 位置 |
|---|---|
| 提示「未检测到 mihomo 内核」 | 设置页点「下载内核」；或指定现成内核 `uci set ace.main.core=/usr/bin/mihomo` |
| 连不上、卡在扫描 | `tail -f /var/log/ace.log`，或在首页日志区看「服务事件」 |
| 内核起不来 | `/etc/ace/core/core.log` |
| 出口 IP 对但怀疑没走隧道 | 看 `ace0` 计数器是否增长（验证①），并确认设备自身无隧道（②） |
| Google 302 / 落到 .com.hk | 正常，WARP 出口被 Google 判为 HK 的 geo 重定向，跟到 200 即可 |
| 提示「当前 Core 不支持 OpenVPN 出站配置」 | 内核太旧（需 ≥1.19.32）：设置页「下载内核」，引擎会自动优先用下载版 |
| 开了 OpenVPN 后很慢 | 免费中继的常态。看首页「出口 IP」是否已变成住宅地址；不能忍就关掉开关 |
| 端口被占 | 日志会写明 `端口 7890 被 xxx (pid N) 占用` |
| DNS 不解析 | `uci show dhcp.@dnsmasq[0]`、`netstat -ln \| grep 7874` |
| 想彻底恢复 | `/etc/init.d/ace stop`，再 `uci set dhcp.@dnsmasq[0].noresolv=0` |
| init.d 动作挂死 | 查 flock 泄漏：`for d in /proc/[0-9]*/fd/1000; do readlink $d; done`，后台子进程继承 procd 锁 fd 会把它占成永久 |

**应急**：若某个版本导致 LAN 不可达，串口 / SSH 里 `/etc/init.d/ace stop` 即可；最坏情况断电重启，
服务不会自启，路由器回到干净状态。

**翻车档案**：历次「升级后断连 / 接管异常」的完整复盘、被证伪的假设、决定性证据命令与**发版前防复发清单**见 [docs/POSTMORTEM.md](docs/POSTMORTEM.md)。每次升级前照着清单过一遍，尤其别让管理会话 IP 被 TUN 劫走。

## 与 macOS 版的差异

| | macOS | OpenWrt |
|---|---|---|
| 流量接管 | utun + 系统解析器 | `ace0` + dnsmasq 上游 |
| 系统代理 | 不设置（TUN 全接管） | 不涉及 |
| DNS 端口 | 127.0.0.1:53 | 127.0.0.1:7874 |
| 界面 | Swift 原生窗口 | LuCI 页面（首页 / 设置，同构布局） |
| 生命周期 | GUI 持有 | procd 看护 |
| 端点缓存 | settings.json | `/etc/ace/cache.json`（引擎共用，TTL 6 小时） |

## 构建

需要 Go（版本 ≥ `engine/go.mod` 的 `go 1.27`）与 python3，引擎在仓库内，克隆即可构建，不需要 OpenWrt SDK：

```sh
./build-ipk.sh                      # 一次产出 ipk（24.10）+ apk（25.12），默认 aarch64_cortex-a53
ARCH=x86_64 ./build-ipk.sh          # x86_64 软路由：GOARCH 自动取 amd64，产出 *_x86_64 包
./build-apk.sh                      # 同上，显式以 25.12 apk 为目标
VER=1.2.1 ARCH=x86_64 ./build-ipk.sh  # 指定版本号与架构
```

产物在 `dist/`，同时生成 `checksums.txt`。`-ldflags "-s -w"` 后引擎约 13.5 MB，`ace` 包约 5.0 MB，`luci-app-ace` 界面包约 410 KB（含 249 国离线足迹、维基链接表与彩蛋页面）。
无 Go 工具链时，构建脚本只会复用 `dist/` 里**同架构** ipk 中的 `ace-engine`（跨架构会报错，不会把 arm64 引擎打进 x86_64 包），或用 `ACE_ENGINE_BIN` 指定引擎二进制。
apk 打包由 `tools/apk_pack.py` 纯 Python 实现（apk v3 / ADB 容器，含 `.list`、`.conffiles`、维护脚本），自带结构与摘要自检；也可用 `python3 tools/apk_pack.py check <包.apk>` 单独校验。

## 目录结构

```
openwrt-ace/
├── build-ipk.sh              # 不依赖 OpenWrt SDK，同时产出 ipk + apk
├── build-apk.sh              # OpenWrt 25.12 apk 打包入口
├── tools/
│   ├── apk_pack.py           # apk v3（ADB）打包与自检
│   ├── build_packages.py     # ipk/apk 共用 staging、脚本与元数据
│   ├── oscp.exp / osh.exp    # SSH 上传与远程执行
├── install.sh                # 自动识别 apk/opkg，上传 + 安装到路由器
├── docs/                     # README 用 logo、截图与概念动画
│   ├── logo.png              # 项目 logo（ACE × Polaris）
│   ├── screenshots/          # LuCI 真机截图、架构图
│   └── demo/                 # 三条状态概念 GIF（Muse 生成）
├── engine/                   # Go 引擎（WARP 注册、端点扫描、mihomo 渲染、会话守护）
└── files/
    ├── etc/config/ace        # uci 配置
    ├── etc/init.d/ace        # procd 服务封装
    └── usr/
        ├── share/ace/run.sh  # uci → 命令行
        ├── share/rpcd/acl.d/ # LuCI ACL
        └── lib/lua/luci/     # 控制器 + 首页/设置页面
```

<div align="center">

**powered by ACE ♥️ & Polaris** ✨

</div>

## 上游与致谢

ACE for OpenWrt 的引擎不是从零造的，它站在开源上游 [**usque-app**](https://github.com/GeorgeXie2333/usque-app) 的肩膀上：

- **上游项目**：[GeorgeXie2333/usque-app](https://github.com/GeorgeXie2333/usque-app)（MIT）—— 非官方的 Cloudflare WARP 客户端，核心是 Rust 写的 MASQUE 引擎（HTTP/3，自动回退 HTTP/2），支持 6 种协议、端点自动扫描与优选、多平台原生界面。
- **感谢** [@GeorgeXie2333](https://github.com/GeorgeXie2333) 及所有上游贡献者把这么多年积累的 WARP / MASQUE 实现、协议细节与踩坑经验开源出来。没有上游，就没有路由器上的 ACE 引擎。
- **本仓库做的是**：上游引擎的 Linux / OpenWrt 适配，以及路由器侧独有的东西——procd 服务封装、先验证后接管的 TUN 生命周期、不抢 53 的 DNS 方案、防火墙 zone、LuCI 首页 / 设置 / 状态概览、流量与网络质量历史、ipk / apk 双格式打包。

**需要 Android、Windows、macOS、Linux 版本？直接去上游下载：**

- 安卓 / Android TV、Windows、macOS、Linux 的安装包与更新都在 [usque-app Releases](https://github.com/GeorgeXie2333/usque-app/releases) 发布，功能比路由器版完整得多（系统 VPN、SOCKS5 / HTTP 代理、链式代理、分流规则、21 种语言）。
- iOS 有社区独立维护的移植版：[huangyebiaoke/usque-ios](https://github.com/huangyebiaoke/usque-ios)，需自行签名安装。
- 路由器的优势只在「整屋设备零配置接管」——如果只是单台设备要出国，优先用上游的原生客户端，体验更好，也是在支持上游作者。

## License

MIT。引擎源自上游 [usque-app](https://github.com/GeorgeXie2333/usque-app)（MIT）；路由器侧的服务封装、LuCI 界面与打包脚本为本仓库所有，同样以 MIT 开放。
