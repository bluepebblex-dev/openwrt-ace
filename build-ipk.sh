#!/bin/sh
# 生成 ace（引擎 + 服务）与 luci-app-ace（界面）两套包，按系统版本双格式输出：
#   ipk —— OpenWrt 24.10 及更早（opkg）
#   apk —— OpenWrt 25.12 起（apk v3 / ADB 容器）
# 不依赖 OpenWrt SDK；打包元数据统一由 tools/build_packages.py 生成。
set -e

cd "$(dirname "$0")"
ROOT=$(pwd)
SRC=${ACE_SRC:-$ROOT/engine}
ARCH=${ARCH:-aarch64_cortex-a53}
VER=${VER:-1.0.0}
DIST=$ROOT/dist
STAGE=$ROOT/build

# 交叉编译需要 go 工具链；默认取 PATH 里的 go，可用 GO= 覆盖。
GO=${GO:-$(command -v go 2>/dev/null || echo go)}

echo "==> 引擎 (linux/arm64)"
mkdir -p "$STAGE/bin"
if command -v "$GO" >/dev/null 2>&1 && [ -d "$SRC" ]; then
	(cd "$SRC" && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 "$GO" build \
		-ldflags "-s -w -X main.version=$VER" -o "$STAGE/bin/ace-engine" .)
elif [ -n "${ACE_ENGINE_BIN:-}" ] && [ -f "$ACE_ENGINE_BIN" ]; then
	cp "$ACE_ENGINE_BIN" "$STAGE/bin/ace-engine"
	echo "==> 使用 ACE_ENGINE_BIN=$ACE_ENGINE_BIN"
else
	# 没有 Go 工具链时复用 dist/ 里现有 ipk 的引擎二进制，保证 apk 与 ipk
	# 装的是同一份引擎，不需要为了重新打包再装一遍 Go。
	EXISTING=$(ls -t "$DIST"/ace_*.ipk 2>/dev/null | head -1)
	if [ -z "$EXISTING" ]; then
		echo "未找到 go 工具链，也没有可复用的 dist/ace_*.ipk；请安装 Go 或指定 ACE_ENGINE_BIN" >&2
		exit 1
	fi
	python3 - "$EXISTING" "$STAGE/bin/ace-engine" <<'PYEX'
import io, sys, tarfile
src, dst = sys.argv[1:3]
with tarfile.open(src, "r:gz") as outer:
    data = outer.extractfile("./data.tar.gz").read()
with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as inner:
    with open(dst, "wb") as out, inner.extractfile("./usr/bin/ace-engine") as fh:
        out.write(fh.read())
PYEX
	echo "==> 复用 $(basename "$EXISTING") 内的 ace-engine（本机无 go 工具链）"
fi

echo "==> 打包"
rm -rf "$DIST" "$STAGE/ace" "$STAGE/luci"
mkdir -p "$DIST" "$STAGE/ace" "$STAGE/luci"

# --- ace ---
mkdir -p "$STAGE/ace/usr/bin" "$STAGE/ace/etc/init.d" "$STAGE/ace/etc/config" \
	"$STAGE/ace/usr/share/ace"
cp "$STAGE/bin/ace-engine" "$STAGE/ace/usr/bin/ace-engine"
cp files/etc/init.d/ace "$STAGE/ace/etc/init.d/ace"
cp files/etc/config/ace "$STAGE/ace/etc/config/ace"
cp files/usr/share/ace/run.sh "$STAGE/ace/usr/share/ace/run.sh"
# 流量采样脚本（crond 每分钟调，写 /etc/ace/diag.db 的 traffic 表）
cp files/usr/bin/ace-traffic-sample.sh "$STAGE/ace/usr/bin/ace-traffic-sample.sh"

# --- luci-app-ace ---
mkdir -p "$STAGE/luci/usr/lib/lua/luci/controller" "$STAGE/luci/usr/lib/lua/luci/view/ace" \
	"$STAGE/luci/usr/share/rpcd/acl.d"
cp files/usr/lib/lua/luci/controller/ace.lua "$STAGE/luci/usr/lib/lua/luci/controller/"
cp files/usr/lib/lua/luci/view/ace/*.htm "$STAGE/luci/usr/lib/lua/luci/view/ace/"
# 缺这个 ACL，LuCI 24.10 的 CBI 页面会直接报
# 「Insufficient permissions to read UCI configuration.」，整个设置页空白。
cp files/usr/share/rpcd/acl.d/luci-app-ace.json "$STAGE/luci/usr/share/rpcd/acl.d/"

python3 "$ROOT/tools/build_packages.py" "$ROOT" "$STAGE" "$DIST" "$ARCH" "$VER"

echo
echo "==> checksums"
# 发布用：只写文件名（不带 dist/ 前缀），保证下载目录里 shasum -c 直接通过。
# 用 python3 而不是 shasum/sha256sum——两者在不同发行版上名字和选项都不一致。
(cd "$DIST" && python3 - <<'PYCHK'
import glob, hashlib
lines = []
for f in sorted(glob.glob("*.ipk") + glob.glob("*.apk")):
    h = hashlib.sha256(open(f, "rb").read()).hexdigest()
    lines.append("%s  %s" % (h, f))
    print("  %s  %s" % (h, f))
open("checksums.txt", "w").write("\n".join(lines) + "\n")
PYCHK
)

echo
echo "产物："
ls -la "$DIST"
