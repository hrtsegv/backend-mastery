-- Chapter 11: key choice measured, constraints that hold under concurrency, JSONB updates.
\set ON_ERROR_STOP on
\set QUIET on
\pset pager off
SET client_min_messages = warning;
DROP SCHEMA IF EXISTS model CASCADE;
CREATE SCHEMA model;
SET search_path = model, public;

\echo
\echo '--- 1. Insert 500,000 rows into a table that already holds 5,000,000'
CREATE TABLE k_result (key text, insert_s numeric, index_size text, leaf_fill_pct int, wal_mb int, blocks_read bigint);
CREATE PROCEDURE key_trial(name text, type text, gen text) LANGUAGE plpgsql AS $$
DECLARE t0 timestamptz; w0 pg_lsn; r0 bigint; r1 bigint;
BEGIN
  DROP TABLE IF EXISTS k;
  EXECUTE format('CREATE TABLE k (id %s, pad text) WITH (autovacuum_enabled = off)', type);
  EXECUTE format('INSERT INTO k SELECT %s, %L FROM generate_series(1, 5000000) i', gen, repeat('x', 40));
  ALTER TABLE k ADD PRIMARY KEY (id);
  COMMIT; CHECKPOINT;
  SELECT sum(reads) INTO r0 FROM pg_stat_io WHERE object = 'relation' AND backend_type = 'client backend';
  t0 := clock_timestamp(); w0 := pg_current_wal_insert_lsn();
  FOR part IN 0..49 LOOP
    EXECUTE format('INSERT INTO k SELECT %s, %L FROM generate_series(%s, %s) i', gen, repeat('x', 40),
                   5000001 + part * 10000, 5010000 + part * 10000);
    COMMIT;
  END LOOP;
  INSERT INTO k_result SELECT name, round(extract(epoch FROM clock_timestamp() - t0), 1),
    pg_size_pretty(pg_relation_size('k_pkey')), avg_leaf_density, (pg_current_wal_insert_lsn() - w0) / 1048576, NULL
  FROM pgstatindex('k_pkey');
END $$;
CALL key_trial('bigint, sequential', 'bigint', 'i');
CALL key_trial('uuidv7()', 'uuid', 'uuidv7()');
CALL key_trial('gen_random_uuid() (v4)', 'uuid', 'gen_random_uuid()');
ALTER TABLE k_result DROP COLUMN blocks_read;
TABLE k_result;
DROP TABLE k;

\echo '--- 2. Invariants as constraints'
CREATE TABLE bookings (room int, during tstzrange, EXCLUDE USING gist (room WITH =, during WITH &&));
INSERT INTO bookings VALUES (1, '[2026-03-01 10:00, 2026-03-01 11:00)');
\set ON_ERROR_STOP off
INSERT INTO bookings VALUES (1, '[2026-03-01 10:30, 2026-03-01 11:30)');
INSERT INTO bookings VALUES (1, '[2026-03-01 11:00, 2026-03-01 12:00)');
CREATE TABLE subscriptions (id int PRIMARY KEY, customer int, state text);
CREATE UNIQUE INDEX one_active ON subscriptions (customer) WHERE state = 'active';
INSERT INTO subscriptions VALUES (1, 7, 'cancelled'), (2, 7, 'cancelled'), (3, 7, 'active');
INSERT INTO subscriptions VALUES (4, 7, 'active');
\set ON_ERROR_STOP on

\echo '--- 3. Changing one small value: a column, or a key inside a 4 KB JSONB document'
CREATE TABLE as_columns (id int PRIMARY KEY, views int, doc jsonb) WITH (fillfactor = 50, autovacuum_enabled = off);
CREATE TABLE as_json (id int PRIMARY KEY, doc jsonb) WITH (fillfactor = 50, autovacuum_enabled = off);
CREATE FUNCTION document(i int) RETURNS jsonb LANGUAGE sql AS
  $$ SELECT jsonb_object_agg('field' || j, md5((i * 1000 + j)::text)) || '{"views": 0}' FROM generate_series(1, 90) j $$;
INSERT INTO as_columns SELECT i, 0, document(i) FROM generate_series(1, 2000) i;
INSERT INTO as_json SELECT i, document(i) FROM generate_series(1, 2000) i;
CHECKPOINT;
SELECT pg_current_wal_insert_lsn() AS a \gset
UPDATE as_columns SET views = views + 1;
SELECT pg_current_wal_insert_lsn() AS b \gset
UPDATE as_json SET doc = jsonb_set(doc, '{views}', to_jsonb((doc->>'views')::int + 1));
SELECT pg_current_wal_insert_lsn() AS c \gset
SELECT round((:'b'::pg_lsn - :'a'::pg_lsn) / 2000) AS column_wal_per_row, round((:'c'::pg_lsn - :'b'::pg_lsn) / 2000) AS json_wal_per_row;
DROP SCHEMA model CASCADE;
