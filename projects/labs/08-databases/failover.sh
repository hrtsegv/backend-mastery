#!/bin/bash
# Chapter 9: promote the replica while the old primary is still running, write
# to both, and look at the damage. Then rebuild the replica.
set -euo pipefail
cd "$(dirname "$0")"
on() { local s=$1; shift; docker compose exec -T "$s" psql -U postgres -d lab -XqAt "$@"; }
on primary -c "DROP TABLE IF EXISTS orders_fo" -c "CREATE TABLE orders_fo (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, note text)" \
           -c "INSERT INTO orders_fo (note) VALUES ('before failover')" 2>/dev/null
sleep 1
echo "1. the network between the servers fails; the primary keeps accepting orders"
docker network disconnect bem-pg_default bem-pg-replica-1
on primary -c "INSERT INTO orders_fo (note) VALUES ('acknowledged by the old primary, A')"
on primary -c "INSERT INTO orders_fo (note) VALUES ('acknowledged by the old primary, B')"
echo "   primary: $(on primary -c 'SELECT count(*) FROM orders_fo') orders, replica: $(on replica -c 'SELECT count(*) FROM orders_fo')"
echo "2. somebody decides that the primary is dead and promotes the replica"
on replica -c "SELECT pg_promote()" >/dev/null
echo "3. both servers now accept writes"
on primary -c "INSERT INTO orders_fo (note) VALUES ('written to the old primary after the failover')"
on replica -c "INSERT INTO orders_fo (note) VALUES ('written to the new primary')"
echo "   timelines: old primary $(on primary -c 'SELECT timeline_id FROM pg_control_checkpoint()'), new primary $(on replica -c "SELECT substr(pg_walfile_name(pg_current_wal_lsn()), 1, 8)")"
echo "   old primary:"; on primary -c "SELECT '     ' || id || '  ' || note FROM orders_fo ORDER BY id"
echo "   new primary:"; on replica -c "SELECT '     ' || id || '  ' || note FROM orders_fo ORDER BY id"
echo "4. rebuild the replica from the old primary"
docker compose rm -sf replica >/dev/null 2>&1
docker volume rm bem-pg_replica >/dev/null
# The old primary may still believe that the replica is connected, because its
# sender waits for a peer that is gone. Then the slot cannot be dropped yet.
while [ "$(on primary -c "SELECT count(pg_terminate_backend(active_pid)) FROM pg_replication_slots WHERE active")" != 0 ]; do sleep 1; done
on primary -c "SELECT pg_drop_replication_slot('replica1')" -c "DROP TABLE orders_fo" >/dev/null
docker compose up -d replica 2>/dev/null
for _ in $(seq 30); do
  [ "$(on primary -c "SELECT count(*) FROM pg_stat_replication WHERE state = 'streaming'")" = 1 ] && echo "   streaming again" && exit
  sleep 1
done
echo "   the replica is not back yet: check docker compose logs replica"
