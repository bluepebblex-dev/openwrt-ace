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

# OpenWrt 包架构 → Go 目标架构。默认按 ARCH 推导，GOARCH= 可显式覆盖。
case "$ARCH" in
	aarch64*)              DEFAULT_GOARCH=arm64 ;;
	x86_64*)               DEFAULT_GOARCH=amd64 ;;
	i386*|i486*|i686*)     DEFAULT_GOARCH=386 ;;
	arm_*|arm*)            DEFAULT_GOARCH=arm ;;
	riscv64*)              DEFAULT_GOARCH=riscv64 ;;
	mips64el*|mips64le*)   DEFAULT_GOARCH=mips64le ;;
	mips64*)               DEFAULT_GOARCH=mips64 ;;
	mipsel*|mipsle*)       DEFAULT_GOARCH=mipsle ;;
	mips*)                 DEFAULT_GOARCH=mips ;;
	*)                     DEFAULT_GOARCH= ;;
esac
GOARCH=${GOARCH:-$DEFAULT_GOARCH}
if [ -z "$GOARCH" ]; then
	echo "未知架构 ARCH=$ARCH，请显式指定 GOARCH（如 GOARCH=amd64）" >&2
	exit 1
fi

# 交叉编译需要 go 工具链；默认取 PATH 里的 go，可用 GO= 覆盖。
GO=${GO:-$(command -v go 2>/dev/null || echo go)}

echo "==> 引擎 (linux/$GOARCH)"
mkdir -p "$STAGE/bin"
if command -v "$GO" >/dev/null 2>&1 && [ -d "$SRC" ]; then
	(cd "$SRC" && GOOS=linux GOARCH="$GOARCH" CGO_ENABLED=0 "$GO" build \
		-ldflags "-s -w -X main.version=$VER" -o "$STAGE/bin/ace-engine" .)
elif [ -n "${ACE_ENGINE_BIN:-}" ] && [ -f "$ACE_ENGINE_BIN" ]; then
	cp "$ACE_ENGINE_BIN" "$STAGE/bin/ace-engine"
	echo "==> 使用 ACE_ENGINE_BIN=$ACE_ENGINE_BIN"
else
	# 没有 Go 工具链时复用 dist/ 里现有 ipk 的引擎二进制，保证 apk 与 ipk
	# 装的是同一份引擎，不需要为了重新打包再装一遍 Go。
	# 只复用同架构的包——跨架构复用会把 arm64 引擎打进 x86_64 包。
	EXISTING=$(ls -t "$DIST"/ace_*_"$ARCH".ipk 2>/dev/null | head -1)
	if [ -z "$EXISTING" ]; then
		echo "未找到 go 工具链，也没有可复用的 dist/ace_*_${ARCH}.ipk；请安装 Go，或指定 ACE_ENGINE_BIN" >&2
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
# 链路地球采集器（procd 随 ace 启停，只读 conntrack + dnsmasq 日志）
cp files/usr/bin/ace-atlas-collect.sh "$STAGE/ace/usr/bin/ace-atlas-collect.sh"
# 地球详情页 lifetime 落盘脚本（采集器每 5 分钟调，写 /etc/ace/atlas/lifetime.tsv）
cp files/usr/bin/ace-atlas-lifetime.sh "$STAGE/ace/usr/bin/ace-atlas-lifetime.sh"
mkdir -p "$STAGE/ace/usr/share/ace/atlas" "$STAGE/ace/lib/upgrade/keep.d"
cp files/usr/share/ace/atlas/parse.awk "$STAGE/ace/usr/share/ace/atlas/parse.awk"
# 地球攻略白名单 + 文案 + 官网（控制器校验用码，详情页生成器取 名称/hook/url）
cp files/usr/share/ace/atlas/quests.tsv "$STAGE/ace/usr/share/ace/atlas/quests.tsv"
# 足迹回顾：249 国 × 8 栏文本（吃/喝/玩/历史/文化/艺术/景点/冷知识），生成器注入详情页
cp files/usr/share/ace/atlas/footprints.tsv "$STAGE/ace/usr/share/ace/atlas/footprints.tsv"
cp files/usr/share/ace/atlas/footprints_urls.json "$STAGE/ace/usr/share/ace/atlas/footprints_urls.json"
# 用户数据保留：/etc/ace 下（state.json / diag.db / atlas/lifetime.tsv / atlas/gt.db）
# 不在包内、opkg 升级不碰；sysupgrade 靠 keep.d 整目录保留，固件升级也不丢。
cp files/lib/upgrade/keep.d/ace "$STAGE/ace/lib/upgrade/keep.d/ace"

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
