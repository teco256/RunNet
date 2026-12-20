# Go port helpers — READ THIS FIRST

You are porting one Python module of the RecRun server to Go in this repo
(`/home/teco/dev/backend-go`). Work **only** in the Go file(s) named in your
task. Do not edit `routes_register.go`, `main.go`, or any other file.
Do not run `go build` (parallel agents); run `gofmt -w <yourfile>` only.

All Go code is `package main` in the repo root. Python `dict` -> `Obj`
(`map[string]any`), python `list` -> `[]any`. JSON numbers decoded from
bodies/files are `json.Number`. Preserve exact response keys, casing,
status codes and bodies from the Python code.

## Your file's registration function

Define exactly the register function named in your task, e.g.
`func registerAccounts(r *Router)`. `r` is ALREADY prefixed (group), so
write python decorator paths verbatim: python `@router.get('/account/me')`
in accounts.py -> `r.Get("/account/me", h)`.
Root-mounted files (api, import, nameserver, serverstats): `r` is the root
router; write full paths as in python. The api register function is called
TWICE (root + `/api` prefix): handlers must be pure registrations.

Register routes **in python definition order** within your file.
Pattern syntax: `/account/{id}`, `/club/{clubId:int}`, `/room/{dataBlob:path}`
(`:path` last segment, matches the rest incl. slashes, requires at least the
segment). Untyped `{id}` matches any single segment.

## Request context `c *Ctx`

- `c.Param("id") string`, `c.ParamInt("id") int`
- `c.Query("skip") string` (first value), `c.QueryAll("id") []string`,
  `c.HasQuery("x") bool`, `c.QueryInt("skip", 0) int`,
  `c.QueryFloat("x", 0)`, `c.QueryBool("x", false)`
- `c.Body() []byte`
- `c.ObjBody() Obj` — JSON object body or `{}`; also falls back to form fields
- `c.ListBody() []any` — JSON array body or nil
- `c.JSONBody() (any, error)`
- `c.PostForm() url.Values` (urlencoded or multipart fields),
  `c.FormValue(name)`, `c.FormFile(name) (Upload, bool)`,
  `c.AllUploads() []Upload` (`Upload{Name, Filename, ContentType, Data}` —
  multipart parts in order; plain field parts have empty Filename)
- `c.RawQuery() string`, `ParseQS(raw) map[string][]string`
- Auth: `id, claims, ok := c.Auth()`; if !ok `c.Unauthorized()` (bare 401).

## Responses (handlers must always write one)

- `c.JSON(status, v)` / `c.OK(v)` — v: Obj, []any, []Obj, string, int, bool
- `c.Empty(status)` — bare status, no body (python bare `Response`)
- `c.Text(status, s)`, `c.Data(status, []byte, contentType)`
- `c.Redirect(location, status)` (status 0 -> 307)
- `c.Header(k, v)`
- `c.MissingQuery("name")` / `c.ValidationError(loc []string, msg, typ, input)`
  for FastAPI-style 422s (required query params without defaults; typed-int
  query params that fail to parse).
- If the python handler returns a bare value, wrap it: `c.OK(value)`.
  If it returns `Response(status_code=N)` use `c.Empty(N)`.
  If it returns `JSONResponse(status_code=N, content=X)` use `c.JSON(N, X)`.
  Note python `return {}` -> `c.OK(Obj{})` (body `{}`).

## Storage (identical layout to python)

- `ReadRecord(cat string, id any) Obj` — nil when absent/unreadable
- `WriteRecord(cat string, id any, rec Obj)`
- `IterRecords(cat) []Obj`, `IterRecordItems(cat) []RecordItem{ID string; Record Obj}`
  (filename order). NOTE: these return snapshots; python re-reads per call.
- `NextNumericID(cat, start int) int`, `NextNumericID1(cat)`
- `DeleteRecord(cat, id) bool`
- `WriteBlob(cat, key string, payload []byte)`,
  `ReadBlob(cat, key) ([]byte, string, bool)`,
  `DeleteBlob(cat, key) bool`
- `ReadStatic(key) ([]byte, bool)`, `StaticPath(key) (string, bool)`,
  `StaticExists(key) bool`, `StaticGlobJSON(dir) []string`,
  `WriteStatic(key, payload)`
- `RecordCategories() []string`
- ids: pass ints or strings; `IntIDString(id)` mirrors str(id).

## Conversions (python semantics — read carefully)

- `AsInt(v, def)` — python `int(v)` guarded: bool->1/0, float truncates,
  string must be a plain integer (NOT "3.5"), json.Number ok.
