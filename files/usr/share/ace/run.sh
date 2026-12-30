#!/bin/sh
# 由 procd 拉起：把 uci 配置翻译成引擎的命令行。
#
# exec 是关键——procd 拿到的 PID 必须就是引擎本身，否则 stop 时杀掉的只是
# 一层 shell，内核和 TUN 会留下来。

. /lib/functions.sh
config_load ace

proto=$(uci -q get ace.main.proto); proto=${proto:-awg}
mport=$(uci -q get ace.main.mixed_port); mport=${mport:-7890}
aport=$(uci -q get ace.main.api_port); aport=${aport:-9090}
core=$(uci -q get ace.main.core); core=${core:-/usr/bin/mihomo}
# 下载版内核优先：/etc/ace/core/mihomo（设置页下载，带 SHA256 校验）一旦存在
# 就生效，除非用户明确填了非默认路径。系统自带 mihomo 往往偏旧（1.19.12，
# 2025-07 构建），TUN/auto-route 行为缺陷在 2026-11-19 真机上浪费了整晚——
# 设置页承诺「下载版自动优先生效」，run.sh 得兑现这句话。
if [ "$core" = "/usr/bin/mihomo" ] && [ -x /etc/ace/core/mihomo ]; then
	core=/etc/ace/core/mihomo
fi
ovpn=$(uci -q get ace.main.openvpn)
region=$(uci -q get ace.main.openvpn_region)
country=$(uci -q get ace.main.country)
ipv6=$(uci -q get ace.main.ipv6)
# 固定出口端点（ip:port，uci 手工指定或由脚本写入）。非空时强制走它，
# 否则引擎自动挑最优。
pick=$(uci -q get ace.main.pick)
# TUN 是显式开关：dns_takeover 只在 tun=1 时才有意义（没 TUN 就没有内核
# 解析器可指），所以这里不反向推断，避免「打开 DNS 接管」顺手把 TUN 也带上。
tun=$(uci -q get ace.main.tun)
# 解析器查询跟随规则走隧道：不开的话内核从 WAN 直查明文上游，被墙域名
# 一律拿到污染结果（youtube/google → Facebook IP），流量走隧道也白搭。
dns_leak=$(uci -q get ace.main.dns_leak)
# 端点耐久复检：引擎内置 -tun-ping / -tun-ping-count（下限 5 次、每次 200ms，
# 约 1 秒小样本），在隧道内量 RTT/丢包并剔除「握手成功、几秒后被 DPI 掐断」的
# torn down 端点；扫描排序优先用隧道内延迟与丢包，而不是只看直连 ping。
# 只对冷扫描/重扫生效，秒连前沿与缓存直连路径完全不受影响。
durability=$(uci -q get ace.main.endpoint_durability); durability=${durability:-1}
# 排除已知被 DPI 过滤的边缘节点；-exclude-node 仅对 wg/awg 直连合法，
# MASQUE 系所有端点走同一节点，引擎会在参数解析阶段直接拒绝。
exclude_node=$(uci -q get ace.main.exclude_node); exclude_node=${exclude_node:-DME}
# 只接受机场码（2–4 位大写字母，逗号分隔），防 uci 被手工改坏后污染命令行
exclude_node=$(printf '%s' "$exclude_node" | tr 'a-z' 'A-Z' | tr -cd 'A-Z,')
# 分流模式：bypass = 出国走隧道、国内直连（默认）。非法值一律回落 bypass，
# 不让 uci 被手工改坏后把任意字符串喂给引擎的规则渲染器。
split=$(uci -q get ace.main.split); split=${split:-bypass}
case "$split" in
	bypass|global|direct|blacklist|custom) ;;
	*) split=bypass ;;
esac

LOG=/var/log/ace.log
# 日志在 tmpfs 上，但长跑几天也会撑大；超过 1MB 就重开
[ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 1048576 ] && : > "$LOG"

# 路由器 TUN 接管时排除自身 LAN 网段（管理 IP / DHCP / DNS 不能被隧道吞掉）；
# bypass 模式下引擎还会把 geoip.metadb 的 CN 公网段一并排除出 auto-route，
# 避免隧道未就绪时把 LAN 到国内服务的连接黑洞掉。
export ACE_LAN_BYPASS=1

# -hold 让 connect 连上之后不返回，procd 才有「一个活着的 PID」可看护。
# 不带它的话 connect 打完状态行就退出，procd 每隔几秒重生一次，每次都把
# 上一个内核杀掉重建隧道（日志里会看到一串 killed stale core + connected）。
set -- connect -hold -proto "$proto" \
	-mixed-port "$mport" -api-port "$aport" -no-proxy \
	-proxy-mode "$split"

# 内核路径只在真的可执行时才传。传一个失效路径是硬错误——引擎会直接退出，
# 不会回落到自己下载；省略 -core 时引擎按「$WARP_CLIENT_HOME/core → 下载」
# 的顺序找一个可用的，下载带内嵌 SHA256 校验（LuCI 设置页的「下载内核」同理）。
[ -x "$core" ] && set -- "$@" -core "$core"

# tun=1 才接管整屋流量；不带 TUN 时仍会起本地混合端口，可以先用
# curl -x http://127.0.0.1:7890 验通路，确认引擎正常再开 TUN
[ "$tun" = "1" ] && set -- "$@" -tun
[ "$dns_leak" != "0" ] && set -- "$@" -dns-leak
[ "$durability" = "1" ] && set -- "$@" -tun-ping -tun-ping-count 5
case "$proto" in
	wg|awg) [ -n "$exclude_node" ] && set -- "$@" -exclude-node "$exclude_node" ;;
esac

[ "$ovpn" = "1" ] && set -- "$@" -openvpn
[ -n "$region" ] && [ "$ovpn" = "1" ] && set -- "$@" -openvpn-region "$region"
# WARP 出口地区偏好只接受两位 ISO 字母，uci 被手工改坏时直接忽略，
# 不把任意字符串喂给命令行（与 pick 同一防线）。
country=$(printf '%s' "$country" | tr 'a-z' 'A-Z')
case "$country" in
	[A-Z][A-Z]) set -- "$@" -country "$country" ;;
esac
[ "$ipv6" = "1" ] && set -- "$@" -6
# pick 只认 ip:port 形态，防 uci 被手工改坏后把任意字符串喂给命令行
case "$pick" in
	""|*[!0-9a-zA-Z.:\[\]-]*) ;;
	*) set -- "$@" -pick "$pick" ;;
esac

{
	echo "=== $(date '+%F %T') ace $* ==="
	# 引擎的 connect 各阶段提示只走 stderr（connect.go 的 stageMsg），且仅在
	# ACE_PROGRESS 非空时输出；路由器排障全靠这份日志，必须打开。
	export ACE_PROGRESS=1
	exec /usr/bin/ace-engine "$@" 2>&1
} >>"$LOG"
