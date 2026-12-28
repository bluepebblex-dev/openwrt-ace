#!/usr/bin/env python3
"""OpenWrt 25.12 的 apk v3（ADB 容器）打包与自检工具，纯 Python，无第三方依赖。

格式依据 apk-tools 3 的公开结构（src/adb.h、src/adb.c、src/apk_adb.h、
src/app_mkpkg.c）：外层 "ADBd" + raw deflate，内层是 file header + ADB 块 +
若干 DATA 块。OpenWrt 25.12 起用 apk 取代 opkg，.apk 不是 tar.gz，因此
按此格式生成，产物未签名，本地安装需 apk add --allow-untrusted。

用法：
    python3 tools/apk_pack.py dump <包.apk>
    python3 tools/apk_pack.py check <包.apk>
"""

from __future__ import annotations

import hashlib
import struct
import sys
import zlib
from dataclasses import dataclass
from typing import Dict, List, Optional, Tuple

MAGIC_PACKAGE = 0x676B6370  # "pckg"
MAGIC_UNCOMPRESSED = 0x2E424441  # "ADB."

TYPE_INT = 0x10000000
TYPE_INT32 = 0x20000000
TYPE_INT64 = 0x30000000
TYPE_BLOB8 = 0x80000000
TYPE_BLOB16 = 0x90000000
TYPE_BLOB32 = 0xA0000000
TYPE_ARRAY = 0xD0000000
TYPE_OBJECT = 0xE0000000
TYPE_MASK = 0xF0000000
VALUE_MASK = 0x0FFFFFFF
VAL_NULL = 0

BLOCK_ADB = 0
BLOCK_DATA = 2
BLOCK_ALIGN = 8

# apk_version.h 的依赖比较位
DEP_EQUAL, DEP_LESS, DEP_GREATER = 1, 2, 4
DEP_ANY = DEP_EQUAL | DEP_LESS | DEP_GREATER
DEP_OPS = (
    (">=", DEP_GREATER | DEP_EQUAL),
    ("<=", DEP_LESS | DEP_GREATER),
    ("~=", DEP_LESS | DEP_GREATER),
    ("=", DEP_EQUAL),
    (">", DEP_GREATER),
    ("<", DEP_LESS),
)


def _pad8(n: int) -> int:
    return (n + 7) // 8 * 8


def _block(kind: int, payload: bytes) -> bytes:
    size = 4 + len(payload)
    if size > 0x3FFFFFFF:
        raise ValueError("adb 块超过非扩展格式上限")
    return struct.pack("<I", (kind << 30) | size) + payload + b"\0" * (_pad8(size) - size)


class Adb:
    """ADB 值流写入器：前 8 字节为 adb_hdr，值数据按需追加，槽数组由内向外写。"""

    def __init__(self, schema: int):
        self.schema = schema
        self.buf = bytearray(8)
        self.dedup: Dict[bytes, List[int]] = {}

    def _append(self, data: bytes, align: int, dedup: bool = True) -> int:
        if dedup:
            for off in self.dedup.get(data, ()):
                if off % align == 0:
                    return off
        self.buf += b"\0" * ((-len(self.buf)) % align)
        off = len(self.buf)
        self.buf += data
        if dedup:
            self.dedup.setdefault(bytes(data), []).append(off)
        return off

    def blob(self, data: bytes, dedup: bool = True) -> int:
        if not data:
            return VAL_NULL
        width, tag = (1, TYPE_BLOB8) if len(data) <= 0xFF else (
            (2, TYPE_BLOB16) if len(data) <= 0xFFFF else (4, TYPE_BLOB32)
        )
        off = self._append(len(data).to_bytes(width, "little") + data, width, dedup)
        return tag | off

    def patch_blob(self, tag: int, data: bytes) -> None:
        width = {TYPE_BLOB8: 1, TYPE_BLOB16: 2, TYPE_BLOB32: 4}.get(tag & TYPE_MASK, 0)
        if not width:
            raise ValueError("回填目标不是 blob")
        off = tag & VALUE_MASK
        start = off + width
        if len(data) != int.from_bytes(self.buf[off:start], "little"):
            raise ValueError("回填长度不匹配")
        self.buf[start:start + len(data)] = data

    def integer(self, value: int) -> int:
        if value < (1 << 28):
            return TYPE_INT | value
        if value < (1 << 32):
            return TYPE_INT32 | self._append(struct.pack("<I", value), 4)
        return TYPE_INT64 | self._append(struct.pack("<Q", value), 4)

    def text(self, value: str) -> int:
        return self.blob(value.encode("utf-8"))

    def _slots(self, slots: Dict[int, int], base: int) -> int:
        top = max((i for i, v in slots.items() if v != VAL_NULL), default=0)
        if not top:
            return VAL_NULL
        words = [top + 1] + [slots.get(i, VAL_NULL) for i in range(1, top + 1)]
        return base | self._append(struct.pack("<%dI" % len(words), *words), 4)

    def obj(self, slots: Dict[int, int]) -> int:
        return self._slots(slots, TYPE_OBJECT)

    def arr(self, items: List[int]) -> int:
        return self._slots({i + 1: v for i, v in enumerate(items)}, TYPE_ARRAY) if items else VAL_NULL

    def set_root(self, root: int) -> None:
        struct.pack_into("<I", self.buf, 4, root)

    def payload(self) -> bytes:
        return bytes(self.buf)


