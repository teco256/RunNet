#!/usr/bin/env python3
"""Sweep every GET route from the Python sources (unauth + auth passes),
comparing status/body between Python and Go servers."""
import ast, json, re, sys
sys.path.insert(0, __import__("pathlib").Path(__file__).parent.as_posix())
import difftest2 as d

PREFIX = {
    "accounts.py": "/accounts", "admin.py": "/admin", "ai.py": "/ai",
    "api.py": "", "auth.py": "/auth", "cards.py": "/cards", "cdn.py": "/cdn",
    "chat.py": "/chat", "clubs.py": "/clubs", "commerce.py": "/commerce",
    "datacollection.py": "/datacollection", "discovery.py": "/discovery",
    "econ.py": "/econ", "img.py": "/img", "import_rooms.py": "",
    "leaderboard.py": "/leaderboard", "link.py": "/link", "lists.py": "/lists",
    "match.py": "/match", "moderation.py": "/moderation", "nameserver.py": "",
    "notify.py": "/notify", "platformnotifications.py": "/platformnotifications",
    "playersettings.py": "/playersettings", "roomcomments.py": "/roomcomments",
    "rooms.py": "/rooms", "serverstats.py": "", "storage.py": "/storage",
}

def collect():
    routes = []
    for fname, prefix in PREFIX.items():
        src = open(f"/home/teco/dev/backend/routes/{fname}").read()
        tree = ast.parse(src)
        for node in ast.walk(tree):
            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                for dec in node.decorator_list:
                    s = ast.unparse(dec)
                    m = re.match(r"router\.(get|post|put|delete|patch|head)\([\"']([^\"']*)", s)
                    if m:
                        routes.append((m.group(1).upper(), prefix + m.group(2)))
    return routes

def fill(path):
    def repl(m):
        inner = m.group(1)
        name = inner.split(":")[0]
        ln = name.lower()
        if "path" in inner.split(":")[1:]:
            return "test.png"
        if "account" in ln or "player" in ln:
            return "900001"
        if "room" in ln:
            return "2"
        if ln in ("type", "list"):
            return "hotlist" if ln == "list" else "test"
        if "name" in ln:
            return "test"
        if "code" in ln:
            return "ABCDEF"
        return "1"
    return re.sub(r"\{([^}]+)\}", repl, path)

def main():
    routes = collect()
    gets = [(m, p) for m, p in routes if m == "GET"]
    print(f"{len(routes)} routes total, {len(gets)} GET")
    mode = sys.argv[1] if len(sys.argv) > 1 else "both"
    passes_list = []
    if mode in ("both", "unauth"): passes_list.append(("unauth", None))
    if mode in ("both", "auth"): passes_list.append(("auth", d.TOK1))
    total_pass = total_fail = 0
    failures = []
    for label, headers in passes_list:
        print(f"== pass {label} ==")
        for method, path in gets:
            p = fill(path)
            try:
                ps, praw = d.call(d.PY, method, p, headers=headers)
            except Exception as e:
                print(f"ERR py {method} {p}: {e}"); continue
            try:
                gs, graw = d.call(d.GO, method, p, headers=headers)
            except Exception as e:
                print(f"ERR go {method} {p}: {e}"); failures.append((label, method, p, "go-err", str(e))); total_fail += 1; continue
            pv, gv = d.norm(d.parse(praw)), d.norm(d.parse(graw))
            # binary bodies (images/assets): compare status + length class
            if isinstance(d.parse(praw), tuple) and isinstance(d.parse(graw), tuple):
                ok = ps == gs and len(praw) == len(graw)
                if not ok:
                    failures.append((label, method, p, ps, gs))
                    print(f"FAIL[{label}] {method} {p} py={ps}({len(praw)}b) go={gs}({len(graw)}b)")
                else: total_pass += 1
                continue
            if ps == gs and pv == gv:
                total_pass += 1
            else:
                total_fail += 1
                failures.append((label, method, p, ps, gs))
                print(f"FAIL[{label}] {method} {p} py={ps} go={gs}")
                print(f"  py: {json.dumps(pv)[:400]}")
                print(f"  go: {json.dumps(gv)[:400]}")
    print(f"\n{total_pass} passed, {total_fail} failed")
    for f in failures: print(" ", f)
    return 1 if total_fail else 0

if __name__ == "__main__":
    sys.exit(main())
