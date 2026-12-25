#!/bin/bash
# Runs once, when the primary's data directory is first created.
set -e
psql -v ON_ERROR_STOP=1 -U postgres -d lab <<'SQL'
CREATE ROLE replicator REPLICATION LOGIN PASSWORD 'lab';
CREATE EXTENSION pageinspect;
CREATE EXTENSION pgstattuple;
CREATE EXTENSION pg_visibility;
CREATE EXTENSION pg_buffercache;
CREATE EXTENSION pg_walinspect;
CREATE EXTENSION pg_stat_statements;
CREATE EXTENSION btree_gist;
SQL
echo "host replication replicator all scram-sha-256" >> "$PGDATA/pg_hba.conf"
