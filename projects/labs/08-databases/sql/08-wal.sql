-- Chapter 8: what goes into the WAL, and what a checkpoint does to it.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
DROP SCHEMA IF EXISTS wal CASCADE;
CREATE SCHEMA wal;
SET search_path = wal, public;
CREATE TABLE t (id int PRIMARY KEY, n int, pad text) WITH (fillfactor = 90, autovacuum_enabled = off);
INSERT INTO t SELECT i, 0, repeat('x', 100) FROM generate_series(1, 500000) i;
VACUUM ANALYZE t;

\echo
\echo '--- 1. One UPDATE of one row, right after a checkpoint and then again'
CHECKPOINT;
SELECT pg_current_wal_insert_lsn() AS a \gset
UPDATE t SET n = n + 1 WHERE id = 1000;
SELECT pg_current_wal_insert_lsn() AS b \gset
UPDATE t SET n = n + 1 WHERE id = 1000;
SELECT pg_current_wal_insert_lsn() AS c \gset
SELECT :'b'::pg_lsn - :'a'::pg_lsn AS first_update_bytes, :'c'::pg_lsn - :'b'::pg_lsn AS second_update_bytes;
SELECT resource_manager, record_type, record_length, fpi_length, regexp_replace(block_ref, 'blkref #|rel [0-9/]+ |;? hole:[^b]*', '', 'g') AS blocks
FROM pg_get_wal_records_info(:'a', :'c') WHERE resource_manager IN ('Heap', 'Transaction', 'Heap2', 'Btree');

\echo '--- 2. 50,000 random single-row updates, twice, with one checkpoint before the first'
CREATE PROCEDURE burst() LANGUAGE plpgsql AS $$
DECLARE k int; -- random() in the WHERE clause would be evaluated for every row, and could not use the index
BEGIN FOR i IN 1..50000 LOOP k := 1 + (random() * 499999)::int; UPDATE t SET n = n + 1 WHERE id = k; COMMIT; END LOOP; END $$;
SET synchronous_commit = off; -- only WAL volume matters here
CHECKPOINT;
SELECT pg_current_wal_insert_lsn() AS a \gset
CALL burst();
SELECT pg_current_wal_insert_lsn() AS b \gset
CALL burst();
SELECT pg_current_wal_insert_lsn() AS c \gset
SELECT 'first 50,000' AS updates, pg_size_pretty(sum(record_length)) AS total, round(100.0 * sum(fpi_length) / sum(record_length)) AS full_page_images_pct
FROM pg_get_wal_records_info(:'a', :'b')
UNION ALL
SELECT 'next 50,000', pg_size_pretty(sum(record_length)), round(100.0 * sum(fpi_length) / sum(record_length))
FROM pg_get_wal_records_info(:'b', :'c');
RESET synchronous_commit;
SELECT name, setting, unit FROM pg_settings
WHERE name IN ('checkpoint_timeout', 'max_wal_size', 'checkpoint_completion_target', 'full_page_writes', 'synchronous_commit', 'wal_compression', 'commit_delay') ORDER BY 1;
DROP SCHEMA wal CASCADE;
