#!/usr/bin/env bash
# Prints the containers' own addresses. Published ports on 127.0.0.1 go through
# Docker's proxy process, which adds latency and limits throughput. On Linux the
# container addresses can be reached directly:   eval "$(./addr.sh)"
set -euo pipefail
cd "$(dirname "$0")"
ip() { docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(docker compose ps -q "$1")"; }
echo "export CACHELAB_REDIS=$(ip redis):6379"
echo "export CACHELAB_MEMCACHED=$(ip memcached):11211"
echo "export CACHELAB_DB=postgres://postgres:lab@$(ip db):5432/lab"
