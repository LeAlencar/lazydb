#!/usr/bin/env bash
# From the checkout root, run one isolated phase of docs/first-use.
set -euo pipefail
umask 077
case "${1:-}" in
    start)  args=() ;;
    export) args=(--demo) ;;
    *) echo 'usage: bash scripts/firstuse/demo.sh start|export' >&2; exit 2 ;;
esac

root=$PWD
room=$(mktemp -d /tmp/lazydb-firstuse.XXXXXXXX)
trap 'rm -rf -- "$room"' EXIT
mkdir "$room/files"
cd "$room/files"
printf 'Private working directory (deleted on exit) %s\n' "$PWD"
read -r -p 'Note this directory, then press Enter to start. ' _
env -i HOME="$room" XDG_CONFIG_HOME="$room/config" PATH=/usr/bin:/bin \
    TERM="${TERM:-xterm-256color}" LANG="${LANG:-C.UTF-8}" LAZYDB_REDUCE_MOTION=1 \
    "$root/bin/lazydb" "${args[@]}"

if [[ $1 == export ]]; then
    if [[ -f shipped.csv && ! -L shipped.csv ]] && cmp -s shipped.csv "$root/docs/first-use/facilitator/shipped.csv"; then
        echo 'shipped.csv matches the reference bytes.'
    else
        echo 'No exact match for shipped.csv. Use the pre-exit inspection to score.'
    fi
fi
