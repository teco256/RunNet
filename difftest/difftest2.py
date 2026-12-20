#!/usr/bin/env python3
"""Differential test phase 2: authenticated flows against Python (18001)
and Go (18002) servers running on identical data snapshots with a shared
JWT_SECRET. Responses compared after normalizing volatile values."""
import base64, hashlib, hmac, json, re, sys, urllib.request, urllib.error, urllib.parse

PY = "http://127.0.0.1:18001"
GO = "http://127.0.0.1:18002"
SECRET = b"diff-test-secret"
fails = []
passes = 0

TS_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}.*$")
UUID_RE = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", re.I)
JWT_RE = re.compile(r"^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$")
USER_RE = re.compile(r"^user\d{10}$")
GENWORDS = {"Astral","Atlas","Beacon","Bear","Blaze","Breezy","Builder","Byte","Cipher","Cobalt","Code","Comet","Copper","Core","Cosmic","Craft","Crafter","Creator","Dash","Den","Dreamer","Drift","Duo","Echo","Edge","Ember","Explorer","Ez","Fable","Falcon","Flint","Flux","Forge","Fox","Frost","GG","Gamer","Ghost","Glitch","Go","Golden","HQ","Halo","Harbor","Hero","Hub","Hyper","Jet","Jolt","Knight","Lab","Legend","Live","Loft","Loop","Lunar","Lynx","Maker","Mango","Maple","Marble","Max","Mystic","Neon","Nest","Nomad","Nova","One","Onyx","Orbit","Otter","Owl","Ozone","Panda","Peak","Pirate","Pixel","Play","Player","Plus","Prime","Prism","Pro","Pulse","Quantum","Quartz","Rapid","Raven","RecRun","Recrun","Retro","Rex","Rocket","Rogue","Runner","Rush","Rusty","Seeker","Shadow","Silver","Solar","Spark","Sparrow","Static","Storm","Sunny","Sync","Tiger","Traveler","Turbo","Ultra","Uno","Vapor","Vector","Velvet","Viking","Vivid","Wanderer","Wave","Wizard","Wolf","Works","X","Z","Zenith","Zephyr","Zone"}
def _is_generated_name(v):
    if USER_RE.match(v):
        return True
    if not re.fullmatch(r"[A-Za-z][A-Za-z0-9]{1,30}", v):
        return False
    parts = [p for p in re.findall(r"[A-Z]+(?=[A-Z][a-z]|$)|[A-Z][a-z]+|[a-z]+", v)]
    return any(p in GENWORDS for p in parts) and len(parts) >= 2


def b64u(b):
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()

def mint(sub):
    head = b64u(json.dumps({"alg": "HS256", "typ": "JWT"}, separators=(",", ":")).encode())
    body = b64u(json.dumps({"sub": str(sub), "exp": 9999999999}, separators=(",", ":")).encode())
    sig = hmac.new(SECRET, f"{head}.{body}".encode(), hashlib.sha256).digest()
    return f"{head}.{body}.{b64u(sig)}"

TOK1 = {"Authorization": f"Bearer {mint(900001)}"}
TOK2 = {"Authorization": f"Bearer {mint(900002)}"}
TOK786 = {"Authorization": f"Bearer {mint(1)}"}

def jwt_claims(tok):
    try:
        p = tok.split(".")[1]; p += "=" * (-len(p) % 4)
        return json.loads(base64.urlsafe_b64decode(p))
    except Exception:
        return None

def norm(v):
    if isinstance(v, dict):
        return {k: ("<rand>" if k == "refresh_token" or (k == "key" and isinstance(x, str) and len(x) >= 40) else "<default-profile-image>" if k in ("profileImage", "ProfileImage") and isinstance(x, str) and (x == "DefaultProfileImage.jpg" or x == "" or re.fullmatch(r"identicon2?/\d+\.png", x)) else norm(x)) for k, x in v.items() if k not in ("exp", "iat", "nbf", "jti", "auth_time")}
    if isinstance(v, list):
        return [norm(x) for x in v]
    if isinstance(v, str):
        v = v.replace(":18001/", "/").replace(":18002/", "/").replace("127.0.0.1:18001", "HOST").replace("127.0.0.1:18002", "HOST")
        if TS_RE.match(v): return "<ts>"
        if UUID_RE.match(v): return "<uuid>"
        if _is_generated_name(v): return "<randuser>"
        if re.fullmatch(r"[0-9a-f]{64}", v): return "<nonce>"
        if JWT_RE.match(v) and v.count(".") == 2:
            c = jwt_claims(v)
            if c is not None:
                return "<jwt:" + json.dumps(norm(c), sort_keys=True) + ">"
        return v
    if isinstance(v, float) and v == int(v) and abs(v) < 1e15:
        return int(v)
    return v

