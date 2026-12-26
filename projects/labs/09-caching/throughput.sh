#!/usr/bin/env bash
# How many lookups per second? Redis with one thread, with I/O threads and with
# pipelining, and PostgreSQL by primary key. Each server is measured by its own
# tool in its own container, so no network is involved.   ./throughput.sh   (40 s)
set -euo pipefail
cd "$(dirname "$0")"
trap 'docker rm -fv bem-cache-io >/dev/null 2>&1 || true' EXIT
bench() { redis_c=$1; shift; docker exec $redis_c redis-benchmark -t get -r 100000 --threads 4 -q "$@" 2>/dev/null | tr '\r' '\n' | grep -a 'per second' | tail -1 | sed 's/^GET: //'; }
redis=$(docker compose ps -q redis)
for c in 1 16 64; do echo "Redis, $c clients:                      $(bench "$redis" -n $((c == 1 ? 60000 : 500000)) -c $c)"; done
echo "Redis, 16 clients, 16 GETs per request: $(bench "$redis" -n 4000000 -c 16 -P 16)"
docker run -d --rm --name bem-cache-io redis:8.12.2 redis-server --save "" --io-threads 4 >/dev/null
sleep 1
for c in 16 64; do echo "Redis with 4 I/O threads, $c clients:    $(bench bem-cache-io -n 1000000 -c $c)"; done
docker compose exec -T db bash -c '
  export PGPASSWORD=lab
  pgbench -i -s 5 -q -U postgres lab >/dev/null 2>&1
  for c in 1 16 64; do
    echo "PostgreSQL, $c clients:                 $(pgbench -h 127.0.0.1 -S -M prepared -c $c -j 8 -T 4 -U postgres lab 2>/dev/null | sed -n "s/^tps = \([0-9]*\).*/\1 per second/p")"
  done
  psql -q -U postgres lab -c "DROP TABLE pgbench_accounts, pgbench_branches, pgbench_tellers, pgbench_history"'
