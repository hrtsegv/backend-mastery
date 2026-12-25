#!/bin/bash
# Chapter 8: kill the primary with SIGKILL during a stream of commits, restart
# it, and compare what the client was told with what survived.
#
#   ./crash.sh on      every acknowledged commit waits for the WAL flush
#   ./crash.sh off     commits are acknowledged before the flush
#
# This kills every PostgreSQL process, so it tests crash recovery. The kernel
# survives, so it is not a power-loss test (Module 07, Chapter 2).
set -euo pipefail
cd "$(dirname "$0")"
mode=${1:-on}
psql() { docker compose exec -T primary psql -h 127.0.0.1 -U postgres -d lab -XqAt "$@"; }
export PGPASSWORD=lab
psql -c "DROP TABLE IF EXISTS crash_test" -c "CREATE TABLE crash_test (id int PRIMARY KEY)" 2>/dev/null
# Each acknowledged INSERT prints its id to this terminal's file.
acked=$(mktemp)
seq 1 200000 | awk -v m="$mode" 'BEGIN{print "SET synchronous_commit = " m ";"} {print "INSERT INTO crash_test VALUES (" $1 ") RETURNING id;"}' |
  docker compose exec -T -e PGPASSWORD=lab primary psql -h 127.0.0.1 -U postgres -d lab -XqAt >"$acked" 2>/dev/null &
client=$!
sleep 3
docker compose kill -s KILL primary 2>/dev/null
wait $client || true
docker compose up -d --wait primary 2>/dev/null
last=$(grep -E '^[0-9]+$' "$acked" | tail -1)
kept=$(psql -c "SELECT coalesce(max(id), 0) FROM crash_test")
echo "synchronous_commit=$mode: last id acknowledged to the client: $last; highest id after recovery: $kept; lost: $((last > kept ? last - kept : 0))"
docker compose logs --no-log-prefix --tail 40 primary | grep -E 'not properly shut down|redo (starts|done)|ready to accept' | tail -4
psql -c "DROP TABLE crash_test"
rm -f "$acked"
