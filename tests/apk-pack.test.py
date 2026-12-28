#!/usr/bin/env python3
"""tools/apk_pack.py 单测：apk v3（ADB）打包结构、元数据与自检。

用法：python3 tests/apk-pack.test.py
"""
import os
import struct
import sys
import unittest
import zlib

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "tools"))
import apk_pack as apk  # noqa: E402


def build_sample():
    entries = [
        apk.Entry("usr/bin/ace-engine", b"ELF-BINARY", mode=0o755),
        apk.Entry("etc/config/ace", b"config 'ace'\n", mode=0o644),
    ]
    return apk.pack_apk(
        name="ace",
        version="1.30.1-r1",
        arch="aarch64_cortex-a53",
        entries=entries,
        description="ACE engine",
        license_="MIT",
        depends=["libc"],
        provides=["ace-any"],
        conffiles=["/etc/config/ace"],
        scripts=apk.Scripts(
            post_install=b"#!/bin/sh\necho post-install\n",
            pre_deinstall=b"#!/bin/sh\necho pre-deinstall\n",
        ),
    )


def read_blocks(blob):
    inner = apk.decompress(blob)
    pos, out = 8, []
    while pos + 4 <= len(inner):
        head = struct.unpack_from("<I", inner, pos)[0]
        kind, size = head >> 30, head & 0x3FFFFFFF
        assert size >= 4 and pos + ((size + 7) // 8 * 8) <= len(inner)
        out.append((kind, inner[pos + 4:pos + size]))
        pos += (size + 7) // 8 * 8
    return out


class ApkPackTest(unittest.TestCase):
    def test_container_and_check(self):
        blob = build_sample()
        self.assertEqual(blob[:4], b"ADBd")
        self.assertEqual(apk.check_apk(blob), [])
        self.assertEqual(apk.summary(blob), "ace-1.30.1-r1 (aarch64_cortex-a53), %d 字节" % len(blob))

    def test_metadata_and_apk_files(self):
        blocks = read_blocks(build_sample())
        payloads = [p for kind, p in blocks if kind == apk.BLOCK_ADB]
        self.assertTrue(payloads)
        adb = payloads[0]
        root = struct.unpack_from("<I", adb, 4)[0]
        pkg = apk._slots_of(adb, root)
        info = apk._slots_of(adb, pkg[0])
        self.assertEqual(apk._blob_of(adb, info[0]), b"ace")
        self.assertEqual(apk._blob_of(adb, info[1]), b"1.30.1-r1")
        self.assertEqual(apk._blob_of(adb, info[4]), b"aarch64_cortex-a53")
        deps = apk._slots_of(adb, info[14])
        self.assertEqual(apk._blob_of(adb, apk._slots_of(adb, deps[0])[0]), b"libc")
        scripts = apk._slots_of(adb, pkg[2])
        self.assertIn(b"post-install", apk._blob_of(adb, scripts[2]))
        self.assertIn(b"pre-deinstall", apk._blob_of(adb, scripts[3]))
        data = [p[8:] for kind, p in blocks if kind == apk.BLOCK_DATA]
        joined = b"".join(data)
        # .list 只列包内业务文件；.conffiles_static 带每个配置文件的 sha256
        self.assertIn(b"/usr/bin/ace-engine\n", joined)
        self.assertIn(b"/etc/config/ace\n", joined)
        self.assertRegex(joined, rb"/etc/config/ace [0-9a-f]{64}\n")

    def test_detect_corruption(self):
        inner = bytearray(apk.decompress(build_sample()))
        # 翻转内层 DATA 块中的一个字节后重新压缩，哈希自检必须报错
        pos = inner.find(b"ELF-BINARY")
        self.assertGreater(pos, 0)
        inner[pos] ^= 0xFF
        co = zlib.compressobj(9, zlib.DEFLATED, -15)
        tampered = b"ADBd" + co.compress(bytes(inner)) + co.flush()
        self.assertTrue(apk.check_apk(tampered))

    def test_bad_container(self):
        self.assertTrue(apk.check_apk(b"not-an-apk"))


if __name__ == "__main__":
    unittest.main(verbosity=2)
