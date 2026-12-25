-- Chapter 5: versions, visibility, VACUUM, freezing.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
DROP SCHEMA IF EXISTS mvcc CASCADE;
CREATE SCHEMA mvcc;
SET search_path = mvcc, public;

\echo
\echo '--- 1. A row and its versions'
CREATE TABLE account (id int PRIMARY KEY, balance int) WITH (autovacuum_enabled = off);
INSERT INTO account VALUES (1, 100);
UPDATE account SET balance = 90 WHERE id = 1;
UPDATE account SET balance = 80 WHERE id = 1;
BEGIN;
DELETE FROM account WHERE id = 1;
ROLLBACK;
\echo 'what a query sees:'
SELECT xmin, xmax, ctid, * FROM account;
\echo 'what the page holds:'
SELECT lp, t_xmin, t_xmax, t_ctid,
       (t_infomask & 256) <> 0 AS xmin_committed, (t_infomask & 1024) <> 0 AS xmax_committed,
       (t_infomask & 2048) <> 0 AS xmax_invalid
FROM heap_page_items(get_raw_page('account', 0));

\echo '--- 2. DELETE frees nothing, VACUUM makes space reusable, VACUUM FULL returns it'
CREATE TABLE big (id int, pad text) WITH (autovacuum_enabled = off);
INSERT INTO big SELECT i, repeat('x', 200) FROM generate_series(1, 500000) i;
CREATE FUNCTION state(step text) RETURNS TABLE (step_ text, size text, live bigint, dead bigint, free_pct numeric)
LANGUAGE sql AS $$ SELECT step, pg_size_pretty(table_len), tuple_count, dead_tuple_count, round(free_percent::numeric, 1)
                   FROM pgstattuple('big') $$;
CREATE TABLE log AS SELECT * FROM state('loaded');
DELETE FROM big WHERE id % 2 = 0;
INSERT INTO log SELECT * FROM state('deleted half');
VACUUM big;
INSERT INTO log SELECT * FROM state('VACUUM');
INSERT INTO big SELECT i, repeat('y', 200) FROM generate_series(1, 250000) i;
INSERT INTO log SELECT * FROM state('inserted half again');
DELETE FROM big WHERE id % 2 = 0;
VACUUM FULL big;
INSERT INTO log SELECT * FROM state('deleted, VACUUM FULL');
TABLE log;

\echo '--- 3. Freezing'
CREATE TABLE f (id int) WITH (autovacuum_enabled = off);
INSERT INTO f VALUES (1);
SELECT age(relfrozenxid) AS table_age FROM pg_class WHERE oid = 'f'::regclass;
DO $$ BEGIN FOR i IN 1..1000 LOOP PERFORM pg_current_xact_id(); COMMIT; END LOOP; END $$;
SELECT age(relfrozenxid) AS table_age_after_1000_transactions FROM pg_class WHERE oid = 'f'::regclass;
VACUUM (FREEZE) f;
SELECT age(relfrozenxid) AS table_age_after_freeze FROM pg_class WHERE oid = 'f'::regclass;
SELECT t_xmin, (t_infomask & 768) = 768 AS frozen FROM heap_page_items(get_raw_page('f', 0));
SHOW autovacuum_freeze_max_age;
DROP SCHEMA mvcc CASCADE;