- `AsIntLoose(v, def)` — also accepts float strings.
- `AsFloat(v, def)`
- `AsStr(v)` — "" for nil; bool -> "True"/"False"; numbers like python str
  (json.Number kept verbatim); use for `str(x or "")` patterns.
- `PyStr(v)` — exact python str() incl. "None" (rare).
- `Truthy(v)` — python `bool(v)`: nil/false/0/""/empty list/obj are false.
  Use for python `if x:` / `x or default` tests.
- `BoolValue(v, def)` — bool as-is; number !=0; string "1"/"true"/"yes"
  (case-insensitive) -> true, "0"/"false"/"no"/"" -> false, else def.
- `AsObj(v) Obj` (nil if not object), `AsArr(v) []any` (nil if not list),
  `AsStrArr(v) []string`
- `DeepCopy(v) any`, `CloneObj(Obj) Obj`
- `MarshalJSON(v) []byte` — compact, no HTML escape, UTF-8 kept.
- `DecodeJSONBytes(b)`, `DecodeObjBytes(b) Obj`

Idioms:
- python `rec = read_record(cat, id) or {}` ->
  `rec := ReadRecord(cat, id); if rec == nil { rec = Obj{} }`
- python `str(rec.get("Name") or "")` ->
  `AsStr(rec["Name"])` but ONLY when Truthy; safer:
  `v := rec["Name"]; name := ""; if Truthy(v) { name = AsStr(v) }`
- python `int(rec.get("X") or 0)` -> `AsInt(rec["X"], 0)` (nil -> 0).
- python `rec.get("X", default)` -> getOr(rec, "X", default) — write a
  small local helper if needed (prefixed with your file prefix).
- Copying records before mutation: `rec = CloneObj(rec)` (ReadRecord
  already returns a fresh map you may mutate freely).
- New records: `Obj{"Key": value, ...}`. Numbers: use plain `int` values
  (json.Number stays as-is when copied from stored records).
- Append to lists: ensure non-nil: `arr := AsArr(rec["X"]); if arr == nil { arr = []any{} }`.

## Time

- `NowUTC() time.Time`, `NowUnix() int64`
- `IsoZ(t)` — python isoformat with Z (microseconds when nonzero)
- `IsoNoMicro(t)` — seconds-truncated + Z
- `LocalIso(t)`, `DotnetIso(t)`, `Strftime(t, "%Y-%m-%d")` (python layout)
- `ParseISO(s) (time.Time, bool)`
Check each python site for `replace(microsecond=0)` (use IsoNoMicro) vs
plain isoformat (IsoZ).

## Auth / core modules (already implemented, DO NOT redefine)

- `JWTSecret() string`, `EncodeJWT(claims Obj) string`, `DecodeJWT(token) Obj`
- `HashPassword(pw) (hashHex, saltHex)`, `VerifyPassword(pw, hashHex, saltHex) bool`
- `IsPlus(claims) bool`, `HasRole(claims, role) bool`
- `Notify(kind string, recipients []int, payload Obj)`
- `NormalizeSceneID(v) string`, `NormalizePhotonRegion(v) string`,
  `DefaultSubroomSceneID`, `RoomKeys`, `SubroomKeys`
- Progression: `GetProgression(id) Obj`, `GetProgressions([]int) []Obj`,
  `XpEarnedToday(id) int`, `AddXP(id, amount) (Obj, int)` (progression,
  levelsGained), `ApplyLevelUps(level, xp) (int, int)`, `LevelRequiredXP`,
  `MaxLevel`, `DefaultProgression(id)`
- Profanity: `ProfanityIsPure(text string, preRemove bool) bool`,
  `ProfanitySanitize(text, replacement string, preRemove bool) string`,
  `ProfanityStripBlocked(s) string`
- Dorm names: `DormName(accountID) string`,
  `SyncDormName(accountID, apply) []DormChange{Kind, Key, Old, New}`,
  `SyncAllDormNames(apply) []AccountDormChanges`
- Challenge: `CurrentRotation() Obj`, `CurrentRotationAt(t) Obj`,
  `RotationIndex(t)`, `RotationMapID(t)`
- Store catalog: `StoreEntries()`, `StoreRowEntries(slug)`,
  `PurchasableRow(slug) []string`, `CustomItemRow(slug) []string`,
  `StoreListings(ids []any) []any`, `ServedCustomSave(Obj, quest) Obj`,
  `StoreCustomItem(id) Obj`, `StoreCustomItems() []Obj`, `StorePurchaseInfo(id) Obj`
