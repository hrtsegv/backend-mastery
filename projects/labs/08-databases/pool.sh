#!/bin/bash
# Chapter 10: throughput against the number of connections, the memory of an
# idle connection, and the same work through PgBouncer. About a minute.
set -euo pipefail
cd "$(dirname "$0")"
db() { docker compose exec -T primary "$@" 2>/dev/null; }
via() { docker compose exec -T -e PGPASSWORD=lab pgbouncer "$@" 2>/dev/null; }
db pgbench -U postgres -d lab -i -s 20 -q >/dev/null
db psql -U postgres -d lab -Xqc CHECKPOINT
line() { awk -v n="$1" '/latency average/{l=$4} /^tps/{t=$3} END{printf "%-42s %9.0f tps %9.2f ms\n", n, t, l}'; }

echo "--- 1. Connections against throughput (16 hardware threads)"
for c in 1 8 16 32 64 256; do
  db pgbench -U postgres -d lab -n -S -M prepared -c $c -j $((c < 8 ? c : 8)) -T 3 | line "read one row, $c connections"
done
for c in 1 8 16 32 64 256; do
  db pgbench -U postgres -d lab -n -N -M prepared -c $c -j $((c < 8 ? c : 8)) -T 3 | line "update and commit, $c connections"
done

echo "--- 2. Private memory of a connection"
printf 'SELECT count(*) FROM pg_class;\n\\sleep 6 s\n' | docker compose exec -T primary sh -c 'cat > /tmp/idle.sql'
db pgbench -U postgres -d lab -n -c 100 -j 4 -T 5 -f /tmp/idle.sql >/dev/null &
sleep 3
docker compose exec -T -u postgres primary bash -c '
  n=0; kb=0
  for p in $(pgrep -f "^postgres: postgres lab"); do
    k=$(awk "/^Private_(Clean|Dirty)/{s+=\$2} END{print s+0}" /proc/$p/smaps_rollup 2>/dev/null) || continue
    n=$((n+1)); kb=$((kb+k))
  done; echo "$n server processes, $((kb/n)) kB of private memory each"'
wait

echo "--- 3. Many clients, directly and through PgBouncer (pool of 20)"
via pgbench -h primary -U postgres -d lab -n -S -M prepared -c 250 -j 8 -T 4 | line "250 clients, direct"
via pgbench -h 127.0.0.1 -p 6432 -U postgres -d lab -n -S -M prepared -c 250 -j 8 -T 4 | line "250 clients, PgBouncer"
via pgbench -h 127.0.0.1 -p 6432 -U postgres -d lab -n -S -M prepared -c 1000 -j 8 -T 4 | line "1000 clients, PgBouncer"
via pgbench -h primary -U postgres -d lab -n -S -C -c 16 -j 8 -T 3 | line "16 clients, new connection each time, direct"
via pgbench -h 127.0.0.1 -p 6432 -U postgres -d lab -n -S -C -c 16 -j 8 -T 3 | line "the same through PgBouncer"
