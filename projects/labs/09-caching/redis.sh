#!/usr/bin/env bash
# What Redis keeps after a crash, how it evicts, and how it tells clients that a
# key has changed. Uses containers of its own.   ./redis.sh   (about 30 seconds)
set -euo pipefail
c=bem-cache-drill
trap 'docker rm -fv $c >/dev/null 2>&1 || true' EXIT
start() { docker rm -fv $c >/dev/null 2>&1 || true; docker run -d --name $c redis:8.12.2 redis-server "$@" >/dev/null; until docker exec $c redis-cli ping >/dev/null 2>&1; do sleep 0.1; done; }
cli() { docker exec -i $c redis-cli "$@"; }

echo "1. SIGKILL during a stream of INCRs: the last number that was confirmed, and the number after the restart"
for mode in "--save ''" "--appendonly yes --appendfsync everysec" "--appendonly yes --appendfsync always"; do
  eval "start $mode"
  # The client runs inside the container and writes each answer to a file on the host.
  out=$(mktemp)
  (docker exec $c sh -c 'yes INCR n | redis-cli' > "$out" 2>/dev/null || true) &
  sleep 3
  docker kill -s KILL $c >/dev/null; wait
  docker start $c >/dev/null; until cli ping 2>/dev/null | grep -q PONG; do sleep 0.1; done
  printf '   %-44s confirmed %8s   after the restart %8s\n' "$mode" "$(grep -E '^[0-9]+$' "$out" | tail -1)" "$(cli get n | sed 's/^$/nothing/')"
  rm -f "$out"
done

echo "2. eviction: 100,000 keys, memory for about half of them; the first 20,000 are read again and again"
popular() { seq 0 19999 | awk -v c="$1" '{print c " k:" $1}'; }
for policy in noeviction allkeys-lru allkeys-lfu allkeys-random; do
  start --save '' --maxmemory 7mb --maxmemory-policy $policy
  for part in 0 1 2 3 4; do
    seq $((part * 20000)) $((part * 20000 + 19999)) | awk '{printf "SET k:%d %050d\n", $1, $1}' | cli --pipe >/dev/null 2>&1 || true
    for i in 1 2 3; do popular GET | cli --pipe >/dev/null 2>&1; done
  done
  stat() { cli info "$1" | tr -d '\r' | sed -n "s/^$2://p"; }
  echo "   $policy: $(cli dbsize) keys left, $(popular EXISTS | cli | grep -c 1 || true) of the 20,000 popular ones, evicted $(stat stats evicted_keys)"
  [ $policy = noeviction ] && echo "      one more SET: $(cli set another 1 2>&1)"
done

echo "3. client-side caching: Redis tells a connection that a key which it has read was changed"
start --save ''
cli set price 10 >/dev/null
seen=$(mktemp)
{ echo "HELLO 3"; echo "CLIENT TRACKING ON"; echo "GET price"; sleep 0.5; echo "PING"; sleep 0.5; } | cli --show-pushes yes > "$seen" &
sleep 0.3; cli set price 12 >/dev/null; wait %% 2>/dev/null || true
tail -6 "$seen" | sed 's/^/   /'; rm -f "$seen"
