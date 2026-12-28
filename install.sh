#!/bin/sh
# 把 dist/ 下与路由器系统匹配的包传到路由器并安装：
#   OpenWrt 25.12+（apk） → *.apk
#   OpenWrt 24.10 及更早（opkg） → *.ipk
# 用法：ACE_SSH_PASS=路由器密码 ./install.sh [路由器IP]
set -e
cd "$(dirname "$0")"
HOST=${1:-192.168.1.1}
export ACE_HOST="$HOST"
[ -n "${ACE_SSH_PASS:-}" ] || { echo "请先 export ACE_SSH_PASS=你的路由器密码"; exit 1; }

echo "==> 检测路由器包管理器"
PM=$(./tools/osh.exp "if command -v apk >/dev/null 2>&1; then echo PM_APK; else echo PM_OPKG; fi" | tr -d '\r' | grep -o 'PM_APK\|PM_OPKG' | head -1)
[ -n "$PM" ] || { echo "无法识别路由器包管理器，请确认 SSH 可连"; exit 1; }

if [ "$PM" = "PM_APK" ]; then
	S=$(ls -t dist/ace-*.apk 2>/dev/null | head -1)
	L=$(ls -t dist/luci-app-ace-*.apk 2>/dev/null | head -1)
	[ -n "$S" ] && [ -n "$L" ] || { echo "dist/ 里没有 apk，先跑 ./build-ipk.sh"; exit 1; }
	echo "==> 上传（OpenWrt 25.12+ / apk）"
	./tools/oscp.exp "$S" /tmp/ace.apk
	./tools/oscp.exp "$L" /tmp/luci-app-ace.apk
	echo "==> 安装"
	./tools/osh.exp "apk add --allow-untrusted /tmp/ace.apk /tmp/luci-app-ace.apk 2>&1 | tail -20; echo '--- 校验 ---'; apk info -e ace; apk info -e luci-app-ace; ls -la /usr/bin/ace-engine /etc/init.d/ace /usr/lib/lua/luci/controller/ace.lua"
else
	S=$(ls -t dist/ace_*.ipk 2>/dev/null | head -1)
	L=$(ls -t dist/luci-app-ace_*.ipk 2>/dev/null | head -1)
	[ -n "$S" ] && [ -n "$L" ] || { echo "dist/ 里没有 ipk，先跑 ./build-ipk.sh"; exit 1; }
	echo "==> 上传（OpenWrt 24.10 及更早 / opkg）"
	./tools/oscp.exp "$S" /tmp/ace.ipk
	./tools/oscp.exp "$L" /tmp/luci-app-ace.ipk
	echo "==> 安装"
	./tools/osh.exp "opkg install /tmp/ace.ipk /tmp/luci-app-ace.ipk 2>&1 | tail -20; echo '--- 校验 ---'; opkg list-installed | grep -E '^(ace|luci-app-ace)'; ls -la /usr/bin/ace-engine /etc/init.d/ace /usr/lib/lua/luci/controller/ace.lua"
fi

echo "==> 完成。打开 http://$HOST/cgi-bin/luci/admin/services/ace"
