#!/bin/sh
# ACE Atlas 采集器（路由器侧，只读，不写闪存）
#
# 数据源：
#   - /proc/net/nf_conntrack：全屋每条连接的原始五元组 + 字节数
#   - dnsmasq logqueries 日志：域名 → IP 映射（由 /etc/config/dhcp 读取路径）
#   - geoip.metadb：mihomo 自带 GeoIP（国家级，经 ace-engine geoip 查询）
#
# 输出：
#   /tmp/ace-atlas/feed.json     环形缓冲最近 40 秒事件（带 cc）+ 当前活跃连接
#   /tmp/ace-atlas/day.tsv       今日（+昨日）按 小时×国家 聚合，纯内存
#   /tmp/ace-atlas/ipcc.tsv      IP→cc 查询缓存（避免重复 spawn 引擎）
#   /etc/ace/atlas/lifetime.tsv  持久状态（由 ace-atlas-lifetime.sh 每 5 分钟
#                                稀疏落盘；本脚本只读它做重启恢复，不直接写）
#
# 前端 2.5s 轮询一次，按 last_id 去重，因此后台标签页休眠也不会漏掉访问。
# 与隧道/防火墙/DNS 完全解耦：不修改任何网络配置，服务停掉即清理 /tmp 目录。
#
# GeoIP 降级：数据库或引擎缺失时 GEO=0，事件 cc 恒为空、day 全记入未识别(xx)，
#   不 crash；LuCI 接口返回 geoip:false 供前端提示。

DIR=/tmp/ace-atlas
mkdir -p "$DIR"
LOG=$(uci -q get dhcp.@dnsmasq[0].logfacility 2>/dev/null)
[ -f "$LOG" ] || LOG=/tmp/bufanche-dns.log
[ -f "$DIR/dnsmap.tsv" ] || : > "$DIR/dnsmap.tsv"
[ -f "$DIR/state.tsv" ] || : > "$DIR/state.tsv"
[ -f "$DIR/dnsoff" ] || echo 0 > "$DIR/dnsoff"
[ -f "$DIR/ring.jsonl" ] || : > "$DIR/ring.jsonl"
[ -f "$DIR/ipcc.tsv" ] || : > "$DIR/ipcc.tsv"
[ -f "$DIR/day.tsv" ] || : > "$DIR/day.tsv"
[ -f "$DIR/day-devs.tsv" ] || : > "$DIR/day-devs.tsv"
[ -f "$DIR/flushat" ] || echo 0 > "$DIR/flushat"

