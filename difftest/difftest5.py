#!/usr/bin/env python3
"""Phase 3 differential tests: SignalR websocket, admin login, room import
via /import/files (incl. scene downgrade bytes), storage upload, img ranges
and transforms. Both servers assumed freshly restarted w/ identical data."""
import json, re, sys, urllib.request, urllib.error, urllib.parse
sys.path.insert(0, __import__("pathlib").Path(__file__).parent.as_posix())
import difftest2 as d

fails = []

def check(label, cond, extra=""):
    if cond:
        print(f"ok   {label} {extra}")
    else:
        fails.append(label)
        print(f"FAIL {label} {extra}")

GENWORDS = {"Astral","Atlas","Beacon","Bear","Blaze","Breezy","Builder","Byte","Cipher","Cobalt","Code","Comet","Copper","Core","Cosmic","Craft","Crafter","Creator","Dash","Den","Dreamer","Drift","Duo","Echo","Edge","Ember","Explorer","Ez","Fable","Falcon","Flint","Flux","Forge","Fox","Frost","GG","Gamer","Ghost","Glitch","Go","Golden","HQ","Halo","Harbor","Hero","Hub","Hyper","Jet","Jolt","Knight","Lab","Legend","Live","Loft","Loop","Lunar","Lynx","Maker","Mango","Maple","Marble","Max","Mystic","Neon","Nest","Nomad","Nova","One","Onyx","Orbit","Otter","Owl","Ozone","Panda","Peak","Pirate","Pixel","Play","Player","Plus","Prime","Prism","Pro","Pulse","Quantum","Quartz","Rapid","Raven","RecRun","Recrun","Retro","Rex","Rocket","Rogue","Runner","Rush","Rusty","Seeker","Shadow","Silver","Solar","Spark","Sparrow","Static","Storm","Sunny","Sync","Tiger","Traveler","Turbo","Ultra","Uno","Vapor","Vector","Velvet","Viking","Vivid","Wanderer","Wave","Wizard","Wolf","Works","X","Z","Zenith","Zephyr","Zone"}
def _genname_repl(m):
    tok = m.group(0)
    parts = [p for p in re.findall(r"[A-Z]+(?=[A-Z][a-z]|$)|[A-Z][a-z]+|[a-z]+", tok)]
    return "<randuser>" if any(p in GENWORDS for p in parts) and len(parts) >= 2 else tok

