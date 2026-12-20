# RecRun backend (Go)

A complete rewrite of the RecRun game server from Python/FastAPI to Go
(standard library only — zero dependencies). It serves the same API on the
same routes with the same JSON shapes, status codes, storage layout and
wire protocols as the Python implementation, in a single static binary.

The Python original lives in the sibling `../backend` repo. The two are
interop-compatible in both directions:

- **Data**: both read/write `data/<category>/<id>.json` records and plain
  blob files identically (atomic temp-file writes). A data directory
  written by one server is read unchanged by the other.
- **Tokens**: HS256 JWTs are interchangeable — a token issued by the Python
  server verifies on the Go server and vice versa (same `JWT_SECRET` env
  var or the same persisted `data/auth/jwt_secret.json`).
- **Passwords**: PBKDF2-HMAC-SHA256 hashes (200 000 iterations) are shared.

## Run

```sh
go build -ldflags="-s -w" -o recrun .
./recrun            # listens on :8000 (PORT/HOST env override)
```

Run it from the repo root: `static/` (bundled assets) and `data/` (runtime
state, created on demand) are resolved relative to the working directory,
falling back to the executable's directory. `BASE_DIR` env overrides both.

Built-in RecFlare rooms are seeded from `static/rooms/` +
`static/room_subrooms/` on first start, exactly as in Python. The periodic
12-hour `data/` tar.gz archive (in `archives/`, `ARCHIVE_KEEP` env) runs at
startup and every 12 h after.

Local config with credentials — `static/discord.json` (webhook URL) and
`static/photon.json` (Photon app ids) — is gitignored; copy the
corresponding `static/*.example.json` template, or use the
`PHOTON_REALTIME_APP_ID` / `PHOTON_VOICE_APP_ID` / `PHOTON_CHAT_APP_ID` /
`PHOTON_REGION` env vars for Photon. Both files are read per-request and
are optional (safe empty defaults when absent). Voice is configured the
same way in `static/voice.json` (copy `static/voice.example.json`): it
controls the UDP voice media server started alongside HTTP; absent or
`enabled: false` disables it, and `/player/connection-info` then hands
out empty `voiceConnectionInfo`/`voiceServerId`. `publicHost` must be
an IP literal (e.g. the VPS IPv4): stock clients `IPAddress.Parse` it
and reject hostnames, failing room load with `FailedToConnectToVoice`.
`logPackets: true` logs every received voice packet for protocol
debugging.

Environment variables (same names/defaults as Python): `PORT` (8000),
`HOST`, `JWT_SECRET`, `ARCHIVE_KEEP`, `R2_BASE_URL`, `IMG_SIGNING_ENABLED`,
`IMG_SIGNING_KEY`, `ADMIN_SESSION_HOURS`, `PUBLIC_SITE_URL`,
`UPLOAD_MAX_BYTES`, `PHOTON_*`, plus the per-feature vars the
handlers read. See the Python sources for the full list; the Go code reads
the same names at the same sites.

## Layout

Single `package main` at the repo root (~40 000 lines):

| File(s) | Python origin |
|---|---|
| `main.go`, `router.go`, `routes_register.go` | `main.py` (CORS, trailing-slash equivalence, 500 handler, catch-all `{}` fallback, mount order) |
| `storage.go`, `helpers.go` | `storage.py`, shared conversion/time helpers |
| `auth.go`, `websocket.go`, `notifications.go` | `auth_utils.py`, SignalR hub plumbing |
| `constants.go`, `progression.go`, `profanity.go`, `dormnames.go` | same-named modules |
| `challengerotation.go`, `storecatalog.go`, `pyrandom.go` | weekly challenges + store catalog; `pyrandom.go` reproduces CPython's `random.Random` bit-for-bit so seeded draws match |
| `roomseeds.go`, `roomdowngrade.go`, `roomimport.go`, `dataarchive.go` | room seeding, protobuf scene downgrade, RecFlare/file import, backups |
| `routes_<service>.go` | one file per Python router in `routes/` (`api.py` split into `routes_api1/2/3.go`, `econ.py` into `routes_econ1/2.go`, `rooms.py` into `routes_rooms.go` + `routes_rooms2.go`) |
| `static/`, `specs/` | bundled assets and OpenAPI specs, copied unchanged |
| `difftest/` | differential test harness vs the Python server (see below) |

