#!/bin/bash
# Calls between browsers on separate networks, through the TURN server as it is
# deployed. Needs Docker Desktop, Go, Node and ffmpeg. Everything is on this
# machine and has its own database; down removes the containers and networks.
#   run.sh up | test | down | api SETTING=value...
#
#   network a: Ben, and a2 after he changes network   -- TURN --   network b: Asha,
#                                                                  and Ben once more
set -euo pipefail
cd "$(dirname "$0")"; HERE=$PWD; TURN=$(cd .. && pwd); ROOT=$(cd ../../.. && pwd); RUN=$HERE/.run
API=28491 WEB=23021 DB_PORT=55591 P=jobshout-turn-test
BROWSER=mcr.microsoft.com/playwright:v1.59.1-noble
COTURN=$(sed -n 's/^ *image: //p' "$TURN/docker-compose.yml")
mkdir -p "$RUN/sound"
[ -f "$RUN/env" ] || (umask 077; for k in JWT_SECRET SEED_PASSWORD PHONE_TURN_SECRET; do echo "$k=$(openssl rand -hex 24)"; done > "$RUN/env")
set -a; . "$RUN/env"; set +a

start() { # name, folder, command...
  local n=$1 d=$2; shift 2
  (cd "$d" && exec nohup "$@" > "$RUN/$n.log" 2>&1) & echo $! > "$RUN/$n.pid"
}
stop() {
  local pid; pid=$(cat "$RUN/$1.pid" 2>/dev/null || true)
  [ -n "$pid" ] || return 0
  pkill -P "$pid" || true; kill "$pid" 2>/dev/null || true
  : > "$RUN/$1.pid"
}
wait_for() { for _ in $(seq 240); do curl -s -o /dev/null "$2" && return; sleep 0.5; done; echo "$1 did not start: see $RUN/$1.log" >&2; exit 1; }
api() {
  stop api; sleep 1
  # A clean environment: it must not pick up keys for anything real.
  start api "$ROOT/server" env -i PATH="$PATH" HOME="$HOME" SERVER_PORT="127.0.0.1:$API" JWT_SECRET="$JWT_SECRET" \
    DATABASE_URL="postgres://postgres:dev@127.0.0.1:$DB_PORT/phone?sslmode=disable" CORS_ORIGINS="http://localhost:$WEB" \
    PHONE_ENABLED=true PHONE_RECONNECT_ENABLED=true PHONE_TURN_ENABLED=true PHONE_TURN_SECRET="$PHONE_TURN_SECRET" \
    PHONE_TURN_URLS="turn:198.51.100.10:3478?transport=udp,turn:198.51.100.10:3478?transport=tcp" "$@" "$RUN/api"
  wait_for api "http://127.0.0.1:$API/health"
}
agent() { # name, microphone, port, network
  docker run -d --name $P-$1 --network name=$P-ctl-$1,gw-priority=1 -p 127.0.0.1:$3:9000 -p 127.0.0.1:$(($3 + 1)):9001 --init --ipc=host \
    --add-host=host.docker.internal:host-gateway -e MIC=$2 -e PORTS=$API,$WEB -v "$HERE/agent.mjs:/agent.mjs:ro" -v "$RUN/sound:/sound:ro" \
    -v "$ROOT/web/nextjs/node_modules:/web/node_modules:ro" -v "$ROOT/web/nextjs/package.json:/web/package.json:ro" $BROWSER node /agent.mjs >/dev/null
  docker network connect $P-$4 $P-$1
  # The way to TURN is this network, as it would be through its router.
  docker run --rm --user 0 --cap-add NET_ADMIN --net container:$P-$1 --entrypoint ip $COTURN route add 198.51.100.10 via "$(docker inspect -f "{{(index .NetworkSettings.Networks \"$P-$4\").IPAddress}}" $P-turn)"
}

case "${1:-}" in
up)
  for n in "ben 1300" "asha 500"; do set -- $n
    # Beeps, not a steady tone: noise suppression removes those.
    ffmpeg -v error -y -f lavfi -i "aevalsrc='0.5*sin(2*PI*$2*t)*lt(mod(t,0.5),0.25)':d=20:s=48000" "$RUN/sound/$1.wav"
  done
  mkdir -p "$RUN/tls"; openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=turn.test -keyout "$RUN/tls/privkey.pem" -out "$RUN/tls/fullchain.pem" 2>/dev/null
  chmod 644 "$RUN/tls/privkey.pem"
  (cd "$ROOT/server" && go build -o "$RUN/api" ./cmd/server) & build=$!
  docker run -d --name $P-db -e POSTGRES_PASSWORD=dev -e POSTGRES_DB=phone -p 127.0.0.1:$DB_PORT:5432 pgvector/pgvector:pg16 >/dev/null
  docker network create --subnet 198.51.100.0/24 $P-wan >/dev/null
  i=0; for n in a b a2; do i=$((i + 1)); docker network create --subnet 10.91.$i.0/24 $P-$n >/dev/null; done
  for n in a b c; do docker network create $P-ctl-$n >/dev/null; done
  docker create --name $P-turn --network $P-wan --ip 198.51.100.10 --read-only --tmpfs /tmp --cap-drop ALL --cap-add NET_BIND_SERVICE --security-opt no-new-privileges \
    -v "$TURN/start.sh:/turn/start.sh:ro" -v "$TURN/turnserver.conf:/turn/turnserver.conf:ro" -e PHONE_TURN_SECRET \
    -v "$RUN/tls:/tls:ro" -e TLS_DIR=/tls -e REALM=turn.test -e LISTEN_IP=198.51.100.10 -e DENY="203.0.113.7 203.0.113.20-203.0.113.30" --entrypoint sh $COTURN /turn/start.sh >/dev/null
  i=0; for n in a b a2; do i=$((i + 1)); docker network connect --ip 10.91.$i.10 $P-$n $P-turn; done
  docker start $P-turn >/dev/null; sleep 1
  [ "$(docker inspect -f '{{.State.Running}}' $P-turn)" = true ] || { docker logs $P-turn; exit 1; }
  agent a ben 29100 a; docker network connect $P-a2 $P-a # test.mjs turns one of the two off
  agent b asha 29110 b; agent c ben 29120 b
  until docker exec $P-db pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; do sleep 0.5; done
  wait $build
  start web "$ROOT/web/nextjs" env NEXT_PUBLIC_API_URL="http://localhost:$API" NEXT_PUBLIC_WS_URL="ws://localhost:$API" node node_modules/.bin/next dev -H 127.0.0.1 -p $WEB
  api
  wait_for web "http://127.0.0.1:$WEB/login"
  echo ready ;;
api) shift; api "$@" ;; # restarts it, such as with PHONE_TURN_ENABLED=false
test) node test.mjs ;;
down)
  stop web; stop api
  docker rm -fv $P-db $P-turn $P-a $P-b $P-c >/dev/null 2>&1 || true
  for n in wan a b a2 ctl-a ctl-b ctl-c; do docker network rm $P-$n >/dev/null 2>&1 || true; done
  echo "stopped; logs and made-up passwords are still in $RUN" ;;
*) sed -n 2,5p run.sh; exit 2 ;;
esac
