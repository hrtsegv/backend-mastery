#!/bin/bash
# Chapter 14: what a wide-column store lets you ask, and what it does with
# deletes and clocks. Start it first:
#   docker compose --profile nosql up -d --wait cassandra
set -euo pipefail
cd "$(dirname "$0")"
# cqlsh fails if any statement is rejected, and some of them are meant to be.
cql() { docker compose exec -T cassandra cqlsh --request-timeout=60 2>&1 || true; }

cql <<'CQL'
DROP KEYSPACE IF EXISTS chat;
CREATE KEYSPACE chat WITH replication = {'class': 'SimpleStrategy', 'replication_factor': 1};
CREATE TABLE chat.messages (
  channel text, day date, at timeuuid, author text, body text,
  PRIMARY KEY ((channel, day), at)) WITH CLUSTERING ORDER BY (at DESC);
CREATE TABLE chat.jobs (queue text, id int, payload text, PRIMARY KEY (queue, id));
CREATE TABLE chat.profile (id int PRIMARY KEY, name text);
INSERT INTO chat.messages (channel, day, at, author, body) VALUES ('go', '2026-03-01', now(), 'ada', 'hello');
INSERT INTO chat.messages (channel, day, at, author, body) VALUES ('go', '2026-03-01', now(), 'bob', 'hi ada');
CQL
echo '--- 1. A query with the whole partition key, and two without it'
cql <<'CQL'
SELECT author, body FROM chat.messages WHERE channel = 'go' AND day = '2026-03-01' LIMIT 10;
SELECT author, body FROM chat.messages WHERE author = 'ada';
SELECT author, body FROM chat.messages WHERE channel = 'go';
CQL
echo '--- 2. The largest timestamp wins, not the last write'
cql <<CQL
INSERT INTO chat.profile (id, name) VALUES (1, 'from a server whose clock is 1 hour fast') USING TIMESTAMP $(date -d '+1 hour' +%s)000000;
UPDATE chat.profile SET name = 'the correction, written later' WHERE id = 1;
SELECT name FROM chat.profile WHERE id = 1;
CQL
echo '--- 3. A queue: 120,000 jobs, all finished and deleted except the last'
{
  python3 - <<'PY'
n, step = 120000, 200
for start in range(0, n, step):
    print("BEGIN UNLOGGED BATCH", *(f"INSERT INTO chat.jobs (queue, id, payload) VALUES ('q', {i}, 'x');" for i in range(start, start + step)), "APPLY BATCH;")
PY
} | cql | tail -1
read_first() { printf "TRACING ON\nSELECT id FROM chat.jobs WHERE queue = 'q' LIMIT 1;\n" | cql | grep -E 'Read [0-9]+ live|ReadFailure|TOMBSTONE|Request complete' | sed -E 's/ +/ /g; s/\[[^]]*\]//' | cut -c1-170; }
echo "before the deletes:"; read_first
for upto in 60000 119999; do
  python3 -c "
start = 0 if $upto == 60000 else 60000
for s in range(start, $upto, 200):
    print('BEGIN UNLOGGED BATCH', *(f\"DELETE FROM chat.jobs WHERE queue = 'q' AND id = {i};\" for i in range(s, min(s + 200, $upto))), 'APPLY BATCH;')" | cql | tail -1
  echo "after deleting $upto jobs:"; read_first
done
echo "DROP KEYSPACE chat;" | cql
