#!/bin/bash
# Chapters 8 and 9: what each promise at commit costs. pgbench runs inside the
# primary's container over a Unix socket; every transaction updates one random
# account, inserts one row and commits. About a minute.
set -euo pipefail
cd "$(dirname "$0")"
on() { docker compose exec -T primary "$@" 2>/dev/null; }
sql() { on psql -U postgres -d lab -XqAt -c "$1"; }
standbys() { sql "ALTER SYSTEM SET synchronous_standby_names = '$1'"; sql "SELECT pg_reload_conf()" >/dev/null; sleep 1; }
trap 'sql "ALTER SYSTEM RESET synchronous_standby_names"; sql "SELECT pg_reload_conf()" >/dev/null' EXIT
on pgbench -U postgres -d lab -i -s 20 -q >/dev/null
sql CHECKPOINT
printf '%-14s %-16s %8s %10s %12s\n' standby synchronous_commit clients tps latency
run() {
  for c in 1 16; do
    out=$(on env PGOPTIONS="-c synchronous_commit=$2" pgbench -U postgres -d lab -n -N -M prepared -c $c -j $((c < 8 ? c : 8)) -T 5)
    printf '%-14s %-18s %8d %10.0f %9.2f ms\n' "$1" "$2" $c "$(awk '/^tps/{print $3}' <<<"$out")" "$(awk '/latency average/{print $4}' <<<"$out")"
  done
}
run asynchronous off
run asynchronous on
standbys '*'
run synchronous remote_write
run synchronous on
run synchronous remote_apply