def call(base, method, path, body=None, headers=None, raw=None, form=None):
    hdrs = dict(headers or {})
    data = raw
    if form is not None:
        data = urllib.parse.urlencode(form).encode()
        hdrs.setdefault("Content-Type", "application/x-www-form-urlencoded")
    elif body is not None:
        data = json.dumps(body).encode()
        hdrs.setdefault("Content-Type", "application/json")
    req = urllib.request.Request(base + path, data=data, method=method, headers=hdrs)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()

def parse(raw):
    try: return json.loads(raw.decode("utf-8"))
    except Exception: return ("<raw>", raw.decode("utf-8", "replace"))

def compare(label, method, path, body=None, headers=None, raw=None, form=None):
    global passes
    ps, praw = call(PY, method, path, body, headers, raw, form)
    gs, graw = call(GO, method, path, body, headers, raw, form)
    pv, gv = norm(parse(praw)), norm(parse(graw))
    if ps == gs and pv == gv:
        passes += 1
        print(f"ok   {label} {method} {path} -> {ps}")
    else:
        fails.append(label)
        print(f"FAIL {label} {method} {path} py={ps} go={gs}")
        print(f"  py: {json.dumps(pv)[:700]}")
        print(f"  go: {json.dumps(gv)[:700]}")
    return ps, parse(praw), parse(graw)

A, B = 900001, 900002

def phase_auth():
    print("== auth ==")
    compare("token-bad-password", "POST", "/auth/connect/token",
            form={"grant_type": "password", "username": "nobody", "password": "x"})
    ps, pv, gv = compare("token-create-account", "POST", "/auth/connect/token",
            form={"grant_type": "create_account", "platform": "1", "platform_id": "999002",
                  "platform_auth": "dummy", "device_id": "devdiff1"})
    # use the issued token (either server's) against both: secrets shared
    tok = None
    if isinstance(pv, dict): tok = pv.get("access_token")
    H = {"Authorization": f"Bearer {tok}"} if tok else TOK786
    compare("me-with-issued-token", "GET", "/accounts/account/me", headers=H)
    compare("account-1", "GET", "/accounts/account/1")
    compare("account-1-search", "GET", "/accounts/account/search?name=")
    compare("role-dev-1", "GET", "/auth/role/developer/1")
    compare("restrictions-me", "GET", "/auth/privileges/me/restrictions", headers=H)
    rtp = pv.get("refresh_token") if isinstance(pv, dict) else None
    rtg = gv.get("refresh_token") if isinstance(gv, dict) else None
    if rtp and rtg:
        global passes
        ps, praw = call(PY, "POST", "/auth/connect/token", form={"grant_type": "refresh_token", "refresh_token": rtp})
        gs, graw = call(GO, "POST", "/auth/connect/token", form={"grant_type": "refresh_token", "refresh_token": rtg})
        if ps == gs and norm(parse(praw)) == norm(parse(graw)):
            passes += 1; print(f"ok   token-refresh -> {ps}")
        else:
            fails.append("token-refresh")
            print(f"FAIL token-refresh py={ps} go={gs}")
            print(f"  py: {json.dumps(norm(parse(praw)))[:500]}")
            print(f"  go: {json.dumps(norm(parse(graw)))[:500]}")
        # reuse of consumed tokens must fail identically on each own server
        ps2, praw2 = call(PY, "POST", "/auth/connect/token", form={"grant_type": "refresh_token", "refresh_token": rtp})
        gs2, graw2 = call(GO, "POST", "/auth/connect/token", form={"grant_type": "refresh_token", "refresh_token": rtg})
        if ps2 == gs2 and norm(parse(praw2)) == norm(parse(graw2)):
            passes += 1; print(f"ok   token-refresh-reuse -> {ps2}")
        else:
            fails.append("token-refresh-reuse")
            print(f"FAIL token-refresh-reuse py={ps2} go={gs2}")
            print(f"  py: {json.dumps(norm(parse(praw2)))[:500]}")
            print(f"  go: {json.dumps(norm(parse(graw2)))[:500]}")

