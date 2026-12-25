-- Chapter 4: costs by hand, misestimates, join methods, generic plans, the LIMIT trap.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
SET max_parallel_workers_per_gather = 0;
SET jit = off;
DROP SCHEMA IF EXISTS plan CASCADE;
CREATE SCHEMA plan;
SET search_path = plan, public;
SELECT setseed(0.42);

CREATE TABLE customers (id int PRIMARY KEY, region text, city text, zip text, name text);
-- zip determines city, and city determines region: 1,000 zips, 100 cities, 10 regions.
INSERT INTO customers SELECT i, 'region' || (i % 1000) / 100, 'city' || (i % 1000) / 10, 'zip' || i % 1000, md5(i::text)
FROM generate_series(1, 500000) i;
CREATE TABLE tickets (id int, customer_id int, body text); -- nobody indexed customer_id
INSERT INTO tickets SELECT i, 1 + (random() * 499999)::int, repeat('x', 50) FROM generate_series(1, 50000) i;
CREATE TABLE orders (id int PRIMARY KEY, customer_id int, amount int, created_at timestamptz);
INSERT INTO orders SELECT i, 1 + (random() * 499999)::int, (random() * 1000)::int,
  timestamptz '2026-01-01' + i * interval '10 seconds' FROM generate_series(1, 2000000) i;
CREATE INDEX ON customers (zip);
CREATE INDEX ON orders (customer_id);
VACUUM ANALYZE customers; VACUUM ANALYZE orders; VACUUM ANALYZE tickets;

\echo
\echo '--- 1. A sequential scan cost, by hand'
EXPLAIN SELECT * FROM orders WHERE amount > 900;
SELECT relpages, reltuples::bigint,
       relpages * current_setting('seq_page_cost')::numeric
     + reltuples::numeric * current_setting('cpu_tuple_cost')::numeric
     + reltuples::numeric * current_setting('cpu_operator_cost')::numeric AS by_hand
FROM pg_class WHERE oid = 'orders'::regclass;

\echo '--- 2. Correlated columns: the planner multiplies'
\set q 'SELECT count(*) FROM customers c JOIN tickets t ON t.customer_id = c.id WHERE c.zip = ''zip123'' AND c.city = ''city12'' AND c.region = ''region1'''
EXPLAIN (ANALYZE, TIMING OFF) :q;
CREATE STATISTICS customers_place (dependencies) ON region, city, zip FROM customers;
ANALYZE customers;
\echo 'after CREATE STATISTICS (dependencies):'
EXPLAIN (ANALYZE, TIMING OFF) :q;