## Verified parity

`difftest/` contains the harness used to verify this port: it runs the
Python server (uvicorn, port 18001) and the Go server (port 18002) on
identical copies of a data snapshot with a shared `JWT_SECRET`, then plays
identical request sequences at both and compares status + body (volatile
values — timestamps, UUIDs, JWTs, random usernames/nonces — normalized).

Results on the final build:

- `difftest.py` — unauthenticated core reads: **40/40**
- `difftest2.py` — authenticated flows (auth grants incl. refresh-token
  rotation/reuse, accounts, progression/gifts, social, chat, clubs,
  rooms+matchmaking, econ, admin/settings/AI): **127/127**
- `difftest3.py unauth` — every GET route in the Python sources: **324/324**
- `difftest3.py auth` — every GET route authenticated: **324/324**
- `difftest4.py` — every non-GET route with an empty body: **328/328**
- `difftest5.py` — SignalR websocket flow incl. live notification delivery,
  admin token login + byte-identical dashboard, `/import/files` room import
  with byte-identical scene-downgrade output, storage upload, image
  range/ETag/transform (500+ status/body comparisons, 0 failures)

Also verified: Python-issued ↔ Go-issued JWT cross-verification, and the
Python server reading a Go-written data directory unchanged.

To reproduce: build the binary to `/tmp/opencode/recrun`, prepare a Python
venv with `requirements.txt` + `httpx` + `python-multipart` at
`/tmp/opencode/pyvenv`, then:

```sh
bash difftest/restart.sh   # fresh identical snapshots, both servers up
python3 difftest/difftest2.py
```

## Size

| | Python (uvicorn) | Go |
|---|---|---|
| Idle RSS | ~82 MB | ~26 MB |
| Install | CPython + venv (FastAPI, Uvicorn, Pillow, cryptography, websockets, …) | one static binary, 11 MB stripped, no dependencies |

## Known deviations

Deliberate or unavoidable, all JSON-semantic unless noted:

- `/openapi.json` and `/docs` are not served (the catch-all answers `{}`
  like any unknown path). Game clients never call them.
- JSON object key order follows Go map encoding (sorted) instead of
  Python dict insertion order; response/file *content* is otherwise equal.
  A few embedded JSON-in-string payloads (e.g. challenge `Config`) are
  emitted with structs to stay byte-identical.
- Integral floats serialize as `0` instead of Python's `0.0` (JSON-equal).
- Image transforms (resize/crop) use a Go Lanczos-3 resampler and Go's
  PNG/JPEG encoders: pixels match Pillow closely (mean channel error
  < 0.3/255 on the tested transform) but encoded bytes differ. WebP/BMP/
  TIFF sources cannot be decoded by the stdlib and are served untransformed
  (the same fallback Python uses when Pillow fails).
- Python `int()` accepts unicode digits and underscores; the Go parsers
  accept ASCII forms (the realistic client inputs are unaffected).
- Log formatting (`[unimplemented]`/`[exception]` dumps) mirrors the
  Python lines but header maps/stack traces are Go-formatted.
- New-account usernames are generated from word lists
  (`RecrunPlayer1234`, `PixelRunnerPrime482`, … — see
  `RandomUsernameCandidate` in `helpers.go`) instead of Python's
  `user1234567890` shape. The uniqueness check against stored accounts
  is unchanged.

## Development notes

`docs/PORTING.md` is the helper-API contract the port was written against
(Ctx/router/storage/conversion semantics) — read it before changing route
code. Python helper naming maps to Go as `<prefix><CamelCase>` per module
(e.g. `roomsDto`, `econTokenBalance`, `apiBearerClaims`).

The Python-only developer scripts in the original repo (`scripts/verify_*`,
repair/import helpers) were **not** ported: they are in-process TestClient
tools, not part of the server. Their scenarios are covered by `difftest/`.
