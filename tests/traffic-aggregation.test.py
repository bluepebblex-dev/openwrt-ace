#!/usr/bin/env python3
"""api_traffic 格子聚合单测（lupa 执行从 ace.lua 抠出的纯函数）。

验证：
  1. 四档格子数量与边界（日=本月每天、周=近12周、月=12月、年=近5年）；
  2. Lua 格子起点 epoch 与 SQL bucket_sql 对同时间戳算出的值一致；
  3. 聚合 SQL 跑通、空桶填零、区间总量守恒；
  4. 周档 label 是日期范围，part 落位正确。

用法：PYTHONPATH=/tmp/lua-check python3 tests/traffic-aggregation.test.py
"""
import os
import sqlite3
import sys
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LUA_FILE = os.path.join(ROOT, "files/usr/lib/lua/luci/controller/ace.lua")

os.environ.setdefault("TZ", "Asia/Shanghai")
time.tzset()

from lupa import LuaRuntime  # noqa: E402


def load_chunk():
    src = open(LUA_FILE, encoding="utf-8").read()
    start = src.index("local TRAFFIC_DB =")
    end = src.index("function api_traffic()")
    return (src[start:end] +
            "\n_G.traffic_buckets = traffic_buckets\n"
            "_G.traffic_label = traffic_label\n"
            "_G.TRAFFIC_GRID = TRAFFIC_GRID\n")


def as_list(t):
    return [t[i] for i in range(1, len(t) + 1)]


def main():
    lua = LuaRuntime(unpack_returned_tuples=True)
    lua.execute(load_chunk())
    buckets, label = lua.globals().traffic_buckets, lua.globals().traffic_label
    grid = lua.globals().TRAFFIC_GRID
    # 固定 2026-12-22 中午，避免测试随时钟漂移
    now = int(time.mktime(time.strptime("2026-12-22 12:00:00", "%Y-%m-%d %H:%M:%S")))

    # 1) 格子序列
    db = as_list(buckets("day", now))
    assert len(db) == 31, f"day 应 31 格，实际 {len(db)}"
    assert db[0] == int(time.mktime(time.strptime("2026-12-01 00:00:00", "%Y-%m-%d %H:%M:%S")))
    assert db[-1] == int(time.mktime(time.strptime("2026-12-31 00:00:00", "%Y-%m-%d %H:%M:%S")))

    wk = as_list(buckets("week", now))
    assert len(wk) == 12, f"week 应 12 格，实际 {len(wk)}"
    assert all(wk[i + 1] - wk[i] == 7 * 86400 for i in range(11)), "week 步长应 7 天"
    assert time.strftime("%w", time.localtime(wk[-1])) == "1", "week 末格应是周一"

    mo = as_list(buckets("month", now))
    assert len(mo) == 12 and mo[0] == int(time.mktime(time.strptime("2026-01-01 00:00:00", "%Y-%m-%d %H:%M:%S")))
    yr = as_list(buckets("year", now))
    assert len(yr) == 5 and time.localtime(yr[0]).tm_year == 2022 and time.localtime(yr[-1]).tm_year == 2026
    print("ok 1/4 格子序列")

    # 2) Lua 起点与 SQL 桶边界一致
    conn = sqlite3.connect(":memory:")
    probes_by_range = {
        "day": [now - 300, now - 3600, now - 4 * 86400],          # 本月内
        "week": [now - 300, now - 3600, now - 4 * 86400, now - 40 * 86400],
        "month": [now - 300, now - 3600, now - 40 * 86400],
        "year": [now - 300, now - 40 * 86400],
    }
    for r in ("day", "week", "month", "year"):
        probes = probes_by_range[r]
        sql_expr = grid[r]["bucket_sql"]
        starts = set(as_list(buckets(r, now)))
        for ts in probes:
            expr = sql_expr.replace("ts", str(ts))
            got = int(conn.execute(f"SELECT {expr}").fetchone()[0])
            assert got in starts, f"{r}: ts={ts} 的桶 {got} 不在格子序列"
    print("ok 2/4 SQL 边界对齐")

    # 3) 聚合 SQL + 填零 + 总量守恒
    conn.execute("CREATE TABLE traffic (ts INTEGER PRIMARY KEY, up_delta INTEGER, "
                 "down_delta INTEGER, up_total INTEGER, down_total INTEGER)")
    samples = [
        (now - 300, 100, 200, 100, 200),
        (now - 180, 50, 80, 150, 280),
        (now - 400 * 86400, 7, 9, 7, 9),  # 400 天前，所有档都在范围外
    ]
    conn.executemany("INSERT INTO traffic VALUES (?,?,?,?,?)", samples)
    for r in ("day", "week", "month", "year"):
        starts = as_list(buckets(r, now))
        sql = (f"SELECT {grid[r]['bucket_sql']} AS b, SUM(up_delta), SUM(down_delta) "
               "FROM traffic WHERE ts >= ? GROUP BY b ORDER BY b")
        sums = {int(b): (u, d) for b, u, d in conn.execute(sql, (starts[0] - 7 * 86400,))}
        cells = [(ts, *sums.get(ts, (0, 0))) for ts in starts]
        # 只有年档(近5年)含 400 天前的样本；月档是本年 1-12 月，不含。
        in_range = (r == "year")
        want_up = 150 + (7 if in_range else 0)
        want_down = 280 + (9 if in_range else 0)
        assert sum(c[1] for c in cells) == want_up, f"{r} 上传总量错"
        assert sum(c[2] for c in cells) == want_down, f"{r} 下载总量错"
    print("ok 3/4 聚合与总量")

    # 4) label 与周档 parts 落位
    assert label("day", db[0]) == "12/01"
    assert label("month", mo[0]) == "01月"
    assert label("year", yr[-1]) == "2026"
    wl = label("week", wk[-1])
    assert "-" in wl, f"周 label 应是日期范围，实际 {wl}"
    dsql = (f"SELECT {grid['day']['bucket_sql']} AS b, SUM(down_delta) "
            "FROM traffic WHERE ts >= ? GROUP BY b ORDER BY b")
    day_sums = {int(b): d for b, d in conn.execute(dsql, (wk[-1] - 2 * 86400,))}
    parts = [day_sums.get(wk[-1] + k * 86400, 0) for k in range(7)]
    assert sum(parts) == 280, f"周 7 天分布之和应等于该周下载量，实际 {parts}"
    print("ok 4/4 label 与周分布")

    print("ALL PASS")


if __name__ == "__main__":
    sys.exit(main())
