-- Chapter 2: what a row costs, what an UPDATE writes, HOT, fillfactor, TOAST.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
DROP SCHEMA IF EXISTS layout CASCADE;
CREATE SCHEMA layout;
SET search_path = layout, public;

\echo
\echo '--- 1. The same six columns in two orders, one million rows each'
CREATE TABLE loose (a boolean, b bigint, c boolean, d bigint, e int, f bigint);
CREATE TABLE tight (b bigint, d bigint, f bigint, e int, a boolean, c boolean);
INSERT INTO loose SELECT true, i, false, i, i, i FROM generate_series(1, 1000000) i;
INSERT INTO tight SELECT i, i, i, i, true, false FROM generate_series(1, 1000000) i;
VACUUM ANALYZE loose; VACUUM ANALYZE tight;
SELECT relname, relpages AS pages, pg_size_pretty(pg_relation_size(oid)) AS size,
       round(reltuples / relpages) AS rows_per_page,
       round(pg_relation_size(oid) / reltuples::numeric, 1) AS bytes_per_row
FROM pg_class WHERE oid IN ('loose'::regclass, 'tight'::regclass) ORDER BY relname;

\echo '--- 2. One page, before and after an UPDATE'
CREATE TABLE t (id int PRIMARY KEY, n int, note text) WITH (autovacuum_enabled = off);
INSERT INTO t VALUES (1, 10, 'one'), (2, 20, 'two');
\echo 'before:'
SELECT lp, lp_off, lp_len, t_xmax::text::bigint <> 0 AS has_xmax, t_ctid FROM heap_page_items(get_raw_page('t', 0));
UPDATE t SET n = 11 WHERE id = 1;
\echo 'after UPDATE t SET n = 11 WHERE id = 1:'
SELECT lp, lp_off, lp_len, t_xmax::text::bigint <> 0 AS has_xmax, t_ctid,
       (t_infomask2 & 16384) <> 0 AS hot_updated, (t_infomask2 & 32768) <> 0 AS heap_only
FROM heap_page_items(get_raw_page('t', 0));

\echo '--- 3. 100,000 single-row-version updates: what decides the cost'
CREATE TABLE result (variant text, hot_pct numeric, table_growth text, index_growth text, wal_per_update int);
CREATE PROCEDURE trial(variant text, fill int, extra_index boolean, col text) LANGUAGE plpgsql AS $$
DECLARE t0 bigint; i0 bigint; w0 pg_lsn;
BEGIN
  DROP TABLE IF EXISTS u;
  EXECUTE format('CREATE TABLE u (id int PRIMARY KEY, counter int, status int, pad text)
                  WITH (fillfactor = %s, autovacuum_enabled = off)', fill);
  INSERT INTO u SELECT i, 0, i % 7, repeat('x', 100) FROM generate_series(1, 100000) i;
  IF extra_index THEN CREATE INDEX ON u (status); END IF;
  COMMIT;
  CHECKPOINT; -- so that every variant pays for full-page images equally
  t0 := pg_relation_size('u'); i0 := pg_indexes_size('u'); w0 := pg_current_wal_insert_lsn();
  FOR part IN 0..9 LOOP -- ten transactions, so that dead versions can be pruned in between
    EXECUTE format('UPDATE u SET %1$I = %1$I + 1 WHERE id %% 10 = %2$s', col, part);
    COMMIT;
  END LOOP;
  INSERT INTO result VALUES (variant, NULL,
    pg_size_pretty(pg_relation_size('u') - t0), pg_size_pretty(pg_indexes_size('u') - i0),
    (pg_current_wal_insert_lsn() - w0) / 100000);
END $$;
\set hot 'UPDATE result SET hot_pct = (SELECT round(100.0 * n_tup_hot_upd / n_tup_upd, 1) FROM pg_stat_user_tables WHERE relid = \'u\'::regclass) WHERE hot_pct IS NULL'
CALL trial('counter, fillfactor 100', 100, true, 'counter'); DO 'BEGIN PERFORM pg_stat_force_next_flush(); END'; :hot;
CALL trial('counter, fillfactor 85', 85, true, 'counter'); DO 'BEGIN PERFORM pg_stat_force_next_flush(); END'; :hot;
CALL trial('counter, fillfactor 50', 50, true, 'counter'); DO 'BEGIN PERFORM pg_stat_force_next_flush(); END'; :hot;
CALL trial('status (indexed), fillfactor 85', 85, true, 'status'); DO 'BEGIN PERFORM pg_stat_force_next_flush(); END'; :hot;
TABLE result;

\echo '--- 4. TOAST: 20,000 documents of about 8 KB that do not compress'
CREATE TABLE docs (id int PRIMARY KEY, title text, body text);
INSERT INTO docs SELECT i, 'title ' || i,
  (SELECT string_agg(md5(i::text || j::text || random()::text), '') FROM generate_series(1, 250) j)
FROM generate_series(1, 20000) i;
VACUUM ANALYZE docs;
SELECT pg_size_pretty(pg_relation_size('docs')) AS main_table,
       pg_size_pretty(pg_relation_size(reltoastrelid)) AS toast_table
FROM pg_class WHERE oid = 'docs'::regclass;
\echo 'SELECT title for all rows, then SELECT length(body):'
EXPLAIN (ANALYZE, TIMING OFF, SUMMARY ON, COSTS OFF) SELECT max(title) FROM docs;
EXPLAIN (ANALYZE, TIMING OFF, SUMMARY ON, COSTS OFF) SELECT max(length(body)) FROM docs;
DROP SCHEMA layout CASCADE;
