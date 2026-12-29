# Exercise a long terminal session on Linux

The [soak test](../cmd/lazydb/soak_linux_test.go) repeats a keyboard journey
in **one** lazydb process. Run it from the repository root on Linux with
`/dev/ptmx` and read access to the child's `/proc` entries. It uses the
[private PTY harness](pty.md) and the in-memory SQLite demo. The child
gets a temporary home, configuration root, working directory and scratch
space. History stays in memory. Mouse input and motion are disabled.

## Run and replay

The regular suite runs two cycles with seed 331. To see the measurements
and exercise the [resource limits](../cmd/lazydb/soak_resources_linux_test.go),
run the smoke case with the race detector.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -race -count=1 -v -run '^TestTerminalSoak' ./cmd/lazydb
```

For a bounded local run, use the test binary's flags after `-args`.
Keep `-count=1` so the run starts fresh and all cycles share one process.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -timeout=3m -v -run '^TestTerminalSoak$' ./cmd/lazydb -args -soak-cycles=24 -soak-seed=331
```

One local run of this 24-cycle example finished in 6.18 seconds under
the 130-second session timeout. The child exited cleanly. These are
observations from that Linux run without race instrumentation.

| Measurement | RSS (KiB) | File descriptors | OS threads |
| --- | ---: | ---: | ---: |
| After cycle 1 | 47,872 | 9 | 8 |
| After cycle 24 | 50,900 | 9 | 9 |
| Peak | 51,508 | 9 | 9 |

A longer exercise is opt-in. This example allows up to 90 minutes.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -timeout=90m -v -run '^TestTerminalSoak$' ./cmd/lazydb -args -soak-cycles=1000 -soak-seed=331
```

Choose 2–10,000 cycles and an unsigned 64-bit seed. On failure, save
the revision, Go version, race setting, summary line and last screen.
Use the same seed and cycle count to replay the sequence up to the
reported `cycle` and `step`. Cycle zero covers startup and setup. Scheduling,
redraw timing and resource measurements can vary between runs.

## What each cycle checks

The first tab keeps the second row of a two-row SQL result selected
(`1102` from demo order 102). The runner waits for the current screen
to show the expected cues together before continuing.

1. Open a fresh second tab with **Ctrl+B c**. Open `main.customers` from
   **Ctrl+K** and check the selected table, first customer and grid hints.
2. Run a recursive SQLite sum with **F5**. While it is running, switch to
   the first tab and back. Check both activity markers, the active target
   and the original selection. Press **Ctrl+X** and wait for cancellation
   and the editor's run hint.
3. Clear the draft and run a query with the cycle number in each value.
   For example, the first retry runs the following statement.

   ```sql
   SELECT name||'-00001' AS who FROM customers ORDER BY customer_id LIMIT 3
   ```

4. Browse with **Ctrl+O** and check the selected value, position and
   focus. The first cycle selects `João-00001` and shrinks to 32×12.
   Later cycles use the seed to select João or Akira and a size between
   32×12 and 48×18. Check the selected row at the small size and again
   after restoring 80×24.
5. Close the second tab and confirm discarding its draft. Check the
   original demo target, selected value, row position and results focus.

Finally, confirm quitting with the remaining draft. The process must exit
successfully, restore the primary screen and show the cursor.

## Limits and interpretation

Each step has a 10-second watchdog. The whole session gets 10 seconds
plus 5 seconds per cycle, capped at one second before the Go test timeout.
On timeout the harness kills the private process group and reaps the child.

| Child resource | Absolute limit | Allowed growth after closing a tab |
| --- | ---: | ---: |
| Resident memory | 256 MiB | 64 MiB |
| Open file descriptors | 64 | 8 |
| OS threads | 32 | 8 |

The summary includes elapsed wall time from launch through shutdown.
`baseline` is the first sample after returning to a single tab and
`steady` is the latest such sample. Every return is checked against the
same baseline. The runner reads `VmRSS` in KiB and `Threads` from
`/proc/<pid>/status` and counts entries in `/proc/<pid>/fd` at keyboard
and resize checkpoints. `peak` combines the maxima for each resource.
After clean exit, the process lifetime RSS high-water mark from Linux
`wait4` also counts toward the limit.

These are regression thresholds with room for the race detector and
Go heap growth. They apply to the demo child. They do not cap the host's
memory or measure the test driver, Go heap or goroutines separately.
Short spikes in descriptor and thread counts between samples can be missed.
