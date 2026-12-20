#!/bin/bash
# Restart both differential-test servers with fresh identical data snapshots.
# Env: PYREPO (python repo copy, default ../backend from this repo's parent,
# i.e. nextra to the Go repo), PYVENV (python venv with fastapi etc.),
# TESTDATA (data/ snapshot source, default $PYREPO/data), GOBIN (built binary).
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
GOREPO=$(dirname "$HERE")
PYREPO=${PYREPO:-$HOME/dev/backend}
PYVENV=${PYVENV:-/tmp/opencode/pyvenv}
TESTDATA=${TESTDATA:-$PYREPO/data}
GOBIN=${GOBIN:-/tmp/opencode/recrun}
PYWORK=/tmp/opencode/pysrv
GOWORK=/tmp/opencode/gosrv
for pid in $(pgrep -f "[u]vicorn main:app" 2>/dev/null); do kill "$pid" 2>/dev/null; done
for pid in $(pgrep -f "[/]tmp/opencode/recrun" 2>/dev/null); do kill "$pid" 2>/dev/null; done
sleep 1
rm -rf "$PYWORK" "$GOWORK"
mkdir -p "$PYWORK" "$GOWORK"
(cd "$PYREPO" && tar --exclude=.git --exclude=data --exclude=archives --exclude=__pycache__ --exclude=.venv -cf - .) | (cd "$PYWORK" && tar -xf -)
(cd "$GOREPO" && tar --exclude=.git --exclude=data --exclude=archives --exclude=difftest -cf - .) | (cd "$GOWORK" && tar -xf -)
cp -a "$TESTDATA" "$PYWORK/data"
cp -a "$TESTDATA" "$GOWORK/data"
cd "$PYWORK" && JWT_SECRET=diff-test-secret nohup "$PYVENV/bin/python" -m uvicorn main:app --host 127.0.0.1 --port 18001 > /tmp/opencode/py.log 2>&1 &
sleep 3
cd "$GOWORK" && JWT_SECRET=diff-test-secret PORT=18002 nohup "$GOBIN" > /tmp/opencode/go.log 2>&1 &
sleep 2
echo "py: $(curl -s http://127.0.0.1:18001/serverstats)"
echo "go: $(curl -s http://127.0.0.1:18002/serverstats)"
