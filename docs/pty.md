# Keyboard journeys in a Linux pseudo-terminal

For repeated tab, query, cancellation and resize cycles in one process,
see the [terminal soak test](terminal-soak.md).

Run these scenarios from the checkout on Linux with a working `/dev/ptmx`,
`/bin/sh`, `cp` and `cmp`. No database server, display or desktop clipboard
is needed. For a single pass, use `-count=1`.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -race -count=10 -run '^Test(FirstRun|ReportCenter|ExternalEditor)Terminal$' ./cmd/lazydb
```

Each test runs the [CLI entry point](../cmd/lazydb/main.go) in a subprocess
with a real controlling terminal. An empty temporary directory serves as
its home, configuration root, working directory and scratch space. The test
supplies an isolated environment, disables mouse input and motion, and sets
a 20-second deadline for the process group, including the editor. The tests
send keyboard bytes and resize the PTY. A virtual terminal applies partial
redraws so the next action waits for all the expected cues to appear together
on screen.

## First run

1. Start without arguments at 80×24. Look for **Add a connection** and
   **Explore sample data** and press **s**. Wait for seven orders and
   the demo SQL results.
2. Type `/customers` and press **Enter**, then `/main.orders` and **Enter**.
   Select order 102 with **Down**. Check for João in **Related**.
3. Resize to 32×12. Follow the order's parent with **o**, then press
   **Backspace** to return. Restore 80×24 and check the selection,
   Explorer and navigation hints.
4. Focus SQL with **:** and clear it with **Ctrl+R**. Run this read-only
   statement with **F5** and press **Ctrl+O** to browse the new result.

   ```sql
   SELECT name||'!' AS who FROM customers ORDER BY customer_id LIMIT 2
   ```

5. Press **Ctrl+K** and choose **Export SQL results as CSV**. Enter a new
   path and resize to 32×12. Check that the path and cancel hint remain
   visible. Press **Enter** to review the snapshot, destination and selected
   column. Press **Esc**. Verify focus returns to the first result, restore
   80×24 and check that no file appeared.
6. Repeat with an existing temporary file. Press **Enter** to review, then
   **Ctrl+Y** to confirm. Check for a conflict and unchanged contents.
   Repeat with a fresh name. Check that the file appears only after
   confirmation. Dismiss the receipt and move to the second result.
   Check for a CSV with mode `0600`,
   header `who` and values `Marina!` and `João!`.

## Report Center

The [two-row export](report-center.md#try-a-two-row-export) supplies a
masked receipt. The test opens Report Center from an edited draft, checks
the template outcome, switches to receipts at 32×12 and reveals the path
with **Ctrl+P**. It opens the report form, then returns through the same
receipt to the SQL editor.

## Returning from an interrupted editor

This scenario starts with `--demo`. **:** then **Ctrl+G** hands the
terminal to a [test editor](../cmd/lazydb/editor_linux_test.go) that changes
the draft. **Ctrl+C** must trigger its SIGINT trap. The test observes the
acknowledgment before allowing the editor to exit unsuccessfully. It checks
the cancellation dialog and that the next edit gets the original draft
byte for byte. The successful retry must show the new draft alongside the
old query results. **Ctrl+C** in lazydb prompts about unsaved SQL.
**Ctrl+Y** confirms, restores the primary screen and visible cursor, and exits.

A Linux PTY can report `EIO` when the last slave closes. While waiting for
a cue, this fails the test even if the process exited successfully. Check
the expected text, terminal size, last screen, exit status and deadline in
the failure. An early close alone cannot identify which process handled an
interrupt. The handshake exercises a controlled return from the editor.
An editor that exits immediately on SIGINT can have different scheduling.

These are simulated keyboard journeys. They do not measure whether a new
user discovers the controls, or how a physical keyboard and a particular
terminal render and deliver them. For platform checks, see the
[native terminal checklist](native.md).
