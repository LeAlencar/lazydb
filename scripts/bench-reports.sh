#!/usr/bin/env bash
# Keep the owner of the temporary files outside the worker resource limits.
set -euo pipefail
umask 077
ulimit -c 0
if [[ $# != 2 || $1 != --full || $2 != /* || ! -d $2 ]]; then
  echo 'usage: bash scripts/bench-reports.sh --full /absolute/scratch-directory' >&2
  exit 2
fi
root=$(realpath -e -- "$2")
if git -C "$root" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo 'choose a scratch directory outside Git' >&2
  exit 2
fi
case $(stat -f -c %T -- "$root") in
  ext2/ext3|btrfs|xfs) ;;
  *) echo 'choose disk-backed ext4, Btrfs or XFS storage' >&2; exit 2 ;;
esac
if ! df -B1 --output=avail -- "$root" | awk 'NR == 2 {ok = $1 >= 1073741824} END {exit !ok}' ||
   ! awk '/^MemAvailable:/ {ok = $2 >= 1048576} END {exit !ok}' /proc/meminfo; then
  echo 'need 1 GiB each of free disk and available RAM' >&2
  exit 1
fi

scratch=$(mktemp -d -- "$root/lazydb-reports.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
trap 'exit 130' INT TERM HUP
export GOFLAGS=-p=2 GOMAXPROCS=2 GOGC=100
printf 'commit=%s toolchain=%s\n' "$(git rev-parse HEAD)" "$(go env GOVERSION)"
cd scripts/reportload
timeout -k 5s 180s nice -n 12 ionice -c 3 go build -o "$scratch/measure" .

run_worker() {
  systemd-run --user --scope --quiet -p MemoryMax=256M -p MemorySwapMax=0 -p CPUQuota=100% \
    timeout -k 5s 60s nice -n 12 ionice -c 3 env GOMEMLIMIT=64MiB \
    "$scratch/measure" --full "$1" "$2" "$scratch/delivery"
}

mkdir "$scratch/delivery"
run_worker cancel 513
for rows in 10000 1000000; do
  # Fresh processes give each operation its own RSS high-water mark.
  run_worker export "$rows"
  run_worker verify "$rows"
  rm -- "$scratch/delivery/"{rows.csv,rows.html,delivery.json}
  # Keep the plain export out of the ZIP worker's staging budget.
  run_worker deliver "$rows"
  rm -- "$scratch/delivery/delivery.zip"
done
rmdir "$scratch/delivery"
echo 'report workloads passed'
