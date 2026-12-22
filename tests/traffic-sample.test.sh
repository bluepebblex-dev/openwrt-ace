#!/bin/sh
# ace-traffic-sample.sh 的本地行为测试：用 stub 顶掉 uci/wget，在临时目录里
# 建假 DB / state.json，验证「未连接不写 / 首次落总量 / 增量 / 内核重启归零 / 过期清理」。
# 用法：sh tests/traffic-sample.test.sh
set -eu

SRC=$(cd "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin" "$TMP/etc/ace"
STUB=$TMP/bin
DB=$TMP/etc/ace/diag.db

cat > "$STUB/uci" <<'EOF'
#!/bin/sh
[ "$3" = "ace.main.api_port" ] && echo 9090
exit 0
EOF
cat > "$STUB/wget" <<'EOF'
#!/bin/sh
[ -n "${MOCK_FAIL:-}" ] && exit 1
cat "${MOCK_CONN:-/dev/null}"
EOF
chmod +x "$STUB/uci" "$STUB/wget"

# 脚本里的绝对路径换成临时路径（只改变量赋值，不动逻辑）
sed -e "s|^DB=/etc/ace/diag.db|DB=$DB|" \
    -e "s|^STATE=/etc/ace/state.json|STATE=$TMP/etc/ace/state.json|" \
    "$SRC/files/usr/bin/ace-traffic-sample.sh" > "$TMP/sample.sh"
chmod +x "$TMP/sample.sh"

export PATH="$STUB:$PATH"
fail() { echo "FAIL: $1" >&2; exit 1; }
rows() { sqlite3 -noheader -list "$DB" "SELECT ts,up_delta,down_delta,up_total,down_total FROM traffic ORDER BY ts;" 2>/dev/null || true; }
reset() { sqlite3 "$DB" "DELETE FROM traffic;" 2>/dev/null || true; : > "$TMP/mock.json"; }
set_conn() { printf '{"uploadTotal":%s,"downloadTotal":%s}' "$1" "$2" > "$TMP/mock.json"; export MOCK_CONN="$TMP/mock.json"; unset MOCK_FAIL; }
connected() { printf '{"connected":%s}' "$1" > "$TMP/etc/ace/state.json"; }
# 造一行“上次采样”：ts 为 now - age 秒
baseline() { sqlite3 "$DB" "INSERT INTO traffic VALUES ($(($(date +%s)-$3)), $1, $2, $1, $2);"; }
last() { rows | tail -1; }

# 1) 未连接：脚本退出且不写流量行
reset; connected false; set_conn 100 200
"$TMP/sample.sh"
[ -z "$(rows)" ] || fail "未连接时不应写入流量行"
echo "ok 1/5 未连接不写"

# 2) 首次采样：delta 等于总量
reset; connected true; set_conn 1000 2000
"$TMP/sample.sh"
last | grep -q '|1000|2000|1000|2000' || fail "首次采样 delta 应等于总量: $(last)"
echo "ok 2/5 首次落总量"

# 3) 有上次采样时只写增量
reset; connected true; baseline 1000 2000 60; set_conn 1500 2600
"$TMP/sample.sh"
last | grep -q '|500|600|1500|2600' || fail "应写增量 500/600: $(last)"
echo "ok 3/5 增量计算"

# 4) 内核重启累计归零：delta 取当前值，不能为负
reset; connected true; baseline 5000 9000 60; set_conn 300 400
"$TMP/sample.sh"
last | grep -q '|300|400|300|400' || fail "归零后 delta 应取当前值: $(last)"
last | grep -q -- '-' && fail "delta 不应为负: $(last)"
echo "ok 4/5 内核重启归零"

# 5) 400 天前的行被清理
reset; connected true
sqlite3 "$DB" "INSERT INTO traffic VALUES ($(($(date +%s)-34560001)), 9, 9, 9, 9);"
set_conn 310 410
"$TMP/sample.sh"
rows | grep -q '|9|9|9|9' && fail "400 天前的行应被删除"
echo "ok 5/5 过期清理"

echo "ALL PASS"
