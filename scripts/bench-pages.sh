#!/usr/bin/env bash
# Opt in explicitly. Keep the cleanup owner outside both constrained processes.
set -euo pipefail
umask 077
if [[ $# != 2 || $1 != --full || $2 != /* || ! -d $2 ]]; then
  echo "usage: bash scripts/bench-pages.sh --full /absolute/scratch-directory" >&2
  exit 2
fi
root=$(realpath -e -- "$2")
if git -C "$root" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "choose a scratch directory outside Git" >&2
  exit 2
fi
exec 9>"${XDG_RUNTIME_DIR:?requires a Linux user session}/lazydb-bench-pages.lock"
flock -n 9 || { echo 'another paging workload is running' >&2; exit 1; }

scratch=$(mktemp -d -- "$root/lazydb-pages.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
trap 'exit 130' INT TERM HUP
export GOFLAGS=-p=2 GOMAXPROCS=2
printf 'commit=%s toolchain=%s\n' "$(git rev-parse HEAD)" "$(go env GOVERSION)"
timeout -k 5s 180s nice -n 12 ionice -c 3 go build -o "$scratch/measure" ./scripts/pageload

# Each process gets a separate RSS high-water mark, including fixture setup.
for source in csv sqlite; do
  systemd-run --user --scope --quiet -p MemoryMax=512M -p MemorySwapMax=0 -p CPUQuota=150% \
    timeout -k 5s 180s nice -n 12 ionice -c 3 env GOMEMLIMIT=96MiB \
    "$scratch/measure" --full "$source" "$scratch"
done
echo 'paging workloads passed'
