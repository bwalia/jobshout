#!/bin/bash
# Runs the whole receptionist on this machine: database, phone system, speech,
# API and voice service. Usage: run.sh up | down | seed | status
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT="$(cd .. && pwd)"
RUN="$PWD/.run"
PY="${VOICE_PYTHON:-$PWD/.venv/bin/python}"
WHISPER_MODEL="${WHISPER_MODEL:-$PWD/.run/ggml-base.en.bin}"
API_PORT="${API_PORT:-8281}"
STT_PORT="${STT_PORT:-8178}"
mkdir -p "$RUN"

# Made once per machine and never committed.
if [ ! -f "$RUN/env" ]; then
  (umask 077; for k in VOICE_PASSWORD SIP_PASSWORD RECEPTIONIST_VOICE_SECRET JWT_SECRET SEED_PASSWORD; do
    echo "$k=$(openssl rand -hex 24)"; done > "$RUN/env")
fi
set -a; . "$RUN/env"; set +a
# Docker on a Mac only sees folders under your home.
export CALL_AUDIO="${CALL_AUDIO:-$RUN/clips}" CALL_OUT="${CALL_OUT:-$RUN/out}"
mkdir -p "$CALL_AUDIO" "$CALL_OUT"

compose() { docker compose -f local/docker-compose.yml "$@"; }

start() { # name, folder, command...
  local name=$1 dir=$2; shift 2
  if [ -f "$RUN/$name.pid" ] && kill -0 "$(cat "$RUN/$name.pid")" 2>/dev/null; then return; fi
  (cd "$dir" && exec nohup "$@" > "$RUN/$name.log" 2>&1) &
  echo $! > "$RUN/$name.pid"
}

stop() {
  [ -f "$RUN/$1.pid" ] || return 0
  kill "$(cat "$RUN/$1.pid")" 2>/dev/null || true
  rm -f "$RUN/$1.pid"
}

wait_for() { # name, url
  for _ in $(seq 1 120); do curl -s -o /dev/null "$2" && return; sleep 0.5; done
  echo "$1 did not start; see $RUN/$1.log" >&2; exit 1
}

up_voice() {
  RECEPTIONIST_API_URL="http://127.0.0.1:$API_PORT/api/v1/receptionist-voice" \
  STT_URL="http://127.0.0.1:$STT_PORT/inference" start voice "$PWD" "$PY" -m app.main
}

case "${1:-}" in
up)
  compose up -d db asterisk
  (cd "$ROOT/server" && go build -o "$RUN/api" ./cmd/server)
  start stt "$PWD" whisper-server -m "$WHISPER_MODEL" --host 127.0.0.1 --port "$STT_PORT" -t 4 -l en -nt
  # A clean environment: this API must not pick up keys for anything real.
  start api "$ROOT/server" env -i PATH="$PATH" HOME="$HOME" SERVER_PORT="127.0.0.1:$API_PORT" \
    DATABASE_URL="postgres://postgres:dev@127.0.0.1:${RECEPTIONIST_PG_PORT:-55471}/receptionist?sslmode=disable" \
    JWT_SECRET="$JWT_SECRET" OLLAMA_BASE_URL="${OLLAMA_BASE_URL:-http://localhost:11434}" \
    RECEPTIONIST_ENABLED=true RECEPTIONIST_ORGS="$(cat "$RUN/org" 2>/dev/null)" RECEPTIONIST_VOICE_SECRET="$RECEPTIONIST_VOICE_SECRET" \
    RECEPTIONIST_MODEL="${RECEPTIONIST_MODEL:-llama3.2:3b}" "$RUN/api"
  up_voice
  wait_for stt "http://127.0.0.1:$STT_PORT/"
  wait_for api "http://127.0.0.1:$API_PORT/api/v1/receptionist-voice/calls"
  wait_for voice "http://127.0.0.1:${VOICE_PORT:-8775}/health"
  echo ready ;;
restart) stop voice; stop api; sleep 1; exec "$0" up ;;
voice) stop voice; up_voice; wait_for voice "http://127.0.0.1:${VOICE_PORT:-8775}/health"; echo ready ;;
seed)
  # The receptionist is off in every workspace until the server names it.
  export API="http://127.0.0.1:$API_PORT/api/v1"
  org="$(python3 local/seed.py org)"
  if [ "$org" != "$(cat "$RUN/org" 2>/dev/null)" ]; then
    echo "$org" > "$RUN/org"; stop api; sleep 1; "$0" up
  fi
  python3 local/seed.py ;;
call) # number, steps.json, name  (clips and steps in .run/clips, results in .run/out)
  compose run --rm --no-deps caller "$2" "/audio/$3" "/out/$4" ;;
down) for n in voice api stt; do stop "$n"; done; compose down "${@:2}" ;;
status) for n in voice api stt; do kill -0 "$(cat "$RUN/$n.pid" 2>/dev/null)" 2>/dev/null && echo "$n up" || echo "$n down"; done; compose ps ;;
*) echo "usage: run.sh up | down [-v] | restart | voice | seed | call NUMBER STEPS OUT | status"; exit 2 ;;
esac
