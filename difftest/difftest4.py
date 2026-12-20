#!/usr/bin/env python3
"""Sweep every non-GET route with empty JSON body {} (auth), comparing
status/body between Python and Go servers."""
import json, sys
sys.path.insert(0, __import__("pathlib").Path(__file__).parent.as_posix())
import difftest2 as d
from difftest3 import collect, fill

def main():
    routes = collect()
    targets = [(m, p) for m, p in routes if m != "GET"]
    print(f"{len(targets)} non-GET routes")
    total_pass = total_fail = 0
    failures = []
    for method, path in targets:
        p = fill(path)
        try:
            ps, praw = d.call(d.PY, method, p, body={}, headers=d.TOK1)
        except Exception as e:
            print(f"ERR py {method} {p}: {e}"); continue
        try:
            gs, graw = d.call(d.GO, method, p, body={}, headers=d.TOK1)
        except Exception as e:
            print(f"ERR go {method} {p}: {e}"); failures.append((method, p, "go-err")); total_fail += 1; continue
        pv, gv = d.norm(d.parse(praw)), d.norm(d.parse(graw))
        if isinstance(d.parse(praw), tuple) and isinstance(d.parse(graw), tuple):
            ok = ps == gs and len(praw) == len(graw)
            if ok: total_pass += 1
            else:
                total_fail += 1; failures.append((method, p, ps, gs))
                print(f"FAIL {method} {p} py={ps}({len(praw)}b) go={gs}({len(graw)}b)")
            continue
        if ps == gs and pv == gv:
            total_pass += 1
        else:
            total_fail += 1
            failures.append((method, p, ps, gs))
            print(f"FAIL {method} {p} py={ps} go={gs}")
            print(f"  py: {json.dumps(pv)[:400]}")
            print(f"  go: {json.dumps(gv)[:400]}")
    print(f"\n{total_pass} passed, {total_fail} failed")
    for f in failures: print(" ", f)
    return 1 if total_fail else 0

if __name__ == "__main__":
    sys.exit(main())
