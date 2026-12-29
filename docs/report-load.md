# Measure a streaming report, verification and ZIP delivery

The [Linux runner](../scripts/bench-reports.sh) measures one SQLite query
writing CSV and HTML together, then checks the [delivery manifest](report-verify.md)
in a fresh process. A third process runs a separate query through the
[verified ZIP delivery](report-deliver.md) used by `report deliver`.
Each size and operation has an independent memory measurement.

## Reproduce the run

Use a Linux system with cgroup v2, a systemd user session, Bash, Go, Git,
GNU coreutils, awk and ionice. Choose an existing writable directory on
ext4, Btrfs or XFS outside Git. The launcher requires 1 GiB each of free
disk and available RAM. Allow extra space for the Go build cache.
From the checkout root, run the following with an absolute scratch path.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 bash scripts/bench-reports.sh --full /path/to/scratch
```

Keep the commit, Go version and all measurement lines. Expect
`report workloads passed` and exit status zero. The runner uses only the
in-memory SQLite demo backend. No saved connection or external server is
needed.

Each worker has a 50-second context deadline, a 60-second outer timeout
with five seconds of kill grace, a 100% CPU quota, a 64 MiB Go soft memory
limit and a 256 MiB cgroup limit including file cache, with swap disabled.
It checks the cgroup limits before starting. Linux `RLIMIT_FSIZE` caps each
file at 128 MiB. The manifest writer limits its own output to 1 MiB.
The plain export is removed before ZIP delivery starts. The upper bound
for simultaneous output is 257 MiB for a plain export and 385 MiB during
packaging (CSV, HTML, manifest and ZIP). These bounds exclude filesystem
overhead, the worker binary and build cache. The build has a separate
180-second timeout and runs outside the worker limits.

The launcher removes each delivery before the next size and cleans its
private directory on exit, errors and handled interrupts. A machine crash
or SIGKILL of the launcher may leave a `lazydb-reports.*` directory in the
chosen scratch location.

## What the numbers cover

1. A separate 513-row probe cancels the report after the first flushed
   batch. It requires a cancellation error and an empty delivery directory.
2. **Export** times [Report](../internal/export/report.go), including row
   generation, masking, [contract checks](../scripts/reportload/contract.json),
   encoding, hashing, file closes and manifest creation. Rows per second
   count the input once. The read-only recursive `UNION ALL` generates
   IDs 1 through N, a fresh 16-digit hexadecimal token per row and a
   synthetic contact. The query and the report both cap rows at N.
   The worker requires a complete receipt, mask index 2, both output paths
   and progress in batches of at most 256 rows.
3. **Verify** times [VerifyManifest](../internal/export/verify.go) against
   the entire directory, requiring mask index 2 and complete coverage.
   MiB/s uses combined logical CSV and HTML bytes. The worker also checks
   the declared file names, formats, row and column counts.
4. **Scan** separately reads the files one line at a time with bounded
   scanners. It checks both headers, every consecutive ID including the
   first and last, identical tokens, literal `[REDACTED]` in both formats,
   the HTML summary and both ends of file. Re-executing the query per
   format would generate different tokens. This check relies on the
   fixed fixture and the current writers' single-line records.
5. **Deliver** times [Deliver](../internal/export/deliver.go) from ZIP
   reservation through the receipt callback and cleanup. It repeats the
   same SQLite fixture with fresh tokens, the same contract and a required
   mask at index 2. The timer includes staging, manifest checks, compression,
   summary and inventory generation and verification of the closed ZIP.
   It excludes CLI parsing, connection setup and receipt serialization.
6. **ZIP scan** independently requires a single completed archive,
   a verified and complete receipt, the expected count and mask, and
   exactly four entries. The [checker](../scripts/reportload/delivery_linux.go)
   hashes the compressed file, then streams the two documents through the
   same row checks while computing their SHA-256 digests. It compares the
   sizes and hashes with the receipt and checks the summary digest and
   exact summary and inventory bytes. Only the two small metadata entries
   are buffered, each bounded by its expected length plus one byte.
   Nothing is extracted to disk.

Peak RSS comes from Linux `getrusage(RUSAGE_SELF)` in KiB. It includes
process startup and setup, which the operation timers exclude. The verifier
records RSS before the independent row scan. The delivery worker records
its high-water mark before the ZIP scan and again after it. The latter
includes both phases. The compiler and filesystem cache are outside these
RSS measurements.

## Measured ZIP delivery

One run of `59de5f68ddfc851656474b9c47e8c092f208e805` used Go 1.27.5
on Linux 7.3.11-1-omarchy amd64 and Btrfs. The workers ran under the
256 MiB cgroup ceiling with no swap, 100% CPU quota, 64 MiB Go soft
limit and 128 MiB per-file cap described above. Both ZIPs passed all
entry and row checks. The cancellation probe and cleanup of the scratch
directory also passed.

| Rows | Deliver | Rows/s | Delivery peak RSS (KiB) | ZIP scan | Peak RSS through scan (KiB) |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 | 26.391 ms | 378,924 | 26,912 | 5.357 ms | 27,548 |
| 1,000,000 | 5,444.988 ms | 183,655 | 30,176 | 538.849 ms | 31,916 |

| Rows | ZIP bytes | CSV bytes inside ZIP | HTML bytes inside ZIP |
| ---: | ---: | ---: | ---: |
| 10,000 | 271,404 | 388,917 | 1,001,960 |
| 1,000,000 | 26,877,683 | 40,888,919 | 101,891,964 |

These are single observations for the generated three-column fixture.
Random tokens affect compression. The runner records final byte counts.
Peak disk use was not measured.

## Earlier plain export and verification run

One run of `8de3a4c5c9497ff789824277b84af342bf59e12a` used Go 1.27.5 on
Linux 7.3.11-1-omarchy amd64, an AMD Ryzen 7 8745HS and Btrfs. The runner
used the limits above, `GOMAXPROCS=2` and `GOGC=100`. Both exports passed
verification and the full row comparison. The cancellation probe and
scratch directory cleanup also passed.

| Rows | Export | Rows/s | Export peak RSS (KiB) | Verify | MiB/s | Verify peak RSS (KiB) |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10,000 | 17.340 ms | 576,700 | 26,668 | 0.961 ms | 1,379.6 | 22,260 |
| 1,000,000 | 1,809.909 ms | 552,514 | 29,432 | 77.212 ms | 1,763.5 | 22,144 |

| Rows | CSV bytes | HTML bytes | Manifest bytes | Row scan |
| ---: | ---: | ---: | ---: | ---: |
| 10,000 | 388,917 | 1,001,960 | 359 | 2.509 ms |
| 1,000,000 | 40,888,919 | 101,891,964 | 365 | 211.240 ms |

The 100-fold row increase added 2,764 KiB to observed export peak RSS.
These are single observations for three narrow columns. The exporter
closes files without forcing them to storage, and verification follows
immediately with an uncontrolled filesystem cache. Wider rows, different
formats, host load and cache state can change the results.

## Small automated cases

On Linux the ordinary suite runs [small fixtures](../scripts/reportload/main_linux_test.go)
with 512 and 513 rows. They cover cancellation and reuse of output names,
exact and partial batches, files mixed from separate queries and same-size
edits to IDs, masks and counts. A [513-row delivery](../scripts/reportload/delivery_linux_test.go)
checks both documents, rejects incorrect receipts, modified ZIP metadata
and leftover staging files, and exercises scan cancellation.
Only the explicit launcher runs the large cases.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 ./scripts/reportload
```
