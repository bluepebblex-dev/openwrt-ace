#!/bin/sh
# ACE 流量采样：由 crond 每分钟调用一次，只写 /etc/ace/diag.db 的 traffic 表。
# 纯读 mihomo 控制接口 + 写 SQLite，不碰 TUN / 路由 / DNS / 防火墙。
#
# 为什么写「增量」而不是「累计」：mihomo 的 uploadTotal/downloadTotal 是内核
# 自启动起的累计值，内核重启会归零。若直接存累计，聚合时 MAX-MIN 会在重启点
# 算出一台“虚拟下载机”。这里每次和上一行比，倒退就当新纪元、增量取当前值，
# 后续 SQL 只需 SUM(delta) 即可，重启点天然正确。
#
# 累积行数：每分钟 1 行 × 400 天 ≈ 57 万行（约 14 MB），每次顺手删掉 400 天前
# 的行；年视图需要 365 天，留 400 天有余量。

DB=/etc/ace/diag.db
STATE=/etc/ace/state.json
APORT=$(uci -q get ace.main.api_port 2>/dev/null)
APORT=${APORT:-9090}
KEEP_SEC=34560000        # 400 天

[ -x /usr/bin/sqlite3 ] || exit 0

# 建表幂等；.timeout 让 diag_collect.sh 并发写时不至于立刻 SQLITE_BUSY。
sqlite3 -cmd '.timeout 2000' "$DB" \
  "CREATE TABLE IF NOT EXISTS traffic (ts INTEGER PRIMARY KEY, up_delta INTEGER NOT NULL, down_delta INTEGER NOT NULL, up_total INTEGER NOT NULL, down_total INTEGER NOT NULL);" \
  >/dev/null 2>&1 || exit 0

# 未连接时 mihomo 没在跑，wget 只会白等 2s；state.json 里没有 connected=true
# 就直接退出，避免写入 0 行污染曲线（曲线缺口由前端按 0 处理）。
grep -q '"connected"[[:space:]]*:[[:space:]]*true' "$STATE" 2>/dev/null || exit 0

conn=$(wget -q -T 2 -O- "http://127.0.0.1:$APORT/connections" 2>/dev/null) || exit 0
up=$(printf '%s' "$conn" | sed -n 's/.*"uploadTotal"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
down=$(printf '%s' "$conn" | sed -n 's/.*"downloadTotal"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
case "$up$down" in
	''|*[!0-9]*) exit 0 ;;
esac

# 上一次采样的累计值（sqlite3 -list 的分隔符是 |）。
last=$(sqlite3 -cmd '.timeout 2000' -noheader -list "$DB" \
  "SELECT up_total, down_total FROM traffic ORDER BY ts DESC LIMIT 1;" 2>/dev/null)
last_up=0
last_down=0
if [ -n "$last" ]; then
	last_up=${last%%|*}
	last_down=${last##*|}
fi

# shell 的 [ -ge ] 在 32 位 OpenWrt 上对 int64 会溢出，交给 awk（53 位精度足够）。
du=$(awk -v a="$up" -v b="$last_up" 'BEGIN { print (a >= b) ? a - b : a }')
dd=$(awk -v a="$down" -v b="$last_down" 'BEGIN { print (a >= b) ? a - b : a }')

ts=$(date +%s)
sqlite3 -cmd '.timeout 2000' "$DB" \
  "INSERT OR REPLACE INTO traffic VALUES ($ts, $du, $dd, $up, $down); DELETE FROM traffic WHERE ts < $ts - $KEEP_SEC;" \
  >/dev/null 2>&1

exit 0