@dataclass
class Entry:
    """一个待打包的文件：安装根下的相对路径（不带前导 /）。"""

    path: str
    data: bytes = b""
    mode: int = 0o644
    mtime: int = 0
    user: str = "root"
    group: str = "root"
    link: Optional[str] = None

    @property
    def size(self) -> int:
        return len(self.link.encode("utf-8")) if self.link is not None else len(self.data)

    @property
    def target(self) -> Optional[bytes]:
        if self.link is None:
            return None
        return struct.pack("<H", 0o120000) + self.link.encode("utf-8")


@dataclass
class Scripts:
    pre_install: Optional[bytes] = None
    post_install: Optional[bytes] = None
    pre_deinstall: Optional[bytes] = None
    post_deinstall: Optional[bytes] = None
    pre_upgrade: Optional[bytes] = None
    post_upgrade: Optional[bytes] = None


def _dependency(adb: Adb, spec: str) -> int:
    name, op, version = spec.strip(), DEP_ANY, ""
    for token, bits in DEP_OPS:
        pos = spec.find(token)
        if pos > 0:
            name, version, op = spec[:pos].strip(), spec[pos + len(token):].strip(), bits
            break
    slots = {1: adb.text(name)}
    if op != DEP_ANY and version:
        slots[2] = adb.text(version)
        slots[3] = adb.integer(op)
    return adb.obj(slots)


def _dependencies(adb: Adb, specs: Optional[List[str]]) -> int:
    uniq = sorted({s.strip() for s in (specs or []) if s and s.strip()})
    return adb.arr([_dependency(adb, s) for s in uniq])


