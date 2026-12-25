-- Chapter 3: index types, order of columns, index-only scans, partial indexes, write cost.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
SET max_parallel_workers_per_gather = 0; -- one process, so that plans are easy to compare
SET jit = off;
DROP SCHEMA IF EXISTS idx CASCADE;
CREATE SCHEMA idx;
SET search_path = idx, public;

CREATE TABLE orders (
  id bigint GENERATED ALWAYS AS IDENTITY, customer_id int, status text,
  created_at timestamptz, amount int, tags jsonb);
SELECT setseed(0.42);
INSERT INTO orders (customer_id, status, created_at, amount, tags)
SELECT (random() * 50000)::int,
       CASE WHEN random() < 0.005 THEN 'pending' WHEN random() < 0.1 THEN 'failed' ELSE 'done' END,
       timestamptz '2026-01-01' + i * interval '10 seconds',
       (random() * 10000)::int,
       jsonb_build_object('channel', (ARRAY['web','app','api'])[1 + i % 3], 'campaign', (random() * 2000)::int)
FROM generate_series(1, 2000000) i;
VACUUM ANALYZE orders;

\echo
\echo '--- 1. Size and build time of different indexes on the same 2,000,000 rows'
\timing on
CREATE INDEX ix_id       ON orders (id);
CREATE INDEX ix_customer ON orders (customer_id);
CREATE INDEX ix_hash     ON orders USING hash (customer_id);
CREATE INDEX ix_brin     ON orders USING brin (created_at);
CREATE INDEX ix_created  ON orders (created_at);
CREATE INDEX ix_gin      ON orders USING gin (tags jsonb_path_ops);
CREATE INDEX ix_status   ON orders (status);
CREATE INDEX ix_pending  ON orders (created_at) WHERE status = 'pending';
\timing off
SELECT indexrelname AS index, pg_size_pretty(pg_relation_size(indexrelid)) AS size
FROM pg_stat_user_indexes WHERE relname = 'orders' ORDER BY pg_relation_size(indexrelid) DESC;
SELECT pg_size_pretty(pg_relation_size('orders')) AS table_size;

\echo '--- 2. "The latest 10 orders of one customer", with three different indexes'
\set q 'SELECT id, amount FROM orders WHERE customer_id = 4242 ORDER BY created_at DESC LIMIT 10'
DROP INDEX ix_hash, ix_brin;
\echo 'index on (customer_id):'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) :q;
CREATE INDEX ix_cust_created ON orders (customer_id, created_at);
\echo 'index on (customer_id, created_at):'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) :q;
DROP INDEX ix_cust_created;
CREATE INDEX ix_created_cust ON orders (created_at, customer_id);
DROP INDEX ix_customer, ix_created;
\echo 'index on (created_at, customer_id), the wrong way round:'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) :q;
DROP INDEX ix_created_cust;

\echo '--- 3. Selectivity: the same index, three values'
EXPLAIN (ANALYZE, TIMING OFF) SELECT sum(amount) FROM orders WHERE status = 'pending';
EXPLAIN (ANALYZE, TIMING OFF) SELECT sum(amount) FROM orders WHERE status = 'failed';
EXPLAIN (ANALYZE, TIMING OFF) SELECT sum(amount) FROM orders WHERE status = 'done';

\echo '--- 4. Index-only scans depend on VACUUM'
CREATE INDEX ix_cover ON orders (customer_id) INCLUDE (amount);
VACUUM orders;
\echo 'right after VACUUM:'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) SELECT sum(amount) FROM orders WHERE customer_id BETWEEN 100 AND 200;
UPDATE orders SET status = status WHERE id % 20 = 0;
\echo 'after updating 5% of the rows, spread over the table:'
EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) SELECT sum(amount) FROM orders WHERE customer_id BETWEEN 100 AND 200;

\echo '--- 5. What each index costs a write: insert 200,000 rows'
CREATE TABLE w_result (indexes int, ms int, wal_per_row int);
CREATE PROCEDURE write_trial(n int) LANGUAGE plpgsql AS $$
DECLARE t0 timestamptz; w0 pg_lsn;
BEGIN
  DROP TABLE IF EXISTS w;
  CREATE TABLE w (id bigint, a int, b int, c int, d int, e int);
  FOR i IN 1..n LOOP EXECUTE format('CREATE INDEX ON w (%s)', (ARRAY['id','a','b','c','d','e'])[i]); END LOOP;
  INSERT INTO w SELECT i, hashint4(i), hashint4(i+1), hashint4(i+2), hashint4(i+3), hashint4(i+4)
    FROM generate_series(1, 1000000) i;
  COMMIT; CHECKPOINT;
  t0 := clock_timestamp(); w0 := pg_current_wal_insert_lsn();
  INSERT INTO w SELECT i, hashint4(i), hashint4(i+1), hashint4(i+2), hashint4(i+3), hashint4(i+4)
    FROM generate_series(1000001, 1200000) i;
  COMMIT;
  INSERT INTO w_result VALUES (n, extract(epoch FROM clock_timestamp() - t0) * 1000,
                               (pg_current_wal_insert_lsn() - w0) / 200000);
END $$;
CALL write_trial(0); CALL write_trial(1); CALL write_trial(3); CALL write_trial(6);
TABLE w_result;
DROP SCHEMA idx CASCADE;
