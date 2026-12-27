# Performance benchmarks

Run these commands in order from the repository root with the Go version
in [go.mod](../go.mod) or newer. Use the same machine and build settings
on both revisions. Keep other tests and benchmarks idle. Each command
targets one package, and the subcases run serially. All inputs are synthetic.
No terminal, saved profile, external database or container is needed.

```sh
export GOGC=100
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/objectsearch -run '^$' \
  -bench '^BenchmarkFind10000Tables$' -benchmem -benchtime=100x -count=3
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^$' \
  -bench '^BenchmarkCatalog10000$' -benchmem -benchtime=100x -count=3
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^$' \
  -bench '^BenchmarkGrid500$' -benchmem -benchtime=998x -count=3
GOFLAGS=-p=2 GOMAXPROCS=2 LAZYDB_BENCH_EXPORT=1 go test ./internal/export \
  -run '^TestStreamCSVScale$' -timeout=3m -count=1 -v
```

The ordinary test suite checks the same interactions with 100 tables,
24 columns and a 513-row CSV. The million-row run requires explicit opt-in.
Use the timings for comparison across runs. There are no latency thresholds.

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

## Measured results

One local run used Go 1.27.5 on Linux 7.3.6-17-omarchy, amd64, AMD Ryzen 7
8745HS, `GOMAXPROCS=2` and `GOGC=100`, without the race detector. The
search and TUI values are medians of the three runs above for each metric.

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