- Room seeds: `EnsureBuiltinRooms() Obj`
- Room downgrade: `DowngradeScene(data []byte) ([]byte, Obj)`
- Room import: `FetchRecflareRoom(id) Obj`, `SearchRecflareRooms(q, skip, take) ([]Obj, bool)`,
  `FetchRecflareAssets(room Obj, progress func(int,int)) map[string]BlobItem`,
  `CollectUploads([]ImportFilePart) (Obj, []Obj, map[string]BlobItem)`,
  `ImportRoom(source Obj, subrooms []Obj, blobs map[string]BlobItem, ownerID int) (Obj, error)`;
  `BlobItem{Data, ContentType}`, `ImportFilePart{Name, Data, ContentType}`
- Archive: `ArchiveData() (string, bool)`, `StartArchiveLoop(ctx)` (in main)
- Random (python-exact): `NewPyRandom(seed int64)`, `.Random() float64`,
  `.ChoiceIndex(n) int`, `.ShuffleObj([]any)`, `.ShuffleObjs([]Obj)`,
  `.ShuffleIndices(n) []int`, `.SampleIndices(n, k) []int`
- SignalR (notify hub): `SignalRInvocation(target, args []any) string`,
  `SignalRCompletion(id, result)`, `SignalRCompletionError(id, err)`,
  `NotificationFrame(id any, data Obj) string`, `HubRegister/Unregister`,
  `NewHubConnection(id, playerID, ws)`, `Deliver/player`, `FlushPending(c)`,
  `UpgradeWS(w, r) (*WSConn, error)`, `(*WSConn).SendText(s)`,
  `(*WSConn).ReadMessage() (byte, []byte, error)`
- Misc: `HTTPGet(url, timeoutSec) ([]byte, bool)` (200-only),
  `UUID4()`, `Sha256Hex/Sha1Hex/Md5Hex([]byte)`, `Casefold(s)`,
  `IsDigitStr(s)`, `SortedKeys(Obj)`

## Naming (CRITICAL: one package namespace)

- Handler funcs: unique names, e.g. `accGetAccountMe`, `apiGet...`.
- Python module helpers: port with your file's prefix, e.g. in accounts.py
  prefix `acc`, in api.py prefix `api`, econ -> `econ`, rooms -> `rooms`,
  chat -> `chat_`, clubs -> `club_`, match -> `match_`, admin -> `admin_`,
  cdn -> `cdn_`, img -> `img_`, lists -> `lists_`, auth -> `auth_`
  (BEWARE: core already has Authenticate/HashPassword etc. — prefix yours
  `authsvc_` if needed), ai -> `ai_`, notify -> `notify_`,
  leaderboard -> `lb_`, link -> `link_`, playersettings -> `ps_`,
  platformnotifications -> `pn_`, roomcomments -> `rc_`,
  import_rooms -> `imp_`, commerce -> `comm_`, discovery -> `disc_`,
  datacollection -> `dc_`, moderation -> `mod_`, nameserver -> `ns_`,
  cards -> `cards_`, serverstats -> `ss_`, storage routes -> `stor_`.
- Before inventing a name, grep the repo for it (`grep -rn "func NAME" .`).
- Package-level vars must also be prefixed uniquely.

## Fidelity rules

1. Port EVERY route decorator and EVERY helper in your python file/range.
2. Preserve: status codes (incl. odd ones), empty vs `{}` bodies, list vs
   object shapes, defaults, filter/sort/pagination logic, `skip`/`take`
   clamping, search matching (casefold substring etc.), and side effects
   (record writes, blob writes, notifications, downstream fetches).
3. Python exceptions in a handler -> the server returns 500
   `{"error":"internal_server_error"}`. Go panics are recovered the same
   way; prefer explicit checks that mirror python's try/except where the
   python code catches errors (those paths must NOT panic).
4. `request.json()` failures in python handlers that catch -> empty/fallback.
5. Query params: python signatures with defaults are optional; without
   defaults they are required (FastAPI 422 when absent). Typed `int`/`bool`
   params that fail parsing -> 422 via `c.ValidationError`. When unsure,
   mirror the signature exactly.
6. Form/multipart: python `await request.form()` -> `c.PostForm()` /
   `c.AllUploads()` / `c.FormFile(name)`.
7. Concurrency: python uses locks in a few places (progression, gift ids,
   img transforms, import jobs). Replicate with sync.Mutex/semaphore
   channels where the python code locks.
8. External HTTP (Recflare, R2, Discord, AI providers): use `HTTPGet` or
   net/http directly with the same URLs/headers/timeouts and failure
   handling (best-effort failures logged, never fail the request unless
   python does).
9. Do NOT add routes not in python; do NOT rename JSON keys.
10. Finish with `gofmt -w <file>` and confirm `gofmt -l <file>` is empty.
    Report: file(s) written, route count ported, and anything you could
    not port exactly.