def pack_apk(
    name: str,
    version: str,
    arch: str,
    entries: List[Entry],
    *,
    description: str = "",
    license_: str = "",
    origin: str = "",
    maintainer: str = "",
    url: str = "",
    depends: Optional[List[str]] = None,
    provides: Optional[List[str]] = None,
    conffiles: Optional[List[str]] = None,
    scripts: Optional[Scripts] = None,
    level: int = 9,
) -> bytes:
    """生成一个标准 apk v3 包（未签名）。

    会自动补上 OpenWrt 25.12 的 apk 元数据文件：
      /lib/apk/packages/<name>.list             安装文件清单
      /lib/apk/packages/<name>.conffiles        配置文件路径（可选）
      /lib/apk/packages/<name>.conffiles_static 配置文件路径 + SHA256（可选）
    """
    pkg_dir = "lib/apk/packages"
    conf = sorted({p if p.startswith("/") else "/" + p for p in (conffiles or [])})
    all_paths = sorted("/" + e.path for e in entries if e.path != "%s/%s.list" % (pkg_dir, name))
    extras: List[Entry] = [Entry("%s/%s.list" % (pkg_dir, name),
                                 ("\n".join(all_paths) + "\n").encode("utf-8"))]
    if conf:
        extras.append(Entry("%s/%s.conffiles" % (pkg_dir, name),
                            ("\n".join(conf) + "\n").encode("utf-8")))
        static_lines = []
        for c in conf:
            hit = next((e for e in entries if "/" + e.path == c and e.link is None), None)
            if hit is not None:
                static_lines.append("%s %s" % (c, hashlib.sha256(hit.data).hexdigest()))
        if static_lines:
            extras.append(Entry("%s/%s.conffiles_static" % (pkg_dir, name),
                                ("\n".join(static_lines) + "\n").encode("utf-8")))
    files = list(entries) + extras

    adb = Adb(MAGIC_PACKAGE)
    info: Dict[int, int] = {1: adb.text(name), 2: adb.text(version), 5: adb.text(arch)}
    for idx, val in ((4, description), (6, license_), (7, origin),
                     (8, maintainer), (9, url)):
        if val:
            info[idx] = adb.text(val)
    if depends:
        info[15] = _dependencies(adb, depends)
    if provides:
        info[16] = _dependencies(adb, provides)
    info[12] = adb.integer(max(sum(len(e.data) for e in files if e.link is None), 1))
    # apk-tools 先写 20 字节零占位，对整段 ADB 载荷取 SHA256 前 20 字节作为
    # pkginfo 唯一 ID，再原地回填（绕过去重，避免影响内容相同的其他 blob）。
    hashes_tag = adb.blob(b"\0" * 20, dedup=False)
    info[3] = hashes_tag

    by_dir: Dict[str, List[Entry]] = {}
    dirs = {""}
    for e in files:
        parent = e.path.rsplit("/", 1)[0] if "/" in e.path else ""
        by_dir.setdefault(parent, []).append(e)
        parts = e.path.split("/")[:-1]
        for i in range(1, len(parts) + 1):
            dirs.add("/".join(parts[:i]))
    dir_names = sorted(dirs)
    dir_index = {d: i + 1 for i, d in enumerate(dir_names)}

    dir_values: List[int] = []
    file_indexes: Dict[str, Dict[str, int]] = {}
    for d in dir_names:
        entries_here = sorted(by_dir.get(d, []), key=lambda x: x.path.rsplit("/", 1)[-1])
        idx_by_name: Dict[str, int] = {}
        file_slots: List[int] = []
        for i, e in enumerate(entries_here, start=1):
            fname = e.path.rsplit("/", 1)[-1]
            idx_by_name[fname] = i
            acl = adb.obj({1: adb.integer(e.mode & 0o7777),
                           2: adb.text(e.user), 3: adb.text(e.group)})
            slot = {1: adb.text(fname), 2: acl,
                    3: adb.integer(e.size), 4: adb.integer(e.mtime)}
            if e.link is None:
                slot[5] = adb.blob(hashlib.sha256(e.data).digest())
            else:
                slot[6] = adb.blob(e.target)
            file_slots.append(adb.obj(slot))
        file_indexes[d] = idx_by_name
        dacl = adb.obj({1: adb.integer(0o755), 2: adb.text("root"), 3: adb.text("root")})
        dir_values.append(adb.obj({1: adb.text(d), 2: dacl, 3: adb.arr(file_slots)}))

    pkg_slots: Dict[int, int] = {
        1: adb.obj(info),
        2: adb.arr(dir_values),
    }
    if scripts:
        s = {}
        for idx, val in ((2, scripts.pre_install), (3, scripts.post_install),
                         (4, scripts.pre_deinstall), (5, scripts.post_deinstall),
                         (6, scripts.pre_upgrade), (7, scripts.post_upgrade)):
            if val:
                s[idx] = adb.blob(val)
        if s:
            pkg_slots[3] = adb.obj(s)
    adb.set_root(adb.obj(pkg_slots))

    payload = adb.payload()
    adb.patch_blob(hashes_tag, hashlib.sha256(payload).digest()[:20])
    payload = adb.payload()

    # DATA 块顺序必须与 paths 的目录/文件遍历顺序严格一致
    data_blocks: List[Tuple[int, int, bytes]] = []
    for d in dir_names:
        for e in sorted(by_dir.get(d, []), key=lambda x: x.path.rsplit("/", 1)[-1]):
            if e.link is None and e.data:
                data_blocks.append((dir_index[d], file_indexes[d][e.path.rsplit("/", 1)[-1]], e.data))

    inner = bytearray(struct.pack("<II", MAGIC_UNCOMPRESSED, adb.schema))
    inner += _block(BLOCK_ADB, payload)
    for pidx, fidx, content in data_blocks:
        inner += _block(BLOCK_DATA, struct.pack("<II", pidx, fidx) + content)
    compressor = zlib.compressobj(level, zlib.DEFLATED, -15)
    return b"ADBd" + compressor.compress(bytes(inner)) + compressor.flush()


