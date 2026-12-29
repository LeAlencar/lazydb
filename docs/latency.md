# Startup and browsing latency on Linux

Use the [local collector](../scripts/latency) to time the compiled binary
and see the effect of a change on latency and peak resident memory. It
uses an in-memory SQLite demo and a private Linux pseudo-terminal (PTY).
It needs no database server, desktop session, clipboard or saved connection.

## Collect two revisions

Start in the clean candidate checkout with a clean baseline at
`../lazydb-base`. Use the same Go toolchain and collector for both.
Linux needs `/dev/ptmx`, `/proc` with a CPU model or hardware label,
and a temporary directory that allows execution. Save binaries and results
outside the checkouts so Git can stamp each build with its clean revision.

```sh
set -eu
export GOFLAGS=-p=2 GOMAXPROCS=2 GOGC=100 CGO_ENABLED=0
results=$(mktemp -d)
go build -o "$results/latency" ./scripts/latency
build_lazydb() {
  go build -buildvcs=true -trimpath -ldflags='-s -w' -o "$1" ./cmd/lazydb
}
(cd ../lazydb-base && build_lazydb "$results/base")
build_lazydb "$results/candidate"
"$results/latency" collect "$results/base" > "$results/base.json"
"$results/latency" collect "$results/candidate" > "$results/candidate.json"
"$results/latency" compare "$results/base.json" "$results/candidate.json"
```

Run one capture at a time on the same otherwise idle host. Keep the power
mode, build flags, scheduler priority and temporary storage the same. The
collector checks the binary's Go metadata before launch. It accepts a
native Linux lazydb build with `-trimpath`, CGO disabled and clean VCS
metadata. Use trusted local builds. Each pair gets an empty directory as
its home, configuration root, working directory and temporary storage.
The children receive a fixed environment with two Go processors,
`GOGC=100`, reduced motion and mouse input disabled.

## What a sample includes

The collector discards **one complete warm-up pair** before recording 20
pairs. Each pair runs discovery to completion, then starts a separate demo
process. Every process starts fresh and every demo seeds its own database.
The executable and filesystem caches may be warm. The collector leaves OS
caches alone and makes no claim about first launch after boot.

| Metric | Start | Stop |
| --- | --- | --- |
| CLI discovery | Just before launching `lazydb --help --json` | Process exit and complete stdout capture through a pipe. JSON decoding and checking version and commands follow the timer. |
| First demo frame | Immediately before PTY creation and `lazydb --demo` launch | The virtual screen shows seven rows, order 101 selected, record 1/7, the SQL aggregate 211.25 and the palette hint together. |
| Arrow to selection | Just before writing one arrow sequence to the PTY | The selection marker and record counter agree on the new order on that same usable screen. |
| CLI and demo peak RSS | Each child process starts | Linux reports its lifetime high-water mark in KiB on exit, including shutdown. The demo peak includes startup and all 12 keys. |

The collector prepares an 80×24 virtual terminal before starting the demo
timer. It applies partial redraws with `charm.land/cvt`, drains probe replies
and inspects the current screen after each PTY read. It sends six Down keys
to order 107, six Up keys back to 101, then `q` and waits for clean exit.
It waits for each selection before sending another key. A 15-second
deadline per pair catches a stalled child or changed screen cues. A
failed pair aborts the capture.

These are **end-to-end timings through a virtual terminal**. They include
process scheduling, Bubble Tea frame pacing, PTY traffic, emulator work
and screen matching. The keyboard samples come from continuous browsing,
so a key can wait for the next scheduled repaint. The timer stops as
soon as the cues match, even if a related-row preview is still pending.
Physical keyboard delay, a graphical terminal, the compositor and display
refresh are outside this measurement. The [grid microbenchmarks](benchmarks.md#catalog-and-grid)
isolate Go model updates and view construction.

The collector reads each child's `ru_maxrss` after exit without polling or
adding a profiler. RSS includes resident executable pages, heap, stacks
and other mappings. It can include shared pages. The
[streaming benchmark](benchmarks.md#streaming-csv) measures sampled Go heap
and cumulative allocations separately.

## Interpret the comparison

Keep the raw JSON. Durations are in nanoseconds and RSS is in KiB. Each
capture records the CLI version and Git revision, workload, sample counts,
Linux kernel, CPU model, logical CPU count, architecture, toolchain and
build settings. The comparator rejects missing, extra or nonpositive
samples, unknown fixtures and different host or build metadata. Versions
and revisions may differ. Identical metadata cannot guarantee identical
load, cooling or build options.

The table shows the median and nearest-rank p95 for each metric. The
median averages the two middle observations. For 20 launches, p95 is the
19th smallest. For the 240 pooled key presses, p95 is the 228th smallest.
Keys in one session share process state. Delta is candidate minus baseline,
in milliseconds or KiB. Change divides that delta by the baseline.
Positive numbers mean slower responses or higher memory use.

Repeat in reverse order before investigating small changes. A single
slow launch can move the tail. `latency compare` has no pass/fail thresholds.
For an opt-in comparison with thresholds and Go benchmarks, see the
[release performance guide](release-performance.md).
Ordinary tests check the saved capture's format, then use
synthetic numbers and screen cues for the calculations and error cases.

## Observed baseline

This [raw capture](../scripts/latency/testdata/v0.6.0.json) used lazydb
v0.6.0 at `e9f16a5378529ef4df8e78a10895305b89016f24`, Go 1.27.5,
Linux 7.3.11-1-omarchy, amd64 v1 and an AMD Ryzen 7 8745HS with 16
logical CPUs. It ran serially at nice 12 with idle I/O priority. The
build used the flags above. These values describe this host and run.

| Metric | Samples | Median | p95 |
| --- | ---: | ---: | ---: |
| CLI discovery | 20 | 9.540 ms | 9.867 ms |
| First demo frame | 20 | 28.449 ms | 29.412 ms |
| Arrow to selection | 240 | 16.334 ms | 17.372 ms |
| CLI peak RSS | 20 | 26,152 KiB | 26,536 KiB |
| Demo peak RSS | 20 | 40,064 KiB | 40,740 KiB |

To reproduce the table from the saved samples without launching lazydb,
compare the capture to itself. Both columns should match with zero deltas.
Collect a fresh local baseline for evaluating changes on another machine.

```sh
sample=scripts/latency/testdata/v0.6.0.json
GOFLAGS=-p=2 GOMAXPROCS=2 go run ./scripts/latency compare "$sample" "$sample"
```