def phase_accounts():
    print("== accounts ==")
    compare("account-create", "POST", "/accounts/account/create", form={"platform": "1", "platformId": "555"})
    compare("account-me-900001", "GET", "/accounts/account/me", headers=TOK1)
    compare("account-900001", "GET", "/accounts/account/900001")
    compare("account-abc", "GET", "/accounts/account/abc")
    compare("account-bulk-get", "GET", f"/accounts/account/bulk?id={A}&id={B}")
    compare("account-all", "GET", "/accounts/account/all")
    compare("account-search-empty", "GET", "/accounts/account/search?name=zzz")
    compare("displayname-bad", "PUT", "/accounts/account/me/displayname", form={"displayName": ""}, headers=TOK1)
    compare("displayname-set", "PUT", "/accounts/account/me/displayname", form={"displayName": "Diff Tester"}, headers=TOK1)
    compare("account-me-after-name", "GET", "/accounts/account/me", headers=TOK1)
    compare("username-set", "PUT", "/accounts/account/me/username", form={"username": "diff900001"}, headers=TOK1)
    compare("bio-set", "PUT", "/accounts/account/me/bio", form={"bio": "hello bio"}, headers=TOK1)
    compare("emoji-set", "PUT", "/accounts/account/me/emoji", form={"emoji": "🎉"}, headers=TOK1)
    compare("privacy-900001", "GET", f"/accounts/accountprivacysettings/{A}")
    compare("parental", "GET", "/accounts/parentalcontrol/me", headers=TOK1)
    compare("emoji-config", "GET", "/accounts/emojiConfig/whitelistedEmojis")

def phase_progression():
    print("== progression ==")
    compare("prog-init", "GET", f"/api/api/players/v1/progression/{A}", headers=TOK1)
    compare("prog-xp-today-0", "GET", "/api/api/players/v1/progression/xpEarnedToday", headers=TOK1)
    compare("gifts-empty", "GET", "/econ/api/avatar/v2/gifts", headers=TOK1)
    compare("gamereward-1", "POST", "/econ/api/gamerewards/v1/request", headers=TOK1,
            form={"rewardType": "PostGameActivity", "giftContext": "Soccer"})
    compare("prog-after-1", "GET", f"/api/api/players/v1/progression/{A}", headers=TOK1)
    compare("gifts-after-1", "GET", "/econ/api/avatar/v2/gifts", headers=TOK1)
    compare("gamereward-cooldown", "POST", "/econ/api/gamerewards/v1/request", headers=TOK1,
            form={"rewardType": "PostGameActivity", "giftContext": "Soccer"})
    compare("gamereward-first", "POST", "/econ/api/gamerewards/v1/request", headers=TOK1,
            form={"rewardType": "FirstActivityOfDay", "giftContext": "Soccer"})
    compare("prog-after-first", "GET", f"/api/api/players/v1/progression/{A}", headers=TOK1)
    compare("balance-after-level", "GET", "/econ/api/storefronts/v4/balance/2", headers=TOK1)
    compare("prog-bulk", "POST", f"/api/api/players/v2/progression/bulk", headers=TOK1,
            raw=b"id=900001", )
    compare("challenge-current", "GET", "/econ/api/challenge/v2/getCurrent", headers=TOK1)
    compare("objectives", "GET", "/econ/api/objectives/v1/myprogress", headers=TOK1)

def phase_social():
    print("== social ==")
    compare("rel-send", "GET", f"/api/relationships/v2/sendfriendrequest?id={B}", headers=TOK1)
    compare("rel-get-B", "GET", "/api/relationships/v2/get", headers=TOK2)
    compare("rel-accept", "GET", f"/api/relationships/v2/acceptfriendrequest?id={A}", headers=TOK2)
    compare("rel-get-A", "GET", "/api/relationships/v2/get", headers=TOK1)
    compare("rel-mutual", "GET", f"/api/relationships/mutualfriends?id={B}", headers=TOK1)
    compare("friend-online", "POST", "/api/messages/v1/friendOnlineStatus", headers=TOK1, body={})
    compare("rep-bulk", "POST", "/api/playerReputation/v2/bulk", headers=TOK1, body=[A, B])
    compare("rep-one", "GET", f"/api/playerReputation/v1/{B}", headers=TOK1)
    compare("cheer-create", "POST", "/api/PlayerCheer/v1/create", headers=TOK1, body={"PlayerId": B, "CheerId": 1})
    compare("sanitize-v1", "POST", "/api/api/sanitize/v1", headers=TOK1, body={"Text": "hello shit world"})
    compare("sanitize-pure", "POST", "/api/api/sanitize/v1/isPure", headers=TOK1, body={"Text": "analysis class"})
    compare("sanitize-impure", "POST", "/api/api/sanitize/v1/isPure", headers=TOK1, body={"Text": "sh1t happens"})
    compare("msg-send", "POST", "/api/messages/v2/send", headers=TOK1, body={"ToPlayerId": B, "MessageType": 1, "Data": "hi there", "RoomId": 0})
    compare("msg-get", "GET", "/api/messages/v2/get", headers=TOK2)
    compare("outfits-me", "GET", "/api/outfits/me", headers=TOK1)
    compare("outfits-saved", "GET", "/api/outfits/me/saved", headers=TOK1)
    compare("config-amplitude", "GET", "/api/config/v1/amplitude")
    compare("gamesight", "POST", "/api/gamesight/event", headers=TOK1, body={"x": 1})
    compare("announcement", "GET", "/api/announcement/v1/get", headers=TOK1)
    compare("keepsakes-cats", "GET", "/api/keepsakes/categories", headers=TOK1)

