#!/bin/bash
# Chapter 8: point-in-time recovery. In a throwaway cluster inside the primary's
# container: take a base backup, keep working, drop a table by mistake, and
# restore to the moment before the mistake. The lab database is not touched.
set -euo pipefail
cd "$(dirname "$0")"
docker compose exec -T -u postgres primary bash -s <<'IN'
set -euo pipefail
export PATH=$PATH:/usr/lib/postgresql/18/bin PGHOST=/tmp PGUSER=postgres
D=$(mktemp -d /tmp/pitr.XXXX); mkdir "$D/archive"
trap 'pg_ctl -D "$D/main" -m immediate stop >/dev/null 2>&1; pg_ctl -D "$D/restored" -m immediate stop >/dev/null 2>&1; rm -rf "$D"' EXIT
initdb -D "$D/main" -A trust >/dev/null
cat >>"$D/main/postgresql.conf" <<CONF
unix_socket_directories = '/tmp'
listen_addresses = ''
archive_mode = on
archive_command = 'test ! -f $D/archive/%f && cp %p $D/archive/%f'
CONF
pg_ctl -D "$D/main" -o "-p 5440" -l "$D/main.log" -w start >/dev/null
q() { psql -p "$1" -XqAt -c "$2"; }
q 5440 "CREATE TABLE orders (id int)"; q 5440 "INSERT INTO orders SELECT generate_series(1, 1000)"
echo "orders when the base backup is taken:  $(q 5440 'SELECT count(*) FROM orders')"
pg_basebackup -p 5440 -D "$D/restored" -c fast
q 5440 "INSERT INTO orders SELECT generate_series(1001, 1500)"
echo "orders just before the mistake:        $(q 5440 'SELECT count(*) FROM orders')"
T=$(q 5440 "SELECT clock_timestamp()"); sleep 1
q 5440 "DROP TABLE orders"; q 5440 "CREATE TABLE later (id int)"
q 5440 "SELECT pg_switch_wal()" >/dev/null; sleep 1
echo "the table is gone; restoring the backup and replaying the archive up to $T"
cat >>"$D/restored/postgresql.conf" <<CONF
restore_command = 'cp $D/archive/%f %p'
recovery_target_time = '$T'
recovery_target_action = 'promote'
CONF
touch "$D/restored/recovery.signal"
pg_ctl -D "$D/restored" -o "-p 5441" -l "$D/restored.log" -w start >/dev/null
until [ "$(q 5441 'SELECT pg_is_in_recovery()')" = f ]; do sleep 0.2; done
echo "orders in the restored cluster:        $(q 5441 'SELECT count(*) FROM orders')"
grep -E 'recovery stopping|last completed|selected new timeline' "$D/restored.log" | sed 's/^.*LOG: */  /'
IN
