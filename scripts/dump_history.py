#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把越狱机 usage.db 的历史明细导成 JSONL，供手机网关的 usage_store 直接吃。

越狱机没有 curl，靠 ssh 到设备上跑本脚本，输出到 /tmp/usage_dump.jsonl，
再由 iSH 侧 scp 回来（见 migrate_history.sh）。

字段映射（usage 表 -> usageRec）：
  ts -> ts；account_i -> acct；model -> model；
  prompt_tokens -> p；completion_tokens -> c；cached_tokens -> ca；
  cost_points -> cost；latency_ms -> lat；ttfb_ms -> ttfb；status -> st
"""
import json
import sqlite3
import sys

BASE = "/var/jb/var/mobile/Library/RaccoonGateway"
out_path = sys.argv[1] if len(sys.argv) > 1 else "/tmp/usage_dump.jsonl"

c = sqlite3.connect(BASE + "/usage.db")
cur = c.execute(
    "SELECT ts,account_i,model,"
    "COALESCE(prompt_tokens,0),COALESCE(completion_tokens,0),COALESCE(cached_tokens,0),"
    "COALESCE(cost_points,0),COALESCE(latency_ms,0),COALESCE(ttfb_ms,0),"
    "COALESCE(status,'ok') FROM usage ORDER BY ts"
)
n = 0
with open(out_path, "w") as f:
    for ts, ai, model, p, co, ca, cost, lat, ttfb, st in cur:
        rec = {
            "ts": int(ts), "acct": int(ai if ai is not None else -1),
            "model": model or "", "p": int(p), "c": int(co), "ca": int(ca),
            "cost": float(cost), "lat": int(lat), "ttfb": int(ttfb),
            "st": "ok" if st != "error" else "error",
        }
        f.write(json.dumps(rec, ensure_ascii=False) + "\n")
        n += 1
print("dumped", n, "->", out_path)
