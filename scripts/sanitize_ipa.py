#!/usr/bin/env python3
"""去掉 IPA 里的个人签名信息：描述文件、_CodeSignature、LC_CODE_SIGNATURE 段清零、Team ID 置零。
产物不可安装，需自行重签。"""
import os, re, shutil, struct, subprocess, sys, zipfile

src, dst = sys.argv[1], sys.argv[2]
work = "/tmp/sanitize_work"
shutil.rmtree(work, ignore_errors=True)
os.makedirs(work, exist_ok=True)
with zipfile.ZipFile(src) as z:
    z.extractall(work)

apps = [d for d in os.listdir(os.path.join(work, "Payload")) if d.endswith(".app")]
assert len(apps) == 1, apps
app = os.path.join(work, "Payload", apps[0])

# 1. 描述文件与签名目录
for name in ("embedded.mobileprovision", "_CodeSignature"):
    p = os.path.join(app, name)
    if os.path.isdir(p):
        shutil.rmtree(p)
    elif os.path.exists(p):
        os.remove(p)

# 2. 主二进制：清 LC_CODE_SIGNATURE 指向的整段，并把 Team ID 等长替换
binname = os.path.splitext(apps[0])[0]
binpath = os.path.join(app, binname)
data = bytearray(open(binpath, "rb").read())
magic = struct.unpack_from("<I", data, 0)[0]
assert magic == 0xFEEDFACF, hex(magic)
ncmds = struct.unpack_from("<I", data, 16)[0]
off = 32
cleared = 0
for _ in range(ncmds):
    cmd, size = struct.unpack_from("<II", data, off)
    if cmd == 0x1D:  # LC_CODE_SIGNATURE
        dataoff, datasize = struct.unpack_from("<II", data, off + 8)
        data[dataoff:dataoff + datasize] = b"\0" * datasize
        cleared = datasize
    off += size

def scrub(b, pat, rep):
    return b.replace(pat, rep)

for pat, rep in [
    (b"W98A28M8HV", b"0000000000"),
    (b"00008130-001E3D4E22B8001C", b"00000000-0000000000000000"),
    (b"jianwei yi", b"developer"),
]:
    data = bytearray(scrub(bytes(data), pat, rep))

open(binpath, "wb").write(data)

# 3. 重新打包（保留权限位）
if os.path.exists(dst):
    os.remove(dst)
with zipfile.ZipFile(dst, "w", zipfile.ZIP_DEFLATED) as z:
    for root, _, files in os.walk(work):
        for f in files:
            full = os.path.join(root, f)
            rel = os.path.relpath(full, work)
            zi = zipfile.ZipInfo.from_file(full, rel)
            zi.compress_type = zipfile.ZIP_DEFLATED
            with open(full, "rb") as fh:
                z.writestr(zi, fh.read())

# 4. 复查
raw = open(dst, "rb").read()
with zipfile.ZipFile(dst) as z:
    names = z.namelist()
leftovers = {
    "team_id": raw.count(b"W98A28M8HV"),
    "udid": raw.count(b"00008130-001E3D4E22B8001C"),
    "team_name": raw.count(b"jianwei yi"),
    "provision": sum(1 for n in names if "mobileprovision" in n),
    "codesig_dir": sum(1 for n in names if "_CodeSignature" in n),
}
print("清掉的签名段:", cleared, "字节")
print("文件数:", len(names), "大小:", len(raw))
print("残留:", leftovers)