\echo '--- 3. One join, three methods, two sizes of outer input'
CREATE TABLE join_result (customers int, method text, ms numeric, buffers bigint);
CREATE PROCEDURE join_trial(n int, method text) LANGUAGE plpgsql AS $$
DECLARE j json; best numeric := 1e9; b bigint;
BEGIN
  PERFORM set_config('enable_nestloop', (method = 'nested loop')::text, true),
          set_config('enable_hashjoin', (method = 'hash join')::text, true),
          set_config('enable_mergejoin', (method = 'merge join')::text, true);
  FOR i IN 1..3 LOOP
    EXECUTE format('EXPLAIN (ANALYZE, BUFFERS, TIMING OFF, FORMAT JSON)
      SELECT sum(o.amount) FROM customers c JOIN orders o ON o.customer_id = c.id WHERE c.id <= %s', n) INTO j;
    best := least(best, (j->0->>'Execution Time')::numeric);
    b := (j->0->'Plan'->>'Shared Hit Blocks')::bigint + (j->0->'Plan'->>'Shared Read Blocks')::bigint;
  END LOOP;
  INSERT INTO join_result VALUES (n, method, round(best, 1), b);
END $$;
CALL join_trial(10, 'nested loop');     CALL join_trial(10, 'hash join');     CALL join_trial(10, 'merge join');
CALL join_trial(1000, 'nested loop');   CALL join_trial(1000, 'hash join');   CALL join_trial(1000, 'merge join');
CALL join_trial(500000, 'nested loop'); CALL join_trial(500000, 'hash join'); CALL join_trial(500000, 'merge join');
TABLE join_result;
\echo 'what the planner chooses by itself:'
EXPLAIN SELECT sum(o.amount) FROM customers c JOIN orders o ON o.customer_id = c.id WHERE c.id <= 10;
EXPLAIN SELECT sum(o.amount) FROM customers c JOIN orders o ON o.customer_id = c.id WHERE c.id <= 500000;

\echo '--- 4. Statistics that are out of date'
CREATE TABLE events (id int, kind text, customer_id int) WITH (autovacuum_enabled = off);
INSERT INTO events SELECT i, 'old', i FROM generate_series(1, 1000) i;
CREATE INDEX ON events (kind);
ANALYZE events;
INSERT INTO events SELECT i, 'new', i FROM generate_series(1, 300000) i;
\echo 'before ANALYZE:'
EXPLAIN (ANALYZE, TIMING OFF) SELECT count(*) FROM events e JOIN customers c ON c.id = e.customer_id WHERE e.kind = 'new';
ANALYZE events;
\echo 'after ANALYZE:'
EXPLAIN (ANALYZE, TIMING OFF) SELECT count(*) FROM events e JOIN customers c ON c.id = e.customer_id WHERE e.kind = 'new';

\echo '--- 5. One prepared statement, executed eight times for the largest tenant'
CREATE TABLE docs (id int, tenant int, customer_id int);
INSERT INTO docs SELECT i, CASE WHEN i % 10 < 9 THEN 1 ELSE 2 + i % 5000 END, 1 + (random() * 499999)::int FROM generate_series(1, 1000000) i;
CREATE INDEX ON docs (tenant);
VACUUM ANALYZE docs;
PREPARE by_tenant(int) AS SELECT count(c.name) FROM docs d JOIN customers c ON c.id = d.customer_id WHERE d.tenant = $1;
CREATE TABLE prep_result (execution int GENERATED ALWAYS AS IDENTITY, join_method text, plan_uses text, estimated_rows int, ms numeric);
DO $$ DECLARE j json; s json; BEGIN
  FOR i IN 1..8 LOOP
    EXECUTE 'EXPLAIN (ANALYZE, TIMING OFF, FORMAT JSON) EXECUTE by_tenant(1)' INTO j;
    s := j->0->'Plan'->'Plans'->0;
    INSERT INTO prep_result (join_method, plan_uses, estimated_rows, ms)
      VALUES (s->>'Node Type', CASE WHEN j::text LIKE '%$1%' THEN 'generic ($1)' ELSE 'custom (tenant = 1)' END,
              (s->>'Plan Rows')::int, round((j->0->>'Execution Time')::numeric));
  END LOOP;
END $$;
TABLE prep_result;
SELECT generic_plans, custom_plans FROM pg_prepared_statements WHERE name = 'by_tenant';

\echo '--- 6. The LIMIT trap'
CREATE TABLE jobs (id int PRIMARY KEY, state text, created_at timestamptz);
-- 1% failed, but all of them are the newest rows.
INSERT INTO jobs SELECT i, CASE WHEN i > 1980000 THEN 'failed' ELSE 'ok' END,
  timestamptz '2026-01-01' + i * interval '1 second' FROM generate_series(1, 2000000) i;
CREATE INDEX ON jobs (created_at); CREATE INDEX ON jobs (state);
VACUUM ANALYZE jobs;
EXPLAIN (ANALYZE, TIMING OFF) SELECT * FROM jobs WHERE state = 'failed' ORDER BY created_at LIMIT 10;
CREATE INDEX ON jobs (state, created_at);
\echo 'with an index on (state, created_at):'
EXPLAIN (ANALYZE, TIMING OFF) SELECT * FROM jobs WHERE state = 'failed' ORDER BY created_at LIMIT 10;
DROP SCHEMA plan CASCADE;
