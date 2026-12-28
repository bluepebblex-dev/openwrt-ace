#!/bin/sh
# ACE Atlas 采集器（路由器侧，只读，不写闪存）
#
# 数据源：
#   - /proc/net/nf_conntrack：全屋每条连接的原始五元组 + 字节数
#   - dnsmasq logqueries 日志：域名 → IP 映射（由 /etc/config/dhcp 读取路径）
#   - /etc/ace/core/geoip.metadb：mihomo 自带 GeoIP（国家级，判定是否 CN）
#
# 输出 /tmp/ace-atlas/feed.json：环形缓冲最近 40 秒事件 + 当前活跃连接。
# 前端 2.5s 轮询一次，按 last_id 去重，因此后台标签页休眠也不会漏掉访问。
# 与隧道/防火墙/DNS 完全解耦：不修改任何网络配置，服务停掉即清理 /tmp 目录。

DIR=/tmp/ace-atlas
mkdir -p "$DIR"
LOG=$(uci -q get dhcp.@dnsmasq[0].logfacility 2>/dev/null)
[ -f "$LOG" ] || LOG=/tmp/bufanche-dns.log
[ -f "$DIR/dnsmap.tsv" ] || : > "$DIR/dnsmap.tsv"
[ -f "$DIR/state.tsv" ] || : > "$DIR/state.tsv"
[ -f "$DIR/dnsoff" ] || echo 0 > "$DIR/dnsoff"
[ -f "$DIR/ring.jsonl" ] || : > "$DIR/ring.jsonl"

# LAN 网段：从 br-lan 取，取不到退回 192.168.50（本项目的默认网段）。
LAN=$(ip -4 -o addr show dev br-lan 2>/dev/null | awk '{print $4}' | head -1)
case "$LAN" in
	*.*.*.*/*) LAN_PREFIX=${LAN%.*} ;;
	*) LAN_PREFIX=192.168.50 ;;
esac

# dnsmasq 日志文件可能因 logrotate 重置，偏移量回退到 0。
RING_SEC=40
WATCH_DNS=1
CUTOFF=0

while :; do
	now=$(date +%s)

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

	# 2) conntrack 快照 + DNS 映射 + 上次状态 → 新状态与事件
	: > "$DIR/state.new"
	: > "$DIR/events.tmp"
	{
		awk '{print "D " $0}' "$DIR/dnsmap.tsv" 2>/dev/null
		awk '{print "S " $0}' "$DIR/state.tsv" 2>/dev/null
		awk '{print "C " $0}' /proc/net/nf_conntrack 2>/dev/null
	} | awk -v TS="$now" -v LAN="$LAN_PREFIX" -v STATEOUT="$DIR/state.new" -v EVOUT="$DIR/events.tmp" -v ACTOUT="$DIR/active.json" -f /usr/share/ace/atlas/parse.awk

	mv "$DIR/state.new" "$DIR/state.tsv"
	[ -s "$DIR/events.tmp" ] && cat "$DIR/events.tmp" >> "$DIR/ring.jsonl"
	rm -f "$DIR/events.tmp"

	# 3) 裁剪环形缓冲：丢弃超过 RING_SEC 秒的事件，最多留 600 条
	CUTOFF=$((now - RING_SEC))
	if [ -s "$DIR/ring.jsonl" ]; then
		awk -v c="$CUTOFF" '{ q = "\"t\":"; p = index($0, q); if (p > 0) { t = substr($0, p + length(q)); match(t, /^[0-9]+/); v = substr(t, RSTART, RLENGTH); if ((v + 0) >= c) print } }' "$DIR/ring.jsonl" > "$DIR/ring.tmp"
		mv "$DIR/ring.tmp" "$DIR/ring.jsonl"
		tail -n 600 "$DIR/ring.jsonl" > "$DIR/ring.tmp" && mv "$DIR/ring.tmp" "$DIR/ring.jsonl"
	fi

	# 4) 合成对外 feed.json：{ts, since, events:[...], active:[...]}
	{
		printf '%s' '{"ts":' "$now" ',"since":' "$CUTOFF" ',"events":['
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

	sleep 1
done
