#!/usr/bin/env bash
# Run from the checkout being measured. Keep Go's raw samples for inspection.
set -euo pipefail
stream=no
if [[ $# == 1 && $1 == --stream ]]; then
  stream=yes
elif [[ $# != 0 ]]; then
  echo "usage: bash scripts/bench.sh [--stream]" >&2
  exit 2
fi

export GOFLAGS=-p=2 GOMAXPROCS=2 GOGC=100
printf 'commit: %s\n' "$(git rev-parse HEAD)"
printf 'toolchain: %s\n' "$(go env GOVERSION)"
printf 'settings: GOFLAGS=%s GOMAXPROCS=%s GOGC=%s GOMEMLIMIT=%s count=3\n' \
  "$GOFLAGS" "$GOMAXPROCS" "$GOGC" "${GOMEMLIMIT:-off}"
printf 'stream: %s\n' "$stream"

bench() {
  go test "./internal/$1" -run '^$' -bench "^Benchmark$2\$" -benchmem \
    -benchtime="${3}x" -count=3 -timeout=3m
}
bench objectsearch Find10000Tables 100
bench tui Catalog10000 100
bench tui Grid500 998
if [[ $stream == yes ]]; then
  LAZYDB_BENCH_EXPORT=1 go test ./internal/export -run '^TestStreamCSVScale$' \
    -count=3 -timeout=3m -v
fi
echo 'benchmarks complete'