def decompress(blob: bytes) -> bytes:
    if blob[:4] == b"ADBd":
        return zlib.decompressobj(-15).decompress(blob[4:])
    if blob[:4] == b"ADB.":
        return blob
    raise ValueError("不是 apk v3 容器（缺少 ADBd/ADB. 标记）")


def _read_tag(adb: bytes, off: int) -> Tuple[int, int, int]:
    """返回 (值标签, 值起始偏移, 下一个槽偏移)。"""
    tag = struct.unpack_from("<I", adb, off)[0]
    kind = tag & TYPE_MASK
    val = tag & VALUE_MASK
    if kind in (TYPE_BLOB8, TYPE_BLOB16, TYPE_BLOB32):
        width = {TYPE_BLOB8: 1, TYPE_BLOB16: 2, TYPE_BLOB32: 4}[kind]
        return tag, val + width, off + 4
    if kind == TYPE_INT32:
        return tag, val, off + 4
    if kind == TYPE_INT64:
        return tag, val, off + 4
    if kind in (TYPE_OBJECT, TYPE_ARRAY, TYPE_INT):
        return tag, val, off + 4
    return tag, val, off + 4


def _slots_of(adb: bytes, tag: int) -> List[int]:
    kind = tag & TYPE_MASK
    if kind not in (TYPE_OBJECT, TYPE_ARRAY):
        return []
    off = tag & VALUE_MASK
    count = struct.unpack_from("<I", adb, off)[0]
    # 槽数组第一个 u32 是 count（含自身在内），其后紧接 count-1 个槽值
    return [struct.unpack_from("<I", adb, off + 4 * i)[0]
            for i in range(1, min(count, 64))]


def _blob_of(adb: bytes, tag: int) -> bytes:
    kind = tag & TYPE_MASK
    if kind not in (TYPE_BLOB8, TYPE_BLOB16, TYPE_BLOB32):
        return b""
    width = {TYPE_BLOB8: 1, TYPE_BLOB16: 2, TYPE_BLOB32: 4}[kind]
    off = tag & VALUE_MASK
    n = int.from_bytes(adb[off:off + width], "little")
    return adb[off + width:off + width + n]


