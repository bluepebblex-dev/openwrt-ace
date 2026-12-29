#!/bin/sh
# ACE Atlas lifetime 落盘（闪存，稀疏写）
#
# /etc/ace/atlas/lifetime.tsv 是「地球详情页」的持久状态，格式（TSV）：
#   # v1
#   country	<cc>	<首亮日期>	<累计次数>     每点亮过的国家一行
#   polar	<south|north>	<打卡日期>         极地意象打卡（最多 2 行）
#   day	<date>	<hour>	<cc>:<次数> ...   今日/昨日按小时聚合（24h 热力条）
#
# 口径（warp-map/atlas-detail/DESIGN.md §3）：
#   - 国家累计次数 = 历史 + 今天各小时之和。flush 时先扣掉上次落盘的
#     今日份额再加新的，5 分钟一次的稀疏落盘不会双算。
#   - 只在有变化时写（调用方判断），原子 tmp + mv，单文件 < 20KB。
#   - 本脚本破「采集器只写 /tmp」原则，是唯一碰闪盘的 atlas 组件；
#     写失败（只读/无权限）只报错不 crash，功能退化为「本次开机以来」。
#
# 用法：
#   ace-atlas-lifetime.sh flush            day.tsv → lifetime.tsv（采集器每 5 分钟调）
#   ace-atlas-lifetime.sh stamp south      极地打卡（LuCI stamp 接口调）
#   ace-atlas-lifetime.sh stamp north
#   ace-atlas-lifetime.sh stampc VA        地球攻略直点：把一个国家写进护照
#                                          （首亮日期=今天、累计=1；已点亮则不重复写。
#                                           调用方 controller 负责按 quests.tsv 白名单校验 CC）
#   ace-atlas-lifetime.sh unstamp south    撤销打卡（调试用）
#   ace-atlas-lifetime.sh unstampc VA      撤销攻略直点（调试用；会连真实流量累计一起清掉）
#   ace-atlas-lifetime.sh show             打印当前 lifetime.tsv（调试用）
#
# 并发：mkdir 锁（OpenWrt base 未必有 flock；mkdir 要么成要么已存在）。

# 路径可用环境变量覆盖（测试用；生产走缺省）。
DIR="${ACE_ATLAS_LIFETIME_DIR:-/etc/ace/atlas}"
LT="$DIR/lifetime.tsv"
DAY="${ACE_ATLAS_DAY_FILE:-/tmp/ace-atlas/day.tsv}"
TODAY=$(date +%Y-%m-%d)
CMD="${1:-flush}"
TARGET=""
case "$CMD" in
	stamp | unstamp | stampc | unstampc) TARGET="$2" ;;
esac
case "$CMD" in
	flush | stamp | unstamp | stampc | unstampc) ;;
	show) [ -f "$LT" ] && cat "$LT"; exit 0 ;;
	*) echo "usage: $0 [flush|show|stamp <south|north>|unstamp <south|north>|stampc <CC>|unstampc <CC>]" >&2; exit 2 ;;
esac
case "$TARGET" in
	south | north) ;;
	[A-Z][A-Z])
		case "$CMD" in stampc | unstampc) ;; *) echo "lifetime: stampc needs a 2-letter CC" >&2; exit 2 ;; esac ;;
	*)
		[ "$CMD" = "flush" ] || { echo "lifetime: stamp needs south|north, stampc needs a 2-letter CC" >&2; exit 2; } ;;
esac

mkdir -p "$DIR" 2>/dev/null || { echo "lifetime: cannot mkdir $DIR" >&2; exit 1; }
# mkdir 锁 + pid 文件：进程被 SIGKILL 时 trap 不跑会留 stale lock，用 pid
# 判活——锁存在但 pid 已死（或 pid 文件缺失/非数字）就视为过期，直接抢锁。
LOCK="$DIR/.lock"
pid_alive() {
	[ -n "$1" ] && [ "$1" -gt 0 ] 2>/dev/null && kill -0 "$1" 2>/dev/null
}
i=0
# 每次循环（含过期锁恢复）都累加 i，保证最多 10 次必退出——rmdir 持续失败
# 等异常下也不会死循环。
while :; do
	if mkdir "$LOCK" 2>/dev/null; then
		break
	fi
	i=$((i + 1))
	[ "$i" -ge 10 ] && { echo "lifetime: lock busy" >&2; exit 1; }
	oldpid=$(cat "$LOCK/pid" 2>/dev/null)
	if ! pid_alive "$oldpid"; then
		# 过期锁（pid 已死 / 缺失 / 非数字）：清掉重抢。锁目录里只有 pid 文件，
		# 用 rm -rf（比 rmdir 更稳，部分受限环境禁 rmdir 但允许 rm）。
		rm -rf "$LOCK" 2>/dev/null
	fi
	sleep 1
done
echo $$ > "$LOCK/pid" 2>/dev/null
trap 'rm -rf "$LOCK" 2>/dev/null' EXIT INT TERM
[ -f "$DAY" ] || : > "$DAY"
[ -f "$LT" ] || printf '# v1\n' > "$LT"

