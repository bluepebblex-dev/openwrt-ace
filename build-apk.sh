#!/bin/sh
# OpenWrt 25.12+ 的 apk v3 打包入口。
# 与 build-ipk.sh 共用同一份 staging、维护脚本与配置清单，一次同时产出
# apk（25.12+）与 ipk（24.10 及更早），保证两个格式装进去的内容完全一致。
set -e
cd "$(dirname "$0")"
exec ./build-ipk.sh "$@"
