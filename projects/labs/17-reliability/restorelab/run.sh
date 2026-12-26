#!/bin/bash
# Starts drill.sh in a container that is deleted afterwards. No port, no volume.
cd "$(dirname "$0")" && exec docker run --rm -i --user postgres --shm-size 1g -v "$PWD/drill.sh:/drill.sh:ro" --entrypoint bash postgres:18.7 /drill.sh