# 数据流：day.tsv 是「最近 24h 单元格」的唯一真源（采集器维护，最多 2 个
# 日期）；lifetime 的 day 行每次 flush 都从它重建（昨日 + 今日），国家累计
# 用「旧累计 − 上次落盘的今日份额 + 新今日」刷新，5 分钟一拍不双算。
awk -F '\t' -v OFS='\t' -v CMD="$CMD" -v TARGET="$TARGET" -v TODAY="$TODAY" '
	FNR == 1 { fno++ }
	# ---- 第一遍：lifetime.tsv ----
	fno == 1 {
		if ($1 == "country") {
			# 国家码统一大写：采集器 geoip 输出小写，大写/小写混写会被当成
			# 两个国家（lit 虚高、累计拆半），在唯一写入口归一。
			c = toupper($2)
			tot[c] = $4 + 0
			if (!(c in first)) first[c] = $3
			next
		}
		if ($1 == "polar") { pol[$2] = $3; next }
		if ($1 == "day" && $2 == TODAY) {
			# 上次落盘的今日份额：刷新累计时先扣掉（其余 day 行忽略，
			# 它们已经永久计入 tot，等 day.tsv 滚出 24h 窗口自然淘汰）
			for (i = 4; i <= NF; i++) {
				p = index($i, ":")
				if (p <= 1) continue
				oldday[toupper(substr($i, 1, p - 1))] += substr($i, p + 1) + 0
			}
		}
		next
	}
	# ---- 第二遍：day.tsv（date hour cc cnt up down devs）----
	# 注意：路由器是 busybox awk，不支持 {n} 正则区间，日期要写成显式重复。
	fno == 2 {
		if (NF < 7 || $1 !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]$/) next
		d = $1; h = $2 + 0; c = toupper($3); cnt = $4 + 0
		if (d == TODAY) {
			# 只累计有访问次数的国家；cnt=0 的单元（纯长连接关闭结算、无新
			# 连接）没有「点亮」意义，不进 country 累计，只保留字节在 day.tsv。
			if (cnt > 0) {
				curday[c] += cnt
				tc[c SUBSEP h] += cnt
			}
		} else {
			if (d > yday) yday = d
			if (cnt > 0) yc[d SUBSEP h SUBSEP c] += cnt
		}
	}
	END {
		# 累计刷新：旧累计 − 旧今日 + 新今日
		for (c in curday) {
			tot[c] = (c in tot ? tot[c] : 0) - (c in oldday ? oldday[c] : 0) + curday[c]
			if (!(c in first)) first[c] = TODAY
		}
		# 极地打卡
		if (CMD == "stamp") pol[TARGET] = TODAY
		if (CMD == "unstamp") delete pol[TARGET]
		# 地球攻略直点：只补「还没有任何记录」的国家（首亮=今天、累计=1）；
		# 已点亮的不动（保留真实首亮日期与累计次数）。之后真实流量照常累加。
		if (CMD == "stampc") {
			if (!(TARGET in tot) || tot[TARGET] <= 0) {
				tot[TARGET] = 1
				if (!(TARGET in first)) first[TARGET] = TODAY
			}
		}
		if (CMD == "unstampc") delete tot[TARGET]
		# 组装
		print "# v1"
		for (c in tot) if (tot[c] > 0) print "country", c, first[c], tot[c]
		for (p in pol) print "polar", p, pol[p]
		# 昨日行（day.tsv 里最近一个非今日日期），只保留 cnt>0 的格子
		if (yday != "") {
			for (h = 0; h <= 23; h++) {
				line = ""
				for (k in yc) {
					n = split(k, a, SUBSEP)
					if (a[1] == yday && a[2] + 0 == h && yc[k] > 0)
						line = line (line == "" ? "" : "\t") a[3] ":" yc[k]
				}
				if (line != "") print "day", yday, h, line
			}
		}
		# 今日行
		for (h = 0; h <= 23; h++) {
			line = ""
			for (k in tc) {
				n = split(k, a, SUBSEP)
				if (a[2] + 0 == h)
					line = line (line == "" ? "" : "\t") a[1] ":" tc[k]
			}
			if (line != "") print "day", TODAY, h, line
		}
	}
' "$LT" "$DAY" > "$LT.tmp" 2>"$DIR/.err"
rc=$?
if [ "$rc" != 0 ] || [ ! -s "$LT.tmp" ]; then
	rm -f "$LT.tmp"
	[ -s "$DIR/.err" ] && cat "$DIR/.err" >&2
	echo "lifetime: write failed ($CMD)" >&2
	exit 1
fi
# 内容无变化就不碰闪存（5 分钟一拍，能省绝大部分写）
if [ "$CMD" = "flush" ] && cmp -s "$LT.tmp" "$LT"; then
	rm -f "$LT.tmp"
	exit 0
fi
mv -f "$LT.tmp" "$LT" 2>/dev/null || { echo "lifetime: mv failed (read-only?)" >&2; exit 1; }
rm -f "$DIR/.err"
exit 0
