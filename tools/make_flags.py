#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""生成 tools/flags_data.js.txt：cc -> PNG data URI（内嵌进详情页，替代国旗 emoji）。

为什么用图不用 emoji：🇨🇳 是区域指示符，部分安卓默认浏览器没有国旗字形，
会渲染成两个豆腐块方框（2026-12-29 Ace 手机实测）。PNG 不依赖字体。

数据源：https://flagcdn.com/w80/{cc}.png（w80 宽 80px，3x 屏约 26 CSS px 清晰）
输出：var FLAGS = {"cn":"data:image/png;base64,...", ...};
"""
import base64
import concurrent.futures
import io
import os
import re
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
CACHE = os.environ.get("FLAGS_CACHE", "/tmp/flags80")
OUT = os.path.join(HERE, "flags_data.js.txt")
SRC = os.path.join(HERE, "make_atlas_detail.py")


def codes():
    s = io.open(SRC, encoding="utf-8").read()
    m = re.search(r"^CC = \{(.*?)^\}", s, re.M | re.S)
    ns = {}
    exec("CC = {" + m.group(1) + "}", ns)
    return sorted(k for k in ns["CC"] if k != "AQ")


def fetch(cc):
    cc = cc.lower()
    p = os.path.join(CACHE, cc + ".png")
    if os.path.exists(p) and os.path.getsize(p) > 100:
        return cc, p
    os.makedirs(CACHE, exist_ok=True)
    err = None
    for _ in range(3):
        try:
            req = urllib.request.Request(
                "https://flagcdn.com/w80/%s.png" % cc,
                headers={"User-Agent": "Mozilla/5.0"})
            with urllib.request.urlopen(req, timeout=20) as r:
                b = r.read()
            with open(p, "wb") as f:
                f.write(b)
            return cc, p
        except Exception as e:  # noqa: BLE001
            err = e
    return cc, err


def main():
    allc = codes()
    got, missing = {}, []
    with concurrent.futures.ThreadPoolExecutor(12) as ex:
        for cc, p in ex.map(fetch, allc):
            if isinstance(p, str):
                got[cc] = p
            else:
                missing.append((cc, str(p)))
    if missing:
        print("WARN 下载失败:", missing)
    lines = []
    total = 0
    for cc in sorted(got):
        b = io.open(got[cc], "rb").read()
        total += len(b)
        lines.append('"%s":"data:image/png;base64,%s"'
                     % (cc, base64.b64encode(b).decode("ascii")))
    js = "var FLAGS = {\n" + ",\n".join(lines) + "\n};\n"
    io.open(OUT, "w", encoding="utf-8").write(js)
    print("flags:", len(lines), "png bytes:", total, "js bytes:", len(js), "->", OUT)


if __name__ == "__main__":
    main()