def phase_chat():
    print("== chat ==")
    compare("chat-thread-list", "GET", "/chat/thread", headers=TOK1)
    ps, pv, gv = compare("chat-thread-create", "POST", "/chat/thread/withmembers", headers=TOK1,
                         form={"ids": str(B)})
    tid = None
    for cand in (pv, gv):
        if isinstance(cand, dict):
            for key in ("chatThreadId", "ChatThreadId", "Id"):
                if cand.get(key) is not None:
                    tid = cand.get(key); break
        if tid is not None: break
    if tid is None:
        print("  (no thread id found; skipping dependent chat checks)")
        return
    compare("chat-thread-get", "GET", f"/chat/thread/{tid}", headers=TOK2)
    compare("chat-msg-send", "POST", f"/chat/thread/{tid}/message", headers=TOK1, body={"Contents": "hello B"})
    compare("chat-msg-list", "GET", f"/chat/thread/{tid}/message", headers=TOK2)
    compare("chat-read", "PUT", f"/chat/thread/{tid}/read", headers=TOK2, body={})
    compare("chat-thread-list2", "GET", "/chat/thread", headers=TOK2)
    compare("chat-privacy", "GET", "/chat/thread/chatPrivacySetting", headers=TOK1)
    compare("chat-rename", "PUT", f"/chat/thread/{tid}/rename", headers=TOK1, form={"Name": "diff-room"})

def phase_clubs():
    print("== clubs ==")
    ps, pv, gv = compare("club-create", "POST", "/clubs/club/create", headers=TOK1,
                         body={"Name": "Diff Club", "Description": "d", "Category": "Social"})
    cid = None
    for cand in (pv, gv):
        if isinstance(cand, dict):
            v = cand.get("value") if isinstance(cand.get("value"), dict) else {}
            cid = v.get("ClubId") or cand.get("ClubId")
            if cid is not None: break
    compare("club-search", "GET", "/clubs/club/search?query=Diff")
    compare("club-categories", "GET", "/clubs/club/categoryTags", headers=TOK1)
    if cid is None:
        print("  (no club id; skipping dependent club checks)"); return
    compare("club-details", "GET", f"/clubs/club/{cid}/details", headers=TOK2)
    compare("club-join", "POST", f"/clubs/club/{cid}/join", headers=TOK2, body={})
    compare("club-members", "GET", f"/clubs/club/{cid}/members", headers=TOK1)
    compare("club-announce", "POST", f"/clubs/announcements/club/{cid}", headers=TOK1, body={"Contents": "welcome"})
    compare("club-announce-list", "GET", f"/clubs/announcements/club/{cid}", headers=TOK2)
    compare("club-mine", "GET", "/clubs/club/mine/created", headers=TOK1)
    compare("club-leave", "POST", f"/clubs/club/{cid}/members/leave", headers=TOK2, body={})

def phase_rooms_match():
    print("== rooms+match ==")
    compare("rooms-list", "GET", "/rooms/rooms?skip=0&take=3")
    compare("room-create", "POST", "/rooms/rooms/create", headers=TOK1, form={"Name": "Diff Room"})
    compare("dorm-me", "GET", "/rooms/dormroom/me", headers=TOK1)
    compare("match-login", "POST", "/match/player/login", headers=TOK1, body={})
    compare("match-player", "GET", "/match/player", headers=TOK1)
    compare("match-heartbeat", "POST", "/match/player/heartbeat", headers=TOK1, body={})
    compare("matchmake-room2", "POST", "/match/matchmake/room/2", headers=TOK1, body={})
    compare("match-instances-room2", "GET", "/match/room/2/instances", headers=TOK1)
    compare("room2-after-join", "GET", "/rooms/rooms/2", headers=TOK1)
    compare("photon-token", "GET", "/rooms/photon_access_token", headers=TOK1)
    compare("match-qos", "GET", "/match/player/qos", headers=TOK1)
    compare("match-connection-info", "GET", "/match/player/connection-info", headers=TOK1)
    compare("match-logout", "POST", "/match/player/logout", headers=TOK1, body={})
    compare("match-player-after-logout", "GET", "/match/player", headers=TOK1)

