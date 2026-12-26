#!/usr/bin/env bash
# Downloads five recorded cache traces from the Caffeine project's simulator and
# unpacks them. They are not part of this repository.
#   ./traces.sh <directory>
set -euo pipefail
dir=${1:?usage: traces.sh <directory>}
base=https://raw.githubusercontent.com/ben-manes/caffeine/master/simulator/src/main/resources/com/github/benmanes/caffeine/cache/simulator/parser
mkdir -p "$dir"
for f in cache2k/web12 cache2k/orm-busy cloud_physics/w106; do
  curl -sfL "$base/$f.trace.xz" | xz -dc > "$dir/$(basename "$f").bin"
done
for f in lirs/multi3 lirs/loop; do
  curl -sfL "$base/$f.trace.gz" | gzip -dc > "$dir/$(basename "$f").txt"
done
ls -l "$dir"
