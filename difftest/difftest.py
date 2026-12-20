#!/usr/bin/env python3
"""Differential test: run identical request sequences against the Python
server (port 18001) and the Go server (port 18002), compare status + body
with volatile values normalized (timestamps, UUIDs, JWTs, ids stay)."""
import base64, json, re, sys, urllib.request, urllib.error

PY = "http://127.0.0.1:18001"
GO = "http://127.0.0.1:18002"
fails = []
passes = 0

TS_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}.*$")
UUID_RE = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", re.I)
JWT_RE = re.compile(r"^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$")

def jwt_claims(tok):
    try:
        p = tok.split(".")[1]
        p += "=" * (-len(p) % 4)
        return json.loads(base64.urlsafe_b64decode(p))
    except Exception:
        return None

def norm(v):
    if isinstance(v, dict):
        return {k: norm(x) for k, x in v.items() if k not in ("exp", "iat", "nbf", "jti")}
    if isinstance(v, list):
        return [norm(x) for x in v]
    if isinstance(v, str):
        v = v.replace(":18001/", "/").replace(":18002/", "/").replace("127.0.0.1:18001", "HOST").replace("127.0.0.1:18002", "HOST")
        if TS_RE.match(v):
            return "<ts>"
        if UUID_RE.match(v):
            return "<uuid>"
        if JWT_RE.match(v) and v.count(".") == 2:
            c = jwt_claims(v)
            if c is not None:
                return "<jwt:" + json.dumps(norm(c), sort_keys=True) + ">"
        return v
    if isinstance(v, float) and v == int(v) and abs(v) < 1e15:
        return int(v)
    return v

def call(base, method, path, body=None, headers=None, raw=None):
    data = raw
    hdrs = dict(headers or {})
    if body is not None:
        data = json.dumps(body).encode()
        hdrs.setdefault("Content-Type", "application/json")
    req = urllib.request.Request(base + path, data=data, method=method, headers=hdrs)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, r.read(), dict(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(), dict(e.headers)

def parse(raw):
    try:
        return json.loads(raw.decode("utf-8"))
    except Exception:
        return ("<raw>", raw.decode("utf-8", "replace"))

def compare(label, method, path, body=None, headers=None, raw=None, skip_headers=False):
    global passes
    ps, praw, ph = call(PY, method, path, body, headers, raw)
    gs, graw, gh = call(GO, method, path, body, headers, raw)
    pv, gv = norm(parse(praw)), norm(parse(graw))
    ok = ps == gs and pv == gv
    if ok:
        passes += 1
        print(f"ok   {label} {method} {path} -> {ps}")
    else:
        fails.append((label, method, path, ps, gs, pv, gv))
        print(f"FAIL {label} {method} {path} py={ps} go={gs}")
        print(f"  py: {json.dumps(pv)[:600]}")
        print(f"  go: {json.dumps(gv)[:600]}")
    return ps, parse(praw), parse(graw)

def main():
    # ---- Phase 1: unauthenticated / read-only ----
    tests = [
        ("nameserver", "GET", "/"),
        ("accounts-index", "GET", "/accounts/"),
        ("accounts-index-noslash", "GET", "/accounts"),
        ("role-developer", "GET", "/auth/role/developer"),
        ("role-moderator", "GET", "/auth/role/moderator"),
        ("objectives", "GET", "/econ/api/objectives/v1/myprogress"),
        ("serverstats", "GET", "/serverstats"),
        ("catchall", "GET", "/nonexistent-xyz"),
        ("catchall-post", "POST", "/nonexistent-xyz"),
        ("me-unauth", "GET", "/accounts/account/me"),
        ("rooms-hot", "GET", "/rooms/rooms/hot"),
        ("rooms-search", "GET", "/rooms/rooms/search?query=rec"),
        ("rooms-autocomplete", "GET", "/rooms/rooms/autocomplete_search?query=re"),
        ("room-by-id", "GET", "/rooms/rooms/2"),
        ("config-v2", "GET", "/api/config/v2"),
        ("versioncheck", "GET", "/api/versioncheck/v4"),
        ("gameconfigs", "GET", "/api/gameconfigs/v1/all"),
        ("discovery-watch", "GET", "/discovery/sections/pagesource/WatchHome"),
        ("sections-bulk", "GET", "/discovery/sections/bulk?id=1"),
        ("lists-index", "GET", "/lists/"),
        ("curated", "GET", "/lists/curatedlists"),
        ("leaderboard-index", "GET", "/leaderboard/"),
        ("chat-index-unauth", "GET", "/chat/"),
        ("clubs-index", "GET", "/clubs/subscription/mine/member"),
        ("cdn-index", "GET", "/cdn/"),
        ("cdn-loadingtips", "GET", "/cdn/config/LoadingScreenTipData"),
        ("img-index", "GET", "/img/"),
        ("img-default", "GET", "/img/DefaultRoomImage.jpg"),
        ("post-getonly", "POST", "/accounts/account/me"),
        ("trailing-slash-room", "GET", "/rooms/rooms/2/"),
        ("dorm-unauth", "GET", "/rooms/dormroom/me"),
        ("match-player-unauth", "GET", "/match/player"),
        ("commerce-index", "GET", "/commerce/"),
        ("playersettings-unauth", "GET", "/playersettings/playersettings"),
        ("ai-index", "GET", "/ai/"),
        ("challenge-current-unauth", "GET", "/econ/api/challenge/v2/getCurrent"),
        ("storefront-balance-unauth", "GET", "/econ/api/storefronts/v4/balance/2"),
        ("avatar-default", "GET", "/api/api/avatar/v1/defaultunlocked"),
        ("relationships-unauth", "GET", "/api/api/relationships/v2/get"),
        ("sanitize-isPure", "POST", "/api/api/sanitize/v1/isPure"),
    ]
    for label, m, p in tests:
        body = {"Text": "hello clean world"} if p.endswith("isPure") else None
        compare(label, m, p, body=body)
    print(f"\n{passes} passed, {len(fails)} failed")
    return 1 if fails else 0

if __name__ == "__main__":
    sys.exit(main())
