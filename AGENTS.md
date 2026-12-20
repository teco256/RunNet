# RecRun Backend (Go) Engineering Guidelines

Go port of the RecRun game server (original: Python/FastAPI in `../backend`).
The Go server must stay wire-compatible with the Python one: same routes,
methods, JSON keys/casing, status codes, storage layout
(`data/<category>/<id>.json`, atomic writes) and token formats.

## Rules

1. **Stdlib only.** No external Go dependencies — `go.mod` stays empty.
2. **Single-port routing** with the mount order and prefixes from the
   Python `main.py` (see `routes_register.go`); `main.go` stays minimal
   (seed rooms, start archive loop, serve, graceful shutdown).
3. **Exact parity first.** Request/response shapes are produced from
   dynamic `Obj` maps (`map[string]any`) with `json.Number` preservation,
   mirroring the Python dict code. Verify any change with `difftest/`
   against the Python server before committing.
4. **Storage** goes through `storage.go` only; records are individual JSON
   files, written atomically (temp file + rename + fsync).
5. **Naming**: one `package main`; module helpers are prefixed per service
   (`roomsDto`, `econTokenBalance`, `apiBearerClaims`, …). Grep before
   adding new package-level names.
6. **Document every change** as a git commit whose message says what
   changed and where. The commit log is the activity log.
7. Run `gofmt -l .`, `go vet ./...` and `go test ./...` before committing.

See `docs/PORTING.md` for the helper-API contract (Ctx, router patterns,
python-semantics conversions) and `README.md` for run/verify instructions.
