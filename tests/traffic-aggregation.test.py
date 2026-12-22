#!/usr/bin/env python3
"""api_traffic 的桶生成逻辑单测。

从 ace.lua 里把 TRAFFIC_RANGES / traffic_buckets 原样抠出来，在 Lua 运行时里
执行（不依赖 LuCI），验证：
  1. 四种 range 的点数、跨度、桶间隔；
  2. Lua 生成的桶起点 epoch 与 SQL bucket_sql 对同一时间戳算出的值一致；
  3. 聚合 SQL 在不同 range 下跑通，空桶填零后区间总量守恒。

依赖：lupa（仅本地测试用，不进 ipk）。
用法：PYTHONPATH=/tmp/lua-check python3 tests/traffic-aggregation.test.py
"""
import os
import sqlite3
import sys
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LUA_FILE = os.path.join(ROOT, "files/usr/lib/lua/luci/controller/ace.lua")

# Lua os.date 与 SQLite localtime 都读系统 TZ；路由器上即系统时区。
os.environ.setdefault("TZ", "Asia/Shanghai")
time.tzset()

from lupa import LuaRuntime  # noqa: E402


def load_chunk():
    src = open(LUA_FILE, encoding="utf-8").read()
    start = src.index("local TRAFFIC_DB =")
    end = src.index("function api_traffic()")
    return src[start:end] + "\n_G.traffic_buckets = traffic_buckets\n_G.TRAFFIC_RANGES = TRAFFIC_RANGES\n"


def as_list(lua_table):
    return [lua_table[i] for i in range(1, len(lua_table) + 1)]


def main():
    lua = LuaRuntime(unpack_returned_tuples=True)
    lua.execute(load_chunk())
    buckets_fn = lua.globals().traffic_buckets
    ranges = lua.globals().TRAFFIC_RANGES
    now = 1797900000  # 固定时间，避免测试随时钟漂移

    expected = {"day": (145, 600), "week": (169, 3600), "month": (31, 86400)}
    for range_name, (want_n, want_step) in expected.items():
        starts = as_list(buckets_fn(range_name, now))
        assert len(starts) == want_n, f"{range_name}: 期望 {want_n} 点，实际 {len(starts)}"
        assert starts[1] - starts[0] == want_step, (
            f"{range_name}: 期望步长 {want_step}，实际 {starts[1] - starts[0]}"
        )

    year = as_list(buckets_fn("year", now))
    assert len(year) == 12 and len(set(year)) == 12, f"year 应有 12 个不同月初: {year}"

    # Lua 桶起点必须能被 SQL bucket_sql 对同一时间戳算出来（填零靠它匹配）。
    conn = sqlite3.connect(":memory:")
    probes = [now - 300, now - 180, now - 3600, now - 80000]  # 全在 day 范围内
    for range_name in ("day", "week", "month", "year"):
        bucket_sql = ranges[range_name]["bucket_sql"]
        starts = set(as_list(buckets_fn(range_name, now)))
        for ts in probes:
            # bucket_sql 里唯一的裸标识符就是列名 ts，字面量里没有连续的 "ts"。
            expr = bucket_sql.replace("ts", str(ts))
            sql_bucket = int(conn.execute(f"SELECT {expr}").fetchone()[0])
            assert sql_bucket in starts, (
                f"{range_name}: ts={ts} 的 SQL 桶 {sql_bucket} 不在 Lua 桶序列里"
            )
    print("ok 1/2 桶序列与 SQL 边界对齐")

    # 聚合 SQL 跑通 + 空桶填零 + 区间总量守恒。
    conn.execute(
        "CREATE TABLE traffic (ts INTEGER PRIMARY KEY, up_delta INTEGER, "
        "down_delta INTEGER, up_total INTEGER, down_total INTEGER)"
    )
    samples = [
        (now - 300, 100, 200, 100, 200),
        (now - 180, 50, 80, 150, 280),
        (now - 100000, 7, 9, 7, 9),  # day 范围外，不应计入
    ]
    conn.executemany("INSERT INTO traffic VALUES (?,?,?,?,?)", samples)
    for range_name in ("day", "week", "month", "year"):
        bucket_sql = ranges[range_name]["bucket_sql"]
        starts = as_list(buckets_fn(range_name, now))
        sql = (
            f"SELECT {bucket_sql} AS b, SUM(up_delta), SUM(down_delta) "
            "FROM traffic WHERE ts >= ? GROUP BY b ORDER BY b"
        )
        sums = {}
        for b, up, down in conn.execute(sql, (starts[0],)):
            sums[int(b)] = (up, down)
        buckets = [(ts, *sums.get(ts, (0, 0))) for ts in starts]
        # day 只覆盖 24h，第三个样本(now-100000)在范围外；其余 range 都覆盖它。
        want_up = 150 if range_name == "day" else 157
        want_down = 280 if range_name == "day" else 289
        assert sum(b[1] for b in buckets) == want_up, f"{range_name}: 区间上传总量错误"
        assert sum(b[2] for b in buckets) == want_down, f"{range_name}: 区间下载总量错误"
    print("ok 2/2 SQL 聚合与区间总量")

    print("ALL PASS")


if __name__ == "__main__":
    sys.exit(main())