# LAN 网段：从 br-lan 取；取不到退回 0（parse.awk 的 `^0\.` 过滤只命中
# RFC1918 保留段 0.x.x.x，实际等同不过滤）。不硬编码具体网段——私人
# 网段不该进公开仓库。
LAN=$(ip -4 -o addr show dev br-lan 2>/dev/null | awk '{print $4}' | head -1)
case "$LAN" in
	*.*.*.*/*) LAN_PREFIX=${LAN%.*} ;;
	*) LAN_PREFIX=0 ;;
esac

# GeoIP 库：与引擎的缺省查找顺序一致。
DB=""
for p in "${WARP_CLIENT_HOME:+$WARP_CLIENT_HOME/core/geoip.metadb}" /etc/ace/core/geoip.metadb /etc/mihomo/geoip.metadb; do
	[ -n "$p" ] && [ -f "$p" ] && { DB="$p"; break; }
done
GEO=0
[ -n "$DB" ] && [ -x /usr/bin/ace-engine ] && GEO=1

# 重启恢复：/tmp 被清空时，用 lifetime.tsv 里最近两个日期的 day 行重建
# day.tsv（字节与设备数不可恢复，置 0；次数/热力条/出海计数保留）。
[ -s "$DIR/day.tsv" ] || {
	if [ -f /etc/ace/atlas/lifetime.tsv ]; then
		# lifetime 的 day 行每小时含多个「cc:cnt」，逐格展开成 day.tsv 的
		# date hour cc cnt up down devs（up/down/devs 不可恢复，置 0）。
		awk -F '\t' '$1 == "day" { d = $2; h = $3; for (i = 4; i <= NF; i++) { p = index($i, ":"); if (p > 1) printf "%s\t%s\t%s\t%s\t0\t0\t0\n", d, h, substr($i, 1, p - 1), substr($i, p + 1) } }' /etc/ace/atlas/lifetime.tsv 2>/dev/null > "$DIR/day.tsv"
	fi
}

RING_SEC=40
WATCH_DNS=1
FLUSH_GAP=300        # lifetime 落盘最小间隔（秒）
CUTOFF=0

while :; do
	now=$(date +%s)
	TODAY=$(date +%Y-%m-%d)
	THOUR=$(date +%H)

	# 1) DNS 日志增量解析：只收合法公网 IPv4 → 域名
	if [ "$WATCH_DNS" = 1 ] && [ -f "$LOG" ]; then
		size=$(wc -c < "$LOG" 2>/dev/null | tr -d ' ')
		off=$(cat "$DIR/dnsoff" 2>/dev/null)
		[ -n "$size" ] || size=0
		[ -n "$off" ] || off=0
		[ "$size" -lt "$off" ] && off=0
		if [ "$size" -gt "$off" ]; then
			tail -c +$((off + 1)) "$LOG" 2>/dev/null | awk '
				/ is / {
					ip = $NF
					if (ip ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && ip !~ /^127\./ && ip !~ /^192\.168\./ && ip !~ /^10\./ && ip !~ /^172\.(1[6-9]|2[0-9]|3[01])\./ && ip !~ /^198\.18\./ && ip != "0.0.0.0") {
						sub(/ is .*$/, "")
						n = split($0, a, " ")
						name = a[n]
						if (name ~ /\./ && length(name) < 100 && name !~ /^</) print ip "\t" name
					}
				}' >> "$DIR/dnsmap.tsv"
			echo "$size" > "$DIR/dnsoff"
			# 映射表只留最近 20000 行（约 1MB，内存盘可承受）
			if [ "$(wc -l < "$DIR/dnsmap.tsv" 2>/dev/null | tr -d ' ')" -gt 20000 ]; then
				tail -n 10000 "$DIR/dnsmap.tsv" > "$DIR/dnsmap.tmp" && mv "$DIR/dnsmap.tmp" "$DIR/dnsmap.tsv"
			fi
		fi
	fi

	# 2) GeoIP 预查：本批 conntrack 的公网 dst IP，缓存里没有的批量查引擎。
	#    必须在 parse 之前，这样首秒新 IP 的事件与 day 计数 cc 即准确。
	#    （dst IP 是稳定网段，跨秒命中缓存，稳态几乎不 spawn 引擎。）
	if [ "$GEO" = 1 ]; then
		awk '{ for (i = 1; i <= NF; i++) if ($i ~ /^dst=/) print substr($i, 5) }' /proc/net/nf_conntrack 2>/dev/null \
			| awk '/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && !/^127\./ && !/^10\./ && !/^192\.168\./ && !/^172\.(1[6-9]|2[0-9]|3[01])\./ && !/^198\.18\./ && !/^169\.254\./ && !/^0\./' \
			| sort -u > "$DIR/miss.tmp"
		if [ -s "$DIR/miss.tmp" ] && [ -s "$DIR/ipcc.tsv" ]; then
			awk -F '\t' 'NR == FNR { seen[$1] = 1; next } !($1 in seen)' "$DIR/ipcc.tsv" "$DIR/miss.tmp" > "$DIR/miss2.tmp"
			mv "$DIR/miss2.tmp" "$DIR/miss.tmp"
		fi
		if [ -s "$DIR/miss.tmp" ]; then
			/usr/bin/ace-engine geoip -db "$DB" < "$DIR/miss.tmp" > "$DIR/ccraw.tmp" 2>/dev/null
			if [ -s "$DIR/ccraw.tmp" ]; then
				# 每个 IP 只留第一条（引擎逐行输出 ip\tcc，cc 可为空）
				awk -F '\t' '!($1 in dup) { dup[$1]; print $1 "\t" $2 }' "$DIR/ccraw.tmp" >> "$DIR/ipcc.tsv"
				# 缓存限容（IP 是稳定网段，5000 行绰绰有余）
				if [ "$(wc -l < "$DIR/ipcc.tsv" 2>/dev/null | tr -d ' ')" -gt 5000 ]; then
					tail -n 2500 "$DIR/ipcc.tsv" > "$DIR/ipcc.tmp" && mv "$DIR/ipcc.tmp" "$DIR/ipcc.tsv"
				fi
			fi
			rm -f "$DIR/ccraw.tmp"
		fi
		rm -f "$DIR/miss.tmp"
	fi

	# 3) conntrack 快照 + DNS 映射 + cc 缓存 + 上次状态 + 上次 day 聚合
	#    → 新状态 / 事件 JSON / 活跃连接 / day 单元
	: > "$DIR/state.new"
	: > "$DIR/events.tmp"
	{
		awk '{print "D " $0}' "$DIR/dnsmap.tsv" 2>/dev/null
		awk '{print "S " $0}' "$DIR/state.tsv" 2>/dev/null
		awk '{print "I " $0}' "$DIR/ipcc.tsv" 2>/dev/null
		awk '{print "P " $0}' "$DIR/day-devs.tsv" 2>/dev/null
		awk '{print "A " $0}' "$DIR/day.tsv" 2>/dev/null
		awk '{print "C " $0}' /proc/net/nf_conntrack 2>/dev/null
	} | awk -v TS="$now" -v LAN="$LAN_PREFIX" -v TODAY="$TODAY" -v THOUR="$THOUR" \
		-v STATEOUT="$DIR/state.new" -v EVOUT="$DIR/events.tmp" \
		-v ACTOUT="$DIR/active.json" -v DAYOUT="$DIR/day.new" \
		-v DAYDEVSOUT="$DIR/day-devs.new" \
		-f /usr/share/ace/atlas/parse.awk
	mv "$DIR/state.new" "$DIR/state.tsv"
	[ -s "$DIR/events.tmp" ] && cat "$DIR/events.tmp" >> "$DIR/ring.jsonl"
	rm -f "$DIR/events.tmp"
	[ -f "$DIR/day.new" ] && mv "$DIR/day.new" "$DIR/day.tsv"
	[ -f "$DIR/day-devs.new" ] && mv "$DIR/day-devs.new" "$DIR/day-devs.tsv"

	# 4) 裁剪环形缓冲：丢弃超过 RING_SEC 秒的事件，最多留 600 条
	CUTOFF=$((now - RING_SEC))
	if [ -s "$DIR/ring.jsonl" ]; then
		awk -v c="$CUTOFF" '{ q = "\"t\":"; p = index($0, q); if (p > 0) { t = substr($0, p + length(q)); match(t, /^[0-9]+/); v = substr(t, RSTART, RLENGTH); if ((v + 0) >= c) print } }' "$DIR/ring.jsonl" > "$DIR/ring.tmp"
		mv "$DIR/ring.tmp" "$DIR/ring.jsonl"
		tail -n 600 "$DIR/ring.jsonl" > "$DIR/ring.tmp" && mv "$DIR/ring.tmp" "$DIR/ring.jsonl"
	fi

	# 5) 合成对外 feed.json：{ts, since, geoip, events:[...], active:[...]}
	{
		printf '%s' '{"ts":' "$now" ',"since":' "$CUTOFF" ',"geoip":' "$GEO" ',"events":['
		first=1
		while IFS= read -r line; do
			[ -n "$line" ] || continue
			[ "$first" = 1 ] || printf ','
			printf '%s' "$line"
			first=0
		done < "$DIR/ring.jsonl"
		printf '],"active":'
		[ -s "$DIR/active.json" ] && cat "$DIR/active.json" || printf '[]'
		printf '}\n'
	} > "$DIR/feed.tmp"
	mv "$DIR/feed.tmp" "$DIR/feed.json"

	# 6) lifetime 稀疏落盘：每 5 分钟一次（首次启动 1 秒后即落一次基线），
	#    内容无变化时脚本自身跳过写盘
	last_flush=$(cat "$DIR/flushat" 2>/dev/null)
	[ -n "$last_flush" ] || last_flush=0
	if [ "$now" -gt "$last_flush" ] && [ $((now - last_flush)) -ge "$FLUSH_GAP" ] && [ -x /usr/bin/ace-atlas-lifetime.sh ]; then
		/usr/bin/ace-atlas-lifetime.sh flush >/dev/null 2>&1
		echo "$now" > "$DIR/flushat"
	fi

	sleep 1
done
