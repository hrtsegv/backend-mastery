#!/bin/bash
# Chapter 9: three things that surprise people about replication.
#   1. a query on the replica is cancelled by a VACUUM on the primary
#   2. a replica that is away makes the primary keep its WAL
#   3. logical replication copies rows, not schema changes or sequences
# About 40 seconds.
set -euo pipefail
cd "$(dirname "$0")"
on() { local s=$1 db=$2; shift 2; docker compose exec -T "$s" psql -U postgres -d "$db" -XqAt "$@" 2>&1; }
P="on primary lab"; R="on replica lab"

echo "--- 1. Replay conflict (the replica waits 2 s for queries instead of the default 30 s)"
$P -c "DROP TABLE IF EXISTS rc" -c "CREATE TABLE rc AS SELECT i AS id, 0 AS n FROM generate_series(1, 1000) i" >/dev/null
$R -c "ALTER SYSTEM SET max_standby_streaming_delay = '2s'" -c "SELECT pg_reload_conf()" >/dev/null; sleep 1
$R -c "BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT count(*) FROM rc; SELECT pg_sleep(8); COMMIT" &
sleep 1
$P -c "UPDATE rc SET n = 1" -c "VACUUM rc"
$P -c "CREATE TABLE marker (id int)"
for t in 1 2 3; do sleep 1; echo "   $t s after the VACUUM, the replica is $($P -c "SELECT pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn)) FROM pg_stat_replication") behind"; done
wait || true
$R -c "ALTER SYSTEM RESET max_standby_streaming_delay" -c "SELECT pg_reload_conf()" >/dev/null
$P -c "DROP TABLE marker, rc"

echo "--- 2. A replica that is away"
docker compose stop replica 2>/dev/null
$P -c "CREATE TABLE bulk (pad text)" -c "INSERT INTO bulk SELECT repeat('x', 500) FROM generate_series(1, 1000000)" -c "CHECKPOINT"
$P -c "SELECT '   slot ' || slot_name || ': active=' || active || ', keeps ' || pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) || ' of WAL, status ' || wal_status || ', limit ' || current_setting('max_slot_wal_keep_size') FROM pg_replication_slots"
docker compose start replica 2>/dev/null
start=$SECONDS
until [ "$($P -c "SELECT count(*) FROM pg_stat_replication WHERE replay_lsn >= pg_current_wal_lsn()")" = 1 ]; do sleep 0.3; done
echo "   the replica is back and has caught up after $((SECONDS - start)) s"
$P -c "DROP TABLE bulk"

echo "--- 3. Logical replication into a second database"
$P -c "DROP DATABASE IF EXISTS lab_copy" -c "CREATE DATABASE lab_copy" -c "DROP TABLE IF EXISTS items" 2>&1 | grep -v NOTICE || true
for db in lab lab_copy; do on primary $db -c "CREATE TABLE items (id bigserial PRIMARY KEY, name text)"; done
$P -c "CREATE PUBLICATION items_pub FOR TABLE items" -c "SELECT pg_create_logical_replication_slot('items_slot', 'pgoutput')" >/dev/null
on primary lab_copy -c "CREATE SUBSCRIPTION items_sub CONNECTION 'host=127.0.0.1 dbname=lab user=postgres password=lab' PUBLICATION items_pub WITH (create_slot = false, slot_name = 'items_slot')" >/dev/null
$P -c "INSERT INTO items (name) SELECT 'item ' || i FROM generate_series(1, 100) i"; sleep 2
echo "   rows in the copy: $(on primary lab_copy -c 'SELECT count(*) FROM items'); next id: source $($P -c "SELECT last_value FROM items_id_seq"), copy $(on primary lab_copy -c "SELECT last_value FROM items_id_seq")"
$P -c "ALTER TABLE items ADD COLUMN price int" -c "INSERT INTO items (name, price) VALUES ('new', 5)"; sleep 2
echo "   after adding a column on the source, rows in the copy: $(on primary lab_copy -c 'SELECT count(*) FROM items')"
docker compose logs --no-log-prefix --since 5s primary | grep -m1 -o 'logical replication target.*' | sed 's/^/   log: /'
on primary lab_copy -c "ALTER TABLE items ADD COLUMN price int"; sleep 6
echo "   after adding it to the copy too: $(on primary lab_copy -c 'SELECT count(*) FROM items')"
on primary lab_copy -c "DROP SUBSCRIPTION items_sub" 
$P -c "DROP PUBLICATION items_pub" -c "DROP TABLE items" -c "DROP DATABASE lab_copy"
