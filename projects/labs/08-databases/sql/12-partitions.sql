-- Chapter 12: pruning, dropping old data, planning cost.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
SET max_parallel_workers_per_gather = 0;
DROP SCHEMA IF EXISTS part CASCADE;
CREATE SCHEMA part;
SET search_path = part, public;
CREATE TABLE flat (id bigint, tenant int, at timestamptz, body text);
CREATE TABLE events (id bigint, tenant int, at timestamptz, body text) PARTITION BY RANGE (at);
SELECT format('CREATE TABLE events_%s PARTITION OF events FOR VALUES FROM (%L) TO (%L)',
  to_char(m, 'YYYY_MM'), m, m + interval '1 month')
FROM generate_series(timestamptz '2026-01-01', '2026-12-01', '1 month') m \gexec
INSERT INTO flat SELECT i, i % 1000, timestamptz '2026-01-01' + i * interval '10.5 seconds', repeat('x', 80) FROM generate_series(1, 3000000) i;
INSERT INTO events SELECT * FROM flat WHERE at < '2027-01-01';
CREATE INDEX ON flat (tenant); CREATE INDEX ON events (tenant); CREATE INDEX ON flat (at); CREATE INDEX ON events (at);
VACUUM ANALYZE flat; VACUUM ANALYZE events;

\echo
\echo '--- 1. Pruning: a query with the partition key, and one without it'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) SELECT count(*) FROM events WHERE tenant = 7 AND at >= '2026-06-01' AND at < '2026-07-01';
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) SELECT count(*) FROM events WHERE tenant = 7;

\echo '--- 2. Removing January: DELETE, or DROP a partition'
\timing on
DELETE FROM flat WHERE at < '2026-02-01';
VACUUM flat;
DROP TABLE events_2026_01;
\timing off

\echo '--- 3. A unique constraint must contain the partition key'
\set ON_ERROR_STOP off
ALTER TABLE events ADD PRIMARY KEY (id);
\set ON_ERROR_STOP on

\echo '--- 4. Planning time against the number of partitions'
CREATE TABLE p_result (partitions int, with_key_ms numeric, without_key_ms numeric);
CREATE PROCEDURE plan_trial(n int) LANGUAGE plpgsql AS $$
DECLARE j json; a numeric := 1e9; b numeric := 1e9;
BEGIN
  DROP TABLE IF EXISTS h;
  CREATE TABLE h (id int, v int) PARTITION BY RANGE (id);
  FOR i IN 0..n - 1 LOOP EXECUTE format('CREATE TABLE h_%s PARTITION OF h FOR VALUES FROM (%s) TO (%s)', i, i, i + 1); END LOOP;
  CREATE INDEX ON h (v);
  FOR i IN 1..5 LOOP
    EXECUTE 'EXPLAIN (SUMMARY, FORMAT JSON) SELECT * FROM h WHERE id = 5' INTO j; a := least(a, (j->0->>'Planning Time')::numeric);
    EXECUTE 'EXPLAIN (SUMMARY, FORMAT JSON) SELECT * FROM h WHERE v = 5' INTO j; b := least(b, (j->0->>'Planning Time')::numeric);
  END LOOP;
  INSERT INTO p_result VALUES (n, round(a, 2), round(b, 2));
END $$;
CALL plan_trial(10); CALL plan_trial(100); CALL plan_trial(1000);
TABLE p_result;
DROP TABLE h;
DROP SCHEMA part CASCADE;
