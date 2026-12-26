#!/bin/bash
# Seven backups that all report success, seven checks, and a repair without losing new orders.
# Runs a PostgreSQL server of its own inside a container, and leaves nothing behind.
#
#   ./restorelab/run.sh        from projects/labs/17-reliability, about a minute
set -u
export PGOPTIONS="-c client_min_messages=warning"
export PGUSER=postgres PGDATA=/tmp/main LC_ALL=C.UTF-8
W=/tmp/w; mkdir -p $W; cd $W
q() { psql -XqAt -v ON_ERROR_STOP=1 "$@"; }
now() { date +%s.%N; }
since() { awk -v a="$1" -v b="$(now)" 'BEGIN{printf "%.1f", b-a}'; }

initdb -U postgres --auth=trust >/dev/null
echo "host all app 127.0.0.1/32 scram-sha-256" | cat - $PGDATA/pg_hba.conf > hba && cp hba $PGDATA/pg_hba.conf
pg_ctl -w -l $W/log -o "-c shared_buffers=512MB -c maintenance_work_mem=256MB -c max_wal_size=8GB -c fsync=off" start >/dev/null

q postgres <<'SQL' || exit 1
CREATE ROLE app LOGIN PASSWORD 'secret';
CREATE DATABASE shop OWNER app;
SQL
q shop <<'SQL' || exit 1
SET ROLE app;
CREATE TABLE customers (id bigint PRIMARY KEY, name text, city text);
CREATE TABLE orders (id bigint PRIMARY KEY, customer_id bigint REFERENCES customers, status text NOT NULL, amount int NOT NULL, note text, created timestamptz NOT NULL);
INSERT INTO customers SELECT i, 'customer ' || i, 'city ' || i % 500 FROM generate_series(1::bigint, 100000) i;
INSERT INTO orders SELECT i, 1 + i * 7919 % 100000, 'paid', i % 9000, md5(i::text), timestamptz '2026-12-26 08:00+00' - (2000000 - i) * interval '20 s' FROM generate_series(1::bigint, 2000000) i;
CREATE INDEX ON orders (customer_id, created);
SQL
q shop -c "VACUUM ANALYZE"
pg_dump -Fc -Z1 shop > yesterday.dump                    # the last good one, and the old one of case 5
q shop <<'SQL' || exit 1
SET ROLE app;
INSERT INTO orders SELECT i, 1 + i * 7919 % 100000, 'paid', i % 9000, md5(i::text), timestamptz '2026-12-26 08:00+00' + (i - 2000000) * interval '20 s' FROM generate_series(2000001::bigint, 2004320) i;
CREATE TABLE payments (order_id bigint PRIMARY KEY REFERENCES orders, provider text);
INSERT INTO payments SELECT id, 'bank' FROM orders WHERE id > 2000000;
SQL
echo "The shop: $(q shop -c "SELECT count(*) FROM orders") orders, $(q shop -c "SELECT pg_size_pretty(pg_database_size('shop'))")"

# ---------------------------------------------------------------- 1. the backups
# The job is one line in a crontab: it runs the command and writes "ok" if the exit status is 0.
job() { local name=$1; shift; if bash -c "$*" 2>>job.log; then echo ok > $name.job; else echo FAILED > $name.job; fi; }
t=$(now); job good            "pg_dump -Fc -Z1 shop > good.dump"; dump=$(since $t)
job password        "PGPASSWORD=changed pg_dump -h 127.0.0.1 -U app -Fc shop | cat > password.dump"
job tables          "pg_dump -Fc -Z1 -t customers -t orders shop > tables.dump"
job old             "cp yesterday.dump old.dump"
job cut             "head -c \$(( \$(stat -c %s good.dump) * 93 / 100 )) good.dump > cut.dump"
job flipped         "cp good.dump flipped.dump"
printf '\x55\x55\x55\x55\x55\x55\x55\x55' | dd of=flipped.dump bs=1 seek=$(( $(stat -c %s good.dump) / 2 )) conv=notrunc 2>/dev/null
job roles           "cp good.dump roles.dump"             # the roles are not in the dump at all

