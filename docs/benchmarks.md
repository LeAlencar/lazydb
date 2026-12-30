# Performance benchmarks

For the opt-in [10 GiB CSV and million-row SQLite paging workload](paging-load.md),
use the separate Linux runner. It records time to first page and peak resident
memory and checks navigation and cancellation.

For peak RSS during [masked CSV and HTML export, manifest verification
and ZIP delivery](report-load.md), run the opt-in SQLite workload at
10,000 and 1,000,000 rows.

For process startup, first usable demo frame, keyboard latency through a
virtual terminal and peak RSS, see [Linux latency measurements](latency.md).
Use [`benchcmp release`](release-performance.md) to compare saved results
from both collectors together and get a JSON report with thresholds.

## Compare two revisions locally

Use Bash, Git and the Go version in [go.mod](../go.mod) or newer. All
inputs are synthetic. No terminal, saved profile, external database or
container is needed. Start in the candidate checkout with a clean baseline
checkout at `../lazydb-base`. Use the same collector for both revisions,
even if the baseline predates the script. Keep the captures outside the repo.

```sh
export GOFLAGS=-p=2 GOMAXPROCS=2
results=$(mktemp -d)
runner="$PWD/scripts/bench.sh"
(cd ../lazydb-base && bash "$runner") > "$results/base.txt"
bash "$runner" > "$results/candidate.txt"
go run ./scripts/benchcmp -time 15 -alloc 5 -heap 25 \
  "$results/base.txt" "$results/candidate.txt"
```

For **streaming CSV**, add `--stream` after `"$runner"` in **both** commands.
This adds the paired 10,000-row and million-row fixture. The ordinary test
suite uses 100 tables, 24 columns and a 513-row CSV. It tests the comparator
with synthetic numbers. No elapsed-time comparison runs in CI.

[The collector](../scripts/bench.sh) runs one Go test command at a time,
with a three-minute timeout per command, two logical processors, at most
two parallel builds and `GOGC=100`. It records three samples per case.
Each sample runs 100 searches or catalog edits, 998 grid moves, or one
whole export per size. Keep the complete output, including the commit,
toolchain, settings, Go benchmark headers and raw measurements. Commit
your changes before collecting so the recorded SHA identifies the code.

Keep other workloads idle and use the same machine, build options, power
mode and temporary storage for both runs. Collect a fresh baseline after
changing machines, Go versions or fixtures. The comparator rejects different
Go versions, OS, architecture, CPU labels (when available), runtime settings
or stream options. Even matching labels cannot account for thermal throttling,
disk speed or background load.

### Read the comparison

[benchcmp](../scripts/benchcmp/main.go) compares the median of each metric
separately. The percentages above are the defaults. Choose tolerances
before measuring, based on repeated runs of the same revision on your machine.

| Flag | Default | Metrics |
| --- | ---: | --- |
| `-time` | 15% | ns/op and elapsed milliseconds per CSV |
| `-alloc` | 5% | B/op, allocs/op and total bytes allocated per CSV |
| `-heap` | 25% | Sampled peak heap per CSV |

A change within the tolerance, including the boundary, is **noise**.
Larger increases are **regressions** and larger decreases are **improvements**.
For example, a move from 100 to 115 ns/op is noise at 15%, while 116 ns/op
is a regression. A positive value after a zero baseline is marked `new` and
counts as a regression. CSV throughput, starting heap and batch counts remain
in the raw logs for context.

The command exits nonzero for a regression or an unusable comparison.
It identifies missing cases or samples, incomplete captures and incompatible
runs. Fix the capture first. For a suspected regression, repeat both runs in
reverse order and inspect individual samples. The labels indicate the size
of the change. They do not establish statistical significance.

## Catalog and grid

- **Find10000Tables** calls the [object search](search.md) used by the CLI and
  the `#` picker. An in-memory backend lists 9,999 fuzzy matches followed by
  the exact table name `orders`. Each search checks that it wins the top 100
  and that both `partial` and `truncated` are set.
- **Catalog10000** opens Ctrl+K with 10,000 loaded tables. Each operation
  types the last `9` of `orders_9999` or backspaces to `orders_999`. This
  changes the filter on every key and repeats fuzzy ranking while reusing
  the palette source.
- **Grid500** moves horizontally through 32 rows of 500 fields. Each
  operation presses one arrow key. The 998 steps visit the last column
  and return to the first.

Fixture setup and initial grid measurement happen before timing. **Filter**
includes ranking and **Move** includes key dispatch. The **AndRender** cases
also build a complete 120×30 frame with reduced motion and previews disabled.
Terminal I/O is excluded. `B/op` and `allocs/op` count cumulative heap bytes
and allocations per operation.

## Streaming CSV

The paired run sends a recursive SQLite `UNION ALL` sequence through
[`Report`](../internal/export/report.go) and its normal streaming CSV writer.
Each row contains a consecutive ID and `ok`. There is one successor per
step, with no sort or accumulated input slice. The query and report both
limit rows. Each report has a one-minute context and a 16 MiB output cap.
Each subtest removes its temporary directory before the next starts.

After a GC, the test samples Go's `HeapAlloc` before the report, at every
flushed batch and on return. The maximum includes objects awaiting collection
and can miss peaks between samples. It excludes memory outside the Go heap,
so it cannot measure process RSS. The `TotalAlloc` difference counts all
bytes allocated over the run, including bytes already reclaimed. The runtime
has a soft memory limit of at most 64 MiB during the paired run. The fixture
cancels the export if sampled heap growth exceeds 32 MiB.

Elapsed time includes generation, CSV writes and batch sampling. Afterward
the test checks the report summary, progress and batch sizes, then reads the
CSV one record at a time to verify the header, every ID and value, and EOF.

## Example measurements

An earlier local run used Go 1.27.5 on Linux 7.3.6-17-omarchy, amd64,
AMD Ryzen 7 8745HS, `GOMAXPROCS=2` and `GOGC=100`, without the race
detector. The search and TUI values are medians of three runs for each metric.

| Operation | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Find10000Tables | 3,437,389 | 3,148,564 | 91,801 |
| Catalog10000/Filter | 1,469,952 | 41,400 | 35 |
| Catalog10000/FilterAndRender | 2,866,966 | 706,579 | 3,163 |
| Grid500/Move | 12,345 | 33,880 | 8 |
| Grid500/MoveAndRender | 626,406 | 178,159 | 1,801 |

Each CSV size ran once. Both files contained exactly the expected rows,
with no truncation and at most 256 rows per batch.

| Verified rows | Batches | Elapsed | Rows/s | Start heap (B) | Sampled peak heap (B) | Total allocated (B) |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 | 40 | 13.479 ms | 741,888 | 723,016 | 2,603,136 | 1,880,120 |
| 1,000,000 | 3,907 | 945.892 ms | 1,057,203 | 733,632 | 3,826,208 | 195,387,648 |

The larger export allocated 186.34 MiB over its lifetime. Its highest
observed Go heap was 3.65 MiB, compared with 2.48 MiB for the smaller run.
GC timing, CPU load and temporary storage can change these measurements.
