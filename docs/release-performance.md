# Compare release performance offline

Run `benchcmp release` on two saved capture directories. Each must contain
the original [Linux latency capture](latency.md) as `latency.json` and
the complete [benchmark log](benchmarks.md) as `bench.txt`. The command
reads those files locally. It runs no workloads, performs no Git operations
and needs no database. The comparison is optional and runs outside
`make check` and CI.

## Replay the synthetic example

From the project root, build the comparator once with the Go toolchain
from [go.mod](../go.mod) or newer. Use the compiled command to preserve
its exit codes. `go run` maps both nonzero codes to 1.

```sh
export GOFLAGS=-p=2 GOMAXPROCS=2 GOTOOLCHAIN=local GOPROXY=off
work=$(mktemp -d)
go build -o "$work/benchcmp" ./scripts/benchcmp
base=scripts/benchcmp/testdata/baseline
next=scripts/benchcmp/testdata/candidate

"$work/benchcmp" release -time 20 -rss 20 -heap 30 "$base" "$next"

status=0
"$work/benchcmp" release "$base" "$next" || status=$?
test "$status" -eq 1

status=0
"$work/benchcmp" release -json "$base" "$next" > "$work/report.json" || status=$?
test "$status" -eq 1
```

The first command passes at the inclusive limits. The default comparison
flags **4 of 31 metrics**. First-frame p95 rises from 30 to 36 ms (+20%),
demo RSS p95 from 40,000 to 48,000 KiB (+20%), search from 100 to 116 ns/op
(+16%) and million-row CSV peak heap from 1,000 to 1,300 bytes (+30%).
These numbers are synthetic. To replay a missing file and a revision
mismatch, mix the same fixtures in a new directory.

```sh
mkdir "$work/incomplete"
cp "$next/latency.json" "$work/incomplete/"
status=0
"$work/benchcmp" release "$base" "$work/incomplete" || status=$?
test "$status" -eq 2
cp "$base/bench.txt" "$work/incomplete/"
status=0
"$work/benchcmp" release "$base" "$work/incomplete" || status=$?
test "$status" -eq 2
```

## Save one capture per release

On a quiet Linux host with dependencies already cached, run the following
from each clean release commit as part of its normal preparation. Keep the
printed directory outside the checkout for the next release. Use the same
collector versions, toolchain, build options, storage and power settings.
Choose whether to include `--stream` consistently for both releases.

```sh
(
  set -eu
  export GOFLAGS=-p=2 GOMAXPROCS=2 GOGC=100 CGO_ENABLED=0
  export GOTOOLCHAIN=local GOPROXY=off
  test -z "$(git status --porcelain)"
  capture=$(mktemp -d)
  go build -o "$capture/latency" ./scripts/latency
  go build -buildvcs=true -trimpath -ldflags='-s -w' -o "$capture/lazydb" ./cmd/lazydb
  "$capture/latency" collect "$capture/lazydb" > "$capture/latency.json"
  bash scripts/bench.sh --stream > "$capture/bench.txt"
  printf 'Saved %s in %s\n' "$(git rev-parse HEAD)" "$capture"
)
```

Set `base` to the previous release directory and `next` to the new one.
Run the built comparator with limits chosen **before** measuring.

```sh
"$work/benchcmp" release -time 15 -rss 10 -alloc 5 -heap 25 "$base" "$next"
```

Within each directory, the commit, Go version, Linux target, architecture
and CPU label (when Go supplies one) must agree. Across directories, the
latency fixture, host, build metadata, Go version, benchmark settings and
stream option must match. Versions and revisions may differ. Matching
metadata cannot establish equal system load. If a metric regresses, inspect
the raw samples and repeat the measurement before making a release decision.
Save both inputs and the `-json` report with the release evidence.

## Read the verdict

| Flag | Default | Metrics |
| --- | ---: | --- |
| `-time` | 15% | Median and p95 of CLI discovery, first demo frame and arrow navigation, median ns/op and CSV elapsed time |
| `-rss` | 10% | Median and p95 of CLI and demo peak resident memory |
| `-alloc` | 5% | Median B/op, allocs/op and CSV total allocated bytes |
| `-heap` | 25% | Median sampled peak Go heap per CSV |

The terminal lists changes outside tolerance. Use `-json` for all 25 metrics
(31 with both CSV sizes). Schema version 1 includes `status`, `compatible`,
`baseline` and `candidate` metadata, `regressions` and ordered `metrics`.
Each metric gives the case, statistic, unit, sample count, baseline and
candidate values, signed `delta` (candidate minus baseline), `change_percent`,
`tolerance_percent` and `result`. Latencies use ns in JSON and ms in the
terminal. An increase beyond tolerance is a `regression`, a decrease beyond
it an `improvement`, and the rest `noise`. A zero baseline followed by a
positive value is always a regression with a null percentage (`new` in
the terminal). Two zeros have a 0% change.

| Exit | Status | Meaning |
| ---: | --- | --- |
| 0 | `pass` | The captures are compatible and no metric regressed. |
| 1 | `regression` | At least one metric exceeded its limit. |
| 2 | `invalid` | Missing, malformed or incompatible captures, or invalid limits. Check `error` and fix the input. The metrics array is empty. |

Usage and output errors also exit 2 and report the problem on stderr.
