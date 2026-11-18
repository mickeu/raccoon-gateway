#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""pack_app.py — 把未签名 .app 打成 zip（STORED 流式写，内存友好）+ 输出 SHA-256。

用法：python3 scripts/pack_app.py out/RaccoonGateway.app <输出.zip>
"""
import hashlib
import os
import shutil
import sys
import zipfile

CHUNK = 1024 * 1024


def add_dir(zf, root):
    for dirpath, dirnames, files in os.walk(root):
        dirnames.sort()
        for name in sorted(files):
            full = os.path.join(dirpath, name)
            arc = os.path.relpath(full, os.path.dirname(root))
            info = zipfile.ZipInfo(arc)
            info.compress_type = zipfile.ZIP_STORED
            info.external_attr = (0o755 if os.access(full, os.X_OK) else 0o644) << 16
            with open(full, "rb") as src, zf.open(info, "w") as dst:
                shutil.copyfileobj(src, dst, CHUNK)


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(CHUNK), b""):
            h.update(block)
    return h.hexdigest()


def main(argv):
    if len(argv) != 3:
        print("用法: pack_app.py <app-dir> <out.zip>")
        return 2
    app, out = argv[1], argv[2]
    if not os.path.isdir(app):
        print("不是目录：%s" % app)
        return 2
    with zipfile.ZipFile(out, "w") as zf:
        add_dir(zf, app)
    print("产物: %s (%d B)" % (out, os.path.getsize(out)))
    print("SHA-256: %s" % sha256(out))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