def check_apk(blob: bytes) -> List[str]:
    """检查容器头、块对齐、DATA 块清单与文件 hash 是否自洽。"""
    problems: List[str] = []
    try:
        inner = decompress(blob)
    except Exception as ex:
        return ["解压失败: %s" % ex]
    if len(inner) < 8 or struct.unpack_from("<I", inner, 0)[0] != MAGIC_UNCOMPRESSED:
        return ["缺少 ADB. 文件头"]
    schema = struct.unpack_from("<I", inner, 4)[0]
    if schema != MAGIC_PACKAGE:
        problems.append("schema 非 pckg: %r" % struct.pack("<I", schema))
    pos, adb_payload, data_blocks = 8, b"", []
    while pos + 4 <= len(inner):
        head = struct.unpack_from("<I", inner, pos)[0]
        kind, size = head >> 30, head & 0x3FFFFFFF
        if size < 4 or pos + _pad8(size) > len(inner):
            problems.append("偏移 %d 处块长度非法: %d" % (pos, size))
            break
        payload = inner[pos + 4:pos + size]
        if kind == BLOCK_ADB:
            adb_payload = payload
        elif kind == BLOCK_DATA:
            if len(payload) < 8:
                problems.append("DATA 块缺少 path_idx/file_idx")
            else:
                pidx, fidx = struct.unpack_from("<II", payload, 0)
                data_blocks.append((pidx, fidx, payload[8:]))
        pos += _pad8(size)
    if not adb_payload:
        return problems + ["缺少 ADB 块"]
    root = struct.unpack_from("<I", adb_payload, 4)[0]
    pkg = _slots_of(adb_payload, root)
    if len(pkg) < 2:
        return problems + ["ADB 根对象缺少 info/paths"]
    info = _slots_of(adb_payload, pkg[0])
    paths = _slots_of(adb_payload, pkg[1])
    if len(info) < 12:
        problems.append("pkginfo 字段不足")
    else:
        # hashes 是「把该字段 20 字节清零后的整段 ADB 载荷」的 SHA256 前 20 字节
        got = _blob_of(adb_payload, info[2])
        tag = info[2]
        kind = tag & TYPE_MASK
        width = {TYPE_BLOB8: 1, TYPE_BLOB16: 2, TYPE_BLOB32: 4}.get(kind, 0)
        hoff = (tag & VALUE_MASK) + width
        if width and hoff + 20 <= len(adb_payload) and got == adb_payload[hoff:hoff + 20]:
            zeroed = adb_payload[:hoff] + b"\0" * 20 + adb_payload[hoff + 20:]
            if got != hashlib.sha256(zeroed).digest()[:20]:
                problems.append("pkginfo hashes 与 ADB 载荷不匹配")
        else:
            problems.append("pkginfo hashes 字段异常")
    expected: List[Tuple[int, int, bytes]] = []
    for d_idx, dir_tag in enumerate(paths, start=1):
        dslots = _slots_of(adb_payload, dir_tag)
        if len(dslots) < 2:
            problems.append("目录 %d 字段不足" % d_idx)
            continue
        file_list_tag = dslots[2] if len(dslots) > 2 else VAL_NULL
        for f_idx, file_tag in enumerate(_slots_of(adb_payload, file_list_tag), start=1):
            fslots = _slots_of(adb_payload, file_tag)
            if len(fslots) < 4:
                problems.append("目录 %d 文件 %d 字段不足" % (d_idx, f_idx))
                continue
            digest = _blob_of(adb_payload, fslots[4] if len(fslots) > 4 else VAL_NULL)
            if digest:
                expected.append((d_idx, f_idx, digest))
    if len(expected) != len(data_blocks):
        problems.append("DATA 块数量 %d != 带 hash 的文件数 %d" % (len(data_blocks), len(expected)))
    else:
        for (ed, ef, digest), (gd, gf, content) in zip(expected, data_blocks):
            if (ed, ef) != (gd, gf):
                problems.append("DATA 块顺序错乱: 期望 (%d,%d) 实际 (%d,%d)" % (ed, ef, gd, gf))
                break
            if hashlib.sha256(content).digest() != digest:
                problems.append("DATA 块内容与 pkginfo hash 不符: (%d,%d)" % (ed, ef))
                break
    return problems


def summary(blob: bytes) -> str:
    inner = decompress(blob)
    # file header 8 字节 + 块头 4 字节之后是 ADB 载荷（adb_hdr 占前 8 字节）
    size = struct.unpack_from("<I", inner, 8)[0] & 0x3FFFFFFF
    adb = inner[12:12 + size - 4]
    root = struct.unpack_from("<I", adb, 4)[0]
    info = _slots_of(adb, _slots_of(adb, root)[0])
    name = _blob_of(adb, info[0]).decode("utf-8", "replace")
    version = _blob_of(adb, info[1]).decode("utf-8", "replace")
    arch = _blob_of(adb, info[4]).decode("utf-8", "replace")
    return "%s-%s (%s), %d 字节" % (name, version, arch, len(blob))


def main(argv: List[str]) -> int:
    if len(argv) < 3 or argv[1] not in ("check", "dump", "info"):
        print(__doc__)
        return 2
    blob = open(argv[2], "rb").read()
    if argv[1] == "info":
        print(summary(blob))
        return 0
    problems = check_apk(blob)
    if argv[1] == "dump":
        print(summary(blob))
        print("校验: %s" % ("通过" if not problems else "; ".join(problems)))
    for p in problems:
        print("✗", p)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