def text_norm(s):
    if isinstance(s, bytes): s = s.decode("utf-8", "replace")
    s = re.sub(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", "<uuid>", s)
    s = re.sub(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}[^\"< ]*", "<ts>", s)
    s = re.sub(r"user\d{10}", "<randuser>", s)
    s = re.sub(r"\b[A-Z][A-Za-z0-9]{2,30}\b", _genname_repl, s)
    s = re.sub(r"\b[0-9a-f]{32}\b", "<hex32>", s)
    s = s.replace(":18001", ":PORT").replace(":18002", ":PORT")
    return s

def raw_call(base, method, path, body=None, headers=None, follow=True):
    def norm_headers(h):
        return {k.lower(): v for k, v in dict(h).items()}
    req = urllib.request.Request(base + path, data=body, method=method, headers=headers or {})
    if not follow:
        class NoRedirect(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, req, fp, code, msg, headers, newurl):
                return None
        opener = urllib.request.build_opener(NoRedirect)
        try:
            with opener.open(req, timeout=20) as r:
                return r.status, r.read(), norm_headers(r.headers)
        except urllib.error.HTTPError as e:
            return e.code, e.read(), norm_headers(e.headers)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, r.read(), norm_headers(r.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(), norm_headers(e.headers)

def multipart(parts):
    """parts: list of (name, filename_or_None, content_type, bytes)"""
    boundary = "DiffBoundary1234567890"
    out = b""
    for name, filename, ctype, data in parts:
        out += f"--{boundary}\r\n".encode()
        disp = f'Content-Disposition: form-data; name="{name}"'
        if filename is not None:
            disp += f'; filename="{filename}"'
        out += (disp + "\r\n").encode()
        if ctype: out += f"Content-Type: {ctype}\r\n".encode()
        out += b"\r\n" + data + b"\r\n"
    out += f"--{boundary}--\r\n".encode()
    return out, {"Content-Type": f"multipart/form-data; boundary={boundary}"}

# ---------------------------------------------------------------- websocket
def ws_flow(base_http, ws_base, label):
    from websockets.sync.client import connect
    events = []
    # negotiate
    status, raw, _ = raw_call(base_http, "POST", "/notify/hub/v1/negotiate?negotiateVersion=1",
                               body=b"{}", headers={**d.TOK1, "Content-Type": "application/json"})
    neg = json.loads(raw)
    events.append(("negotiate", status, neg.get("negotiateVersion"), neg.get("connectionId") == neg.get("connectionToken"),
                   neg.get("availableTransports")))
    tok = d.mint(900001)
    uri = f"{ws_base}/notify/hub/v1?id={neg.get('connectionId')}&access_token={tok}"
    RS = "\x1e"
    with connect(uri, open_timeout=10) as ws:
        def drain(seconds=1.2):
            import time as _t
            msgs = []
            ws.socket.settimeout(seconds)
            try:
                while True:
                    m = ws.recv(timeout=seconds)
                    if isinstance(m, bytes): m = m.decode("utf-8", "replace")
                    for rec in m.split(RS):
                        if rec: msgs.append(rec)
            except Exception:
                pass
            return msgs
        ws.send('{"protocol":"json","version":1}' + RS)
        events.append(("handshake", drain()))
        ws.send(json.dumps({"type": 1, "target": "SubscribeToPlayers", "arguments": [[900002]], "invocationId": "1"}) + RS)
        events.append(("subscribePlayers", drain()))
        ws.send(json.dumps({"type": 1, "target": "GetSubscriptions", "arguments": [], "invocationId": "2"}) + RS)
        events.append(("getSubscriptions", drain()))
        ws.send(json.dumps({"type": 1, "target": "SubscribeTo", "arguments": [{"Channels": ["alpha"]}], "invocationId": "3"}) + RS)
        events.append(("subscribeChannel", drain()))
        ws.send(json.dumps({"type": 1, "target": "BogusMethod", "arguments": [], "invocationId": "9"}) + RS)
        events.append(("unknownMethod", drain()))
        # trigger a notification to 900001 via messages API from 900002
        d.call(base_http, "POST", "/api/messages/v2/send", body={"ToPlayerId": 900001, "MessageType": 1, "Data": "ws probe", "RoomId": 0}, headers=d.TOK2)
        got = drain(1.5)
        events.append(("notificationFrames", got))
        # chat-triggered notification: create thread (900001+900002), send as 900002
        st_, thr = d.call(base_http, "POST", "/chat/thread/withmembers", headers=d.TOK1, form={"ids": "900002"})
        tid = None
        try:
            pj = d.parse(thr)
            if isinstance(pj, dict): tid = pj.get("chatThreadId") or pj.get("ChatThreadId")
        except Exception:
            pass
        if tid is not None:
            d.call(base_http, "POST", f"/chat/thread/{tid}/message", headers=d.TOK2, body={"Contents": "ws probe"})
            got2 = drain(2.5)
            events.append(("chatNotificationFrames", got2))
    return events

def phase_ws():
    print("== websocket ==")
    try:
        pye = ws_flow(d.PY, "ws://127.0.0.1:18001", "py")
        goe = ws_flow(d.GO, "ws://127.0.0.1:18002", "go")
    except Exception as e:
        check("ws-flow", False, f"exception {type(e).__name__}: {e}")
        return
    print("py events:", json.dumps(pye)[:800])
    print("go events:", json.dumps(goe)[:800])
    def parsed(events):
        out = []
        for ev in events:
            name = ev[0]
            rest = ev[1:]
            def deep(x):
                if isinstance(x, str):
                    try:
                        return deep(json.loads(x))
                    except Exception:
                        return d.norm(x)
                if isinstance(x, dict):
                    return {k: deep(v) for k, v in x.items()}
                if isinstance(x, list):
                    return [deep(i) for i in x]
                return d.norm(x)
            def pf(x):
                if isinstance(x, list):
                    r = []
                    for item in x:
                        try: r.append(deep(json.loads(item)))
                        except Exception: r.append(item)
                    return r
                return x
            out.append((name, [pf(x) for x in rest]))
        return out
    pp, gg = parsed(pye), parsed(goe)
    check("ws-events-equal", pp == gg, f"\npy={json.dumps(pp)[:900]}\ngo={json.dumps(gg)[:900]}")

# ---------------------------------------------------------------- admin
def phase_admin():
    print("== admin ==")
    form = urllib.parse.urlencode({"access_token": d.mint(1)}).encode()
    res = {}
    for label, base in (("py", d.PY), ("go", d.GO)):
        # create account 1 on both via create_account grant (idempotent-ish first time)
        d.call(base, "POST", "/auth/connect/token",
               form={"grant_type": "create_account", "platform": "1", "platform_id": "999002",
                     "platform_auth": "dummy", "device_id": "devdiff1"})
        st, body, hdrs = raw_call(base, "POST", "/admin/login", body=form,
                                  headers={"Content-Type": "application/x-www-form-urlencoded"}, follow=False)
        res[label] = (st, hdrs.get("location"), hdrs.get("set-cookie", ""))
        cookie = res[label][2].split(";")[0] if res[label][2] else ""
        st2, body2, _ = raw_call(base, "GET", "/admin/", headers={"Cookie": cookie})
        res[label] += (st2, text_norm(body2))
    check("admin-login-status", res["py"][0] == res["go"][0] == 303, f"py={res['py'][0]} go={res['go'][0]}")
    check("admin-login-location", res["py"][1] == res["go"][1], f"py={res['py'][1]} go={res['go'][1]}")
    check("admin-cookie-name", "recadmin_session=" in res["py"][2] and "recadmin_session=" in res["go"][2])
    check("admin-dashboard", res["py"][3] == res["go"][3] == 200, f"py={res['py'][3]} go={res['go'][3]}")
    check("admin-dashboard-body", res["py"][4] == res["go"][4],
          f"py[{len(res['py'][4])}] go[{len(res['go'][4])}]")
    if res["py"][4] != res["go"][4]:
        a, b = res["py"][4], res["go"][4]
        for i in range(min(len(a), len(b))):
            if a[i] != b[i]:
                print(f"  first diff at {i}: py={a[max(0,i-80):i+120]!r}")
                print(f"                   go={b[max(0,i-80):i+120]!r}")
                break

# ---------------------------------------------------------------- import
def varint(n):
    out = b""
    while True:
        b = n & 0x7f; n >>= 7
        if n: out += bytes([b | 0x80])
        else: out += bytes([b]); return out

def make_scene():
    # top-level: fn1 varint 3; fn2 len-delim object blob {fn100 sentinel, fn28 varint 5, fn14 len {fn5 varint 1, fn1 varint 2}}; fn30 varint 200
    inner14 = bytes([ (5<<3)|0 ]) + varint(1) + bytes([ (1<<3)|0 ]) + varint(2)
    obj = (bytes([(100<<3)&0xff]) )
    # encode tag 100 varint properly (multi-byte)
    def tag(field, wt): return varint((field<<3)|wt)
    obj = tag(100,0) + varint(0xFFFFFFFFFFFFFFFF)
    obj += tag(28,0) + varint(5)
    obj += tag(14,2) + varint(len(inner14)) + inner14
    obj += tag(1,0) + varint(9)
    scene = tag(1,0) + varint(3)
    scene += tag(2,2) + varint(len(obj)) + obj
    scene += tag(30,0) + varint(200)
    return scene

def phase_import():
    print("== import ==")
    room = {"RoomId": 777, "Name": "Imported Diff Room", "Description": "x"}
    sub = {"SubRoomId": 888, "RoomId": 777, "Name": "Main Room",
           "CurrentSave": {"SubRoomDataSaveId": 5, "SubRoomId": 888, "DataBlob": "scene1.bin"}}
    scene = make_scene()
    results = {}
    for label, base in (("py", d.PY), ("go", d.GO)):
        d.call(base, "POST", "/auth/connect/token",
               form={"grant_type": "create_account", "platform": "1", "platform_id": "999002",
                     "platform_auth": "dummy", "device_id": "devdiff1"})
        body, hdrs = multipart([
            ("files", "room.json", "application/json", json.dumps(room).encode()),
            ("files", "sub.json", "application/json", json.dumps(sub).encode()),
            ("files", "scene1.bin", "application/octet-stream", scene),
            ("ownerId", None, None, b"1"),
        ])
        st, resp, _ = raw_call(base, "POST", "/import/files", body=body, headers=hdrs)
        results[label] = (st, text_norm(resp))
        st2, blob, _ = raw_call(base, "GET", "/cdn/room/scene1.bin")
        results[label] += (st2, blob)
        st3, roomresp, _ = raw_call(base, "GET", "/rooms/rooms/search?name=Imported%20Diff%20Room")
        results[label] += (st3, text_norm(roomresp))
    check("import-status", results["py"][0] == results["go"][0], f"py={results['py'][0]} go={results['go'][0]}")
    check("import-page", results["py"][1] == results["go"][1])
    if results["py"][1] != results["go"][1]:
        print(" py page:", results["py"][1][:400]); print(" go page:", results["go"][1][:400])
    check("import-scene-bytes", results["py"][2] == results["go"][2] and results["py"][3] == results["go"][3],
          f"py={results['py'][2]}({len(results['py'][3])}b) go={results['go'][2]}({len(results['go'][3])}b) equal={results['py'][3]==results['go'][3]}")
    try:
        pyj = json.loads(results["py"][5]); goj = json.loads(results["go"][5])
        search_ok = results["py"][4] == results["go"][4] and d.norm(pyj) == d.norm(goj)
    except Exception:
        search_ok = False
    check("import-room-search", search_ok)

def phase_storage_img():
    print("== storage/img ==")
    payload = make_scene()
    results = {}
    for label, base in (("py", d.PY), ("go", d.GO)):
        body, hdrs = multipart([
            ("FileType", None, None, b"1"),
            ("file", "scene1.bin", "application/octet-stream", payload),
        ])
        st, resp, resp_hdrs = raw_call(base, "POST", "/storage/upload",
                                       body=body, headers={**hdrs, **d.TOK1})
        # uploaded filename accessible via CDN room/<filename> (FileType 1 -> room folder)
        try:
            fn = json.loads(resp).get("filename") or json.loads(resp).get("Filename")
        except Exception:
            fn = None
        dl = None
        if fn:
            st2, blob, _ = raw_call(base, "GET", f"/cdn/room/{fn}")
            dl = (st2, blob)
        results[label] = (st, text_norm(resp), dl)
    check("storage-upload-status", results["py"][0] == results["go"][0], f"py={results['py'][0]} go={results['go'][0]}")
    check("storage-upload-body", results["py"][1] == results["go"][1],
          f"py={results['py'][1][:200]} go={results['go'][1][:200]}")
    check("storage-upload-download", results["py"][2] == results["go"][2])
    # img range + transform
    st1, b1, h1 = raw_call(d.PY, "GET", "/img/DefaultRoomImage.jpg", headers={"Range": "bytes=10-99"})
    st2, b2, h2 = raw_call(d.GO, "GET", "/img/DefaultRoomImage.jpg", headers={"Range": "bytes=10-99"})
    check("img-range", st1 == st2 == 206 and b1 == b2 and len(b1) == 90, f"py={st1} go={st2}")
    check("img-range-etag", h1.get("etag") == h2.get("etag"))
    # transform size + pixels close
    from PIL import Image
    import io
    sizes = []
    means = []
    for base in (d.PY, d.GO):
        st, blob, _ = raw_call(base, "GET", "/img/DefaultRoomImage.jpg?width=64&height=64&cropSquare=1")
        im = Image.open(io.BytesIO(blob)).convert("RGB")
        sizes.append(im.size)
        px = list(im.getdata())
        means.append(tuple(sum(c[i] for c in px) / len(px) for i in range(3)))
    check("img-transform-size", sizes == [(64, 64), (64, 64)], f"{sizes}")
    diff = max(abs(means[0][i] - means[1][i]) for i in range(3))
    check("img-transform-pixels-close", diff < 6, f"mean diff={diff:.2f} py={means[0]} go={means[1]}")

def main():
    phase_import()
    phase_admin()
    phase_storage_img()
    phase_ws()
    print(f"\n{len(fails)} failed: {fails}")
    return 1 if fails else 0

if __name__ == "__main__":
    sys.exit(main())
