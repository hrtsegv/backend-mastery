-- Chapter 3: PostgreSQL 18 skip scan. Also: what random() in WHERE does.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
SET max_parallel_workers_per_gather = 0;
DROP SCHEMA IF EXISTS skip CASCADE;
CREATE SCHEMA skip;
SET search_path = skip, public;
CREATE TABLE few (region int, id int);   -- 5 regions
CREATE TABLE many (region int, id int);  -- 50,000 regions
INSERT INTO few SELECT i % 5, i FROM generate_series(1, 1000000) i;
INSERT INTO many SELECT i % 50000, i FROM generate_series(1, 1000000) i;
CREATE INDEX ON few (region, id); CREATE INDEX ON many (region, id);
VACUUM ANALYZE few; VACUUM ANALYZE many;
\echo
\echo 'index on (region, id), query on id alone, 5 regions:'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) SELECT * FROM few WHERE id = 4242;
\echo 'the same with 50,000 regions:'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) SELECT * FROM many WHERE id = 4242;
\echo 'random() is evaluated for every row, so no index can help:'
CREATE INDEX ON few (id);
EXPLAIN (COSTS OFF) SELECT * FROM few WHERE id = (random() * 1000000)::int;
\echo 'a function around the column hides it from the index:'
EXPLAIN (COSTS OFF) SELECT * FROM few WHERE id + 0 = 4242;
DROP SCHEMA skip CASCADE;
