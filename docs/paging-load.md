# Measure paging on large local data

The opt-in [runner](../scripts/bench-pages.sh) exercises the [file
pager](paged-render.md) and [table browser](paging.md) directly. It
generates its own data and needs no connection, profile or terminal.

## Reproduce a full run

Use a Linux machine with a systemd user session, cgroup v2, Bash, Go, Git,
GNU coreutils, `flock` and `ionice`. Choose an existing, writable, disk-backed
ext4, Btrfs or XFS directory **outside Git**. Allow at least 15 GiB free
there, plus space for Go's build cache, and 4 GiB of available RAM.
From the checkout, run the following with the absolute path to that directory.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 bash scripts/bench-pages.sh --full /path/to/scratch
```

Save the commit, toolchain and both result lines. Expect a final
`paging workloads passed` and exit status zero. The launcher holds a
per-user lock in `XDG_RUNTIME_DIR` and runs one worker at a time at low CPU
and idle I/O priority. Each worker has a 150% CPU quota, a 96 MiB Go soft
memory limit, a 512 MiB cgroup limit including file cache, and no swap.
It checks the memory cap, filesystem, available RAM and free space before
generating data. It reserves 4 GiB beyond the remaining CSV bytes or a
128 MiB SQLite allowance. CSV generation repeats the checks every 128 MiB.

Each worker has a 170-second context deadline and an outer 180-second
timeout with a five-second kill grace period. The worker removes its private
fixture directory. The launcher also removes its temporary directory on
exit, including errors, timeouts and handled interrupts. If the launcher
itself is killed with SIGKILL or the host loses power, check the scratch
directory for a leftover `lazydb-pages.*` directory from that run.

## What the checks cover

- **CSV** streams an 11-byte header and 10,485,761 records through a 1 MiB
  buffer. Each 1,024-byte record contains a consecutive eight-digit ID
  starting at 10000001, a comma, 1,014 copies of `x` and a newline.
  The worker checks the logical file size before opening it. The jump to
  EOF crosses the sparse index's first compaction and leaves one row on the
  final 128-row page.
- **SQLite** creates a disk database using a recursive `UNION ALL` to insert
  1,000,000 rows into `items(id INTEGER PRIMARY KEY, payload TEXT NOT NULL)`.
  IDs start at 10000001 and the payload is `ok`. The worker reopens the
  database read-only, describes the table and calls `TableQuery.BrowsePage`.
  Adjacent requests use the primary key cursor except on return to page
  one. A deep offset reaches the last full 200-row page. A separate count
  verifies the fixture after navigation.

Both workers visit pages 1, 2, 3, 2 and 1. They cancel a jump to the end
and require `context.Canceled`, retry on the same reader, go back and forward
twice at the end, then return to page 1. Each checks the page length and
every returned ID, plus the CSV start and total or SQLite lookahead flag.

`setup` measures fixture creation. `first_page` includes opening the source,
reading metadata and verifying the first page. `canceled_jump` measures the
whole canceled call, including the timer delay of 10 ms for CSV and 1 ms
for SQLite. `last_page` measures the retry, which may reuse offsets or
cached data. `peak_rss_KiB` comes from Linux `getrusage(RUSAGE_SELF)` and
includes setup and navigation in that worker. It excludes the compiler
and filesystem cache. The runner does not clear the host's caches.

These checks cover the underlying paging APIs. Terminal rendering, keyboard
latency, other formats and engines, concurrent writes and a full audit of
every skipped row are outside the workload.

## Measured full-size run

One local run of commit `3f41d05e867113373ce02015c28152ac13cb7ab9`
used Go 1.27.5 on Linux 7.3.11-1-omarchy amd64, an AMD Ryzen 7 8745HS,
Btrfs with Zstandard compression, and the limits above. Both workers
passed all navigation, cancellation and retry checks. The temporary
directory was empty after the runner exited.

| Source | Rows | Logical bytes | Setup | First page | Canceled jump | Last page retry | Peak RSS (KiB) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| CSV | 10,485,761 | 10,737,419,275 | 1.422 s | 672.799 µs | 10.144 ms | 14.738 s | 30,976 |
| SQLite | 1,000,000 | 12,091,392 | 768.267 ms | 734.855 µs | 1.303 ms | 13.861 ms | 29,776 |

The CSV payload compresses readily. File sizes are logical lengths, and
setup time reflects this particular filesystem. The first page took less
than a millisecond in each run. Reaching the last CSV page required
scanning the intervening records. Treat these as single observations
with uncontrolled cache state.

## Small automated cases

On Linux, the regular test suite runs [small fixtures](../scripts/pageload/main_linux_test.go)
of 512 and 513 CSV records and 800 and 801 SQLite rows. These exercise both
exact and partial last pages. They use already canceled requests to keep
the checks independent of scheduling. Additional cases check invalid sizes,
insufficient resources, a duplicate ID and cleanup after success and
cancellation. No full-size job runs in CI.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 ./scripts/pageload
```
