-- Chapter 13: which DDL rewrites a table, and what the lock costs.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
DROP SCHEMA IF EXISTS ops CASCADE;
CREATE SCHEMA ops;
SET search_path = ops, public;
CREATE TABLE t (id int, n int, note text);
INSERT INTO t SELECT i, i % 1000, 'note ' || i FROM generate_series(1, 3000000) i;
VACUUM ANALYZE t;
CREATE TABLE ddl (statement text, ms numeric, rewrites_table boolean, lock text);
CREATE PROCEDURE trial(stmt text) LANGUAGE plpgsql AS $$
DECLARE f0 oid; t0 timestamptz; ms numeric; l text;
BEGIN
  f0 := pg_relation_filenode('t'); t0 := clock_timestamp();
  EXECUTE stmt;
  ms := round(extract(epoch FROM clock_timestamp() - t0) * 1000, 1);
  SELECT string_agg(DISTINCT mode, ', ') INTO l FROM pg_locks
   WHERE pid = pg_backend_pid() AND relation = 't'::regclass AND mode NOT IN ('AccessShareLock');
  INSERT INTO ddl VALUES (stmt, ms, pg_relation_filenode('t') <> f0, l);
  COMMIT;
END $$;
CALL trial('ALTER TABLE t ADD COLUMN a int');
CALL trial('ALTER TABLE t ADD COLUMN b int NOT NULL DEFAULT 7');
CALL trial('ALTER TABLE t ADD COLUMN c timestamptz DEFAULT clock_timestamp()');
CALL trial('ALTER TABLE t ALTER COLUMN n TYPE bigint');
CALL trial('ALTER TABLE t ADD CONSTRAINT n_ok CHECK (n >= 0)');
CALL trial('ALTER TABLE t ADD CONSTRAINT n_ok2 CHECK (n >= 0) NOT VALID');
CALL trial('ALTER TABLE t VALIDATE CONSTRAINT n_ok2');
CALL trial('ALTER TABLE t ALTER COLUMN id SET NOT NULL');
CALL trial('CREATE INDEX i1 ON t (n)');
CALL trial('ALTER TABLE t DROP COLUMN note');
\echo
\echo '--- 1. Ten schema changes on 3,000,000 rows'
SELECT statement, ms, rewrites_table AS rewrites, lock FROM ddl;
\timing on
CREATE INDEX CONCURRENTLY i2 ON t (n);
\timing off
\echo '--- 2. A failed concurrent build leaves an invalid index behind'
\set ON_ERROR_STOP off
CREATE UNIQUE INDEX CONCURRENTLY i3 ON t (n);
\set ON_ERROR_STOP on
SELECT indexrelid::regclass AS index, indisvalid AS valid, pg_size_pretty(pg_relation_size(indexrelid)) AS size
FROM pg_index WHERE indrelid = 't'::regclass ORDER BY 1;
DROP SCHEMA ops CASCADE;