def phase_econ():
    print("== econ lite ==")
    compare("avatar-v2", "GET", "/econ/api/avatar/v2", headers=TOK1)
    compare("avatar-default-unlocked-alias", "GET", "/econ/api/avatar/v1/defaultunlocked", headers=TOK1)
    compare("avatar-default-base", "GET", "/econ/api/avatar/v1/defaultbaseavataritems", headers=TOK1)
    compare("avatar-v4", "GET", "/econ/api/avatar/v4/items?skip=0&take=3", headers=TOK1)
    compare("checklist", "GET", "/econ/api/checklist/v1/current", headers=TOK1)
    compare("equipment-unlocked", "GET", "/econ/api/equipment/v2/getUnlocked", headers=TOK1)
    compare("consumables-unlocked", "GET", "/econ/api/consumables/v2/getUnlocked", headers=TOK1)
    compare("storefront-purchasable", "POST", "/econ/api/storefronts/v1/purchasableitems", headers=TOK1, body={"ItemIds": [1]})
    compare("purchase-infos", "POST", "/econ/api/items/purchaseInfos", headers=TOK1, body={"ItemIds": [1]})
    compare("roomkeys-mine", "GET", "/econ/api/roomkeys/v1/mine", headers=TOK1)
    compare("haspentmoney", "GET", "/commerce/purchase/v1/hasspentmoney", headers=TOK1)
    compare("wishlist-me", "GET", "/econ/api/itemWishlists/v1/wishlist/me", headers=TOK1)
    compare("leaderboard-nearby", "POST", "/leaderboard/leaderboard/GetNearbyScores", headers=TOK1,
            body={"RoomId": 2, "StatChannel": "Score", "AccountId": A})
    compare("leaderboard-checkset", "POST", "/leaderboard/leaderboard/CheckAndSetStat", headers=TOK1,
            body={"RoomId": 2, "StatChannel": "Score", "Value": 42})
    compare("leaderboard-nearby2", "POST", "/leaderboard/leaderboard/GetNearbyScores", headers=TOK1,
            body={"RoomId": 2, "StatChannel": "Score", "AccountId": A})

def phase_misc():
    print("== misc ==")
    compare("head-unityasset-missing", "HEAD", "/cdn/unityasset/nope.bundle")
    compare("cdn-config-missing", "GET", "/cdn/config/NoSuchConfigXYZ")
    compare("cdn-config-json", "GET", "/cdn/config/SkuConfig_v1.json")
    compare("discovery-missing", "GET", "/discovery/sections/pagesource/NoSuch")
    compare("lists-algorithmic-type4", "GET", "/lists/algorithmiclists/skinsitems?take=3")
    compare("lists-algorithmic-hot", "GET", "/lists/algorithmiclists/hotlist?take=3")
    compare("contextual", "POST", "/lists/contextualfeatures", headers=TOK1, body={})
    compare("link-actionlink-bad", "GET", "/link/actionlink/XXXXXX")
    compare("admin-login-page", "GET", "/admin/login")
    compare("admin-root-unauth", "GET", "/admin/")
    compare("import-page", "GET", "/import")
    compare("settings-get", "GET", "/playersettings/playersettings", headers=TOK1)
    compare("settings-put", "PUT", "/playersettings/playersettings", headers=TOK1,
            body=[{"key": "DiffKey", "value": "DiffVal"}])
    compare("settings-get2", "GET", "/playersettings/playersettings", headers=TOK1)
    compare("ai-roomie-access", "GET", "/ai/roomieai/user/access", headers=TOK1)
    compare("ai-gameai-access", "GET", "/ai/gameai/user/access?roomId=2", headers=TOK1)
    compare("ai-chat-refused", "POST", "/ai/roomieai/chat", headers=TOK1, body={"x": 1})
    compare("pn-preferences", "GET", "/platformnotifications/preferences", headers=TOK1)
    compare("pn-crm", "GET", "/platformnotifications/crm/me/config/v3", headers=TOK1)
    compare("roomcomments-get", "GET", "/roomcomments/comments/get/2")
    compare("negotiate", "POST", "/notify/hub/v1/negotiate?negotiateVersion=1", headers=TOK1, body={})

def main():
    phase_auth()
    phase_accounts()
    phase_progression()
    phase_social()
    phase_chat()
    phase_clubs()
    phase_rooms_match()
    phase_econ()
    phase_misc()
    print(f"\n{passes} passed, {len(fails)} failed: {fails}")
    return 1 if fails else 0

if __name__ == "__main__":
    sys.exit(main())