size=$(stat -c %s yesterday.dump)
check() { # name, restored server
  local f=$1.dump s="" errors
  row() { s+=$(printf ' %-11s' "$1"); }
  row "$(cat $1.job)"
  [ -s $f ] && row ok || row "FAILED"
  [ $(stat -c %s $f) -ge $(( size * 9 / 10 )) ] && row ok || row "FAILED"
  pg_restore -l $f >/dev/null 2>&1 && row ok || row "FAILED"
  # An empty server of its own. In all cases but one, the roles are created first.
  local d=/tmp/r-$1 p=$2
  initdb -D $d -U postgres --auth=trust >/dev/null
  cp hba $d/pg_hba.conf
  pg_ctl -w -D $d -l $W/log-$1 -o "-p $p -c fsync=off -c maintenance_work_mem=256MB -c max_wal_size=8GB" start >/dev/null
  [ $1 = roles ] || q -p $p postgres -c "CREATE ROLE app LOGIN PASSWORD 'secret'"
  q -p $p postgres -c "CREATE DATABASE shop"
  pg_restore -p $p -j2 -d shop $f 2>errors-$1 && row ok || row "FAILED"
  local got=$(q -p $p shop -c "SELECT count(*), max(created) FROM orders" 2>/dev/null) pay=$(q -p $p shop -c "SELECT count(*) FROM payments" 2>/dev/null)
  [ "$got/$pay" = "$want" ] && row ok || row "FAILED"
  PGPASSWORD=secret q -h 127.0.0.1 -p $p -U app shop -c "BEGIN; INSERT INTO orders VALUES (0, 1, 'new', 1, '', now()); INSERT INTO payments VALUES (0, 'bank'); ROLLBACK" >/dev/null 2>&1 && row ok || row "FAILED"
  pg_ctl -D $d -m immediate stop >/dev/null; rm -rf $d
  printf '   %-34s%s\n' "$3" "$s" > row-$1
}
want="$(q shop -c "SELECT count(*), max(created) FROM orders")/$(q shop -c "SELECT count(*) FROM payments")"
echo; echo "1. Which check finds which broken backup? Every job has written its line into the log"
printf '   %-34s %-11s %-11s %-11s %-11s %-11s %-11s %-11s\n' "" "the job" "not empty" "size as" "table of" "restores" "all rows," "the shop"
printf '   %-34s %-11s %-11s %-11s %-11s %-11s %-11s %-11s\n' "" "says" "" "yesterday" "contents" "w/o errors" "newest too" "can write"
check good     5501 "a good one" &
check password 5502 "password changed, in a pipe" &
check cut      5503 "upload cut off at 93%" &
check flipped  5504 "8 bytes changed in the middle" &
wait
check tables   5505 "list of tables from last year" &
check old      5506 "yesterday's file again" &
check roles    5507 "the roles were forgotten" &
wait
for n in good password cut flipped tables old roles; do cat row-$n; done

# ---------------------------------------------------------------- 2. how long does it take?
echo; echo "2. How long? A dump of $(( $(stat -c %s good.dump) / 1000000 )) MB"
echo "   writing the dump: $dump s"
for j in 1 8; do
  q postgres -c "DROP DATABASE IF EXISTS again" -c "CREATE DATABASE again"
  t=$(now); pg_restore -j$j -d again good.dump; echo "   restoring it with $j worker(s): $(since $t) s"
done
q postgres -c "DROP DATABASE again"
t=$(now); pg_basebackup -D /tmp/base --checkpoint=fast -X stream; echo "   copying the files instead (pg_basebackup): $(since $t) s for $(du -sm /tmp/base | cut -f1) MB"

# ---------------------------------------------------------------- 3. a wrong UPDATE, noticed late
echo; echo "3. A wrong UPDATE, noticed hours later"
q postgres -c "CREATE DATABASE aside"; pg_restore -j8 -d aside good.dump      # the state right before the mistake
xid=$(q shop -c "BEGIN; UPDATE orders SET status = 'canceled' WHERE amount < 50; SELECT pg_current_xact_id(); COMMIT" | tail -1)
hit=$(q shop -c "SELECT count(*) FROM orders WHERE xmin = '$xid'")
q shop <<'SQL' || exit 1
-- Life goes on: new orders, and some of the wrong ones are changed again for good reasons.
INSERT INTO orders SELECT i, 1 + i * 7919 % 100000, 'paid', 100 + i % 900, md5(i::text), timestamptz '2026-12-27 08:00+00' + (i - 2004320) * interval '20 s' FROM generate_series(2004321::bigint, 2005500) i;
UPDATE orders SET status = 'refunded' WHERE status = 'canceled' AND id % 25 = 0;
SQL
echo "   wrongly changed: $hit orders. Since then: 1180 new orders, $(q shop -c "SELECT count(*) FROM orders WHERE status = 'refunded'") of the wrong ones changed again"
echo "   restore everything to the moment before: the mistake is gone, and so are 1180 orders"
q shop <<'SQL' || exit 1
CREATE EXTENSION postgres_fdw;
CREATE SERVER aside FOREIGN DATA WRAPPER postgres_fdw OPTIONS (dbname 'aside', host '/var/run/postgresql', fetch_size '10000');
CREATE USER MAPPING FOR postgres SERVER aside;
CREATE SCHEMA aside;
IMPORT FOREIGN SCHEMA public LIMIT TO (orders) FROM SERVER aside INTO aside;
SQL
t=$(now)
fixed=$(q shop -c "WITH r AS (UPDATE orders o SET status = a.status FROM aside.orders a WHERE a.id = o.id AND o.xmin = '$xid' RETURNING 1) SELECT count(*) FROM r")
echo "   restore aside, and repair only rows whose last writer was the mistake (xmin = $xid): $fixed repaired in $(since $t) s"
echo "   orders now: $(q shop -c "SELECT count(*) FROM orders"), still wrong: $(q shop -c "SELECT count(*) FROM orders o JOIN aside.orders a USING (id) WHERE o.status = 'canceled' AND a.status <> 'canceled'"), refunds kept: $(q shop -c "SELECT count(*) FROM orders WHERE status = 'refunded'")"
pg_ctl -m immediate stop >/dev/null
