# Recover an interrupted export

Keep the output directory private. A file can contain readable rows while
the query is still running. Wait for the final result before sharing it.
After a forced exit or a storage error, set aside any files whose completion
you cannot verify. A retry reads the database again and can return different
rows.

## Manifest, verification and ZIP

1. Allow **Ctrl+C** to finish cleanup. A failed `report --manifest` tries
   to remove the whole new set, including the reserved manifest. A hard
   stop can leave a readable CSV and an empty or partial manifest. If the
   [export receipt](receipts.md#interrupted-reports) is missing or cut
   short, stop and reconcile the files and any saved receipts privately
   with the operator. See [recovery hints](errors.md#recovery-hints).
2. If only [verification](report-verify.md) was interrupted, repeat it
   against the trusted manifest and the same files. Require exit 0 and
   `ok: true`. A mismatch can produce JSON on stdout and exit 1. Review the
   files and mask positions before sharing. Never edit the manifest to
   make a mismatch pass.
3. A failed [bundle](report-bundle.md) attempts to remove its unfinished
   ZIP. A hard stop can leave a partial ZIP, and losing stdout after close
   can leave a complete one. Set an unconfirmed archive aside and check
   the outcome with the operator. Verify the original files before any
   new bundle. Bundling does no manifest check of its own.

### Lost connection during a staged delivery

If the source disappears while [`report deliver`](report-deliver.md)
is reading, let the command finish cleanup. It attempts to remove the
reserved ZIP, temporary documents and manifest. Treat a surviving ZIP
without a successful receipt as unconfirmed. A recognized connection
failure reports `connection_failed` and `reconnect`. A bare end of
stream can report `operation_failed` and `stop`. A cancelled read reports
`cancelled` and `stop`. None authorizes an automatic retry.

Check the source and review the template, parameters and masks. Choose
a fresh ZIP path and run the same delivery with `--dry-run` first.
This checks the plan offline. Remove `--dry-run` for a new read and
require exit 0, a verified receipt, complete counts and the expected
mask positions before inspecting both documents.

Reproduce this from a checkout with a synthetic PostgreSQL peer on
loopback. It waits for 256 masked rows in both staged documents, with
row 257 still pending, then sends a fatal error, drops the connection or
stalls for cancellation. Each case checks cleanup and a reviewed retry
to a new ZIP containing all 257 rows.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -race ./internal/cli ./internal/mcpserver \
  -run '^TestReport(Deliver)?ConnectionLoss$' -count=10 -timeout 3m
```

### Try a rejected export and retry

Run this in a Unix shell. The first export deliberately fails with
`export_incomplete`. The retry should report seven orders and pass
verification before packaging.
Keep the receipt and ZIP outside the directory under verification.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  cd "$work"
  mkdir delivery
  export_orders() {
    lazydb --demo report 'SELECT id, customer_id FROM orders ORDER BY id' \
      --mask customer_id --csv delivery/orders.csv --require-complete \
      --manifest delivery/delivery.json --json "$@"
  }
  status=0
  export_orders --limit 1 >rejected.json || status=$?
  test "$status" = 1
  test ! -s rejected.json
  test ! -e delivery/orders.csv
  test ! -e delivery/delivery.json
  export_orders >receipt.json
  lazydb report verify delivery/delivery.json --require-mask 1 --json
  lazydb report bundle --receipt receipt.json --include delivery/orders.csv \
    --zip orders.zip --json
  echo "Demo files in $work"
)
```

## Incremental checkpoint

The [incremental command](incremental-reports.md#inspect-and-recover)
publishes the CSV, replaces the checkpoint, then prints the receipt.
An interruption between these steps can leave a complete CSV with either
the old or the new checkpoint. Stop competing writers and check the files
before choosing the next interval. Never promote a staging file by hand.

For example, suppose the last confirmed upper bound was `104` and a run
with `--upper 106` lost its receipt. Repeat that request with the same
profile, template, parameters and masks, a fresh CSV path and `--dry-run`.
Keep the original `--lower` only if this was the first window.

- If the same plan still succeeds, retry with `--upper 106` without
  `--dry-run`. Expect IDs 104 and 105 in the demo. Reconcile
  duplicates before using the next window. Never assume that a surviving
  CSV advanced the cursor.
- If the upper bound no longer advances, the initial checkpoint already
  exists or the state is uncertain, reconcile the published file with the
  last confirmed window.
  A lost receipt can follow a successful commit. Review any deliberate
  reset separately. Do not supply a later lower bound to skip the gap.

From a source checkout, reproduce the cancellation and storage failures
with synthetic data. The short writes run on Linux in disposable child
processes with a per-process file size limit.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/cli -count=1 -v \
  -run '^(TestReportStorageRecovery|TestReportVerificationRecovery|TestIncrementalCheckpointCancellation)$'
```

## Multi-client batch

1. Press **Ctrl+C** once to stop the batch. Allow time for the workers to
   close their files and finish the manifest. With `--json`, keep stdout
   separate from stderr. Exit status 1 can still include successful clients
   on stdout. Open the private `manifest.json` named by `manifest`.
2. Match each client and profile to its own entry in `targets`. The
   `failed` count includes cancellations. A batch with one success, one
   failed read and two cancellations reports three failed targets.

   | Status | What to do |
   | --- | --- |
   | `succeeded` | Keep the files listed in this receipt. Check the row count, completeness and masked columns. |
   | `failed` | Read `stage` and `error_code`. Resolve the cause before retrying. |
   | `cancelled` | `queued` means the job never started. At `export`, rows may already have been written. Neither has a receipt. |
   | `skipped` | Find the successful files in the earlier run. This retry wrote none for that target. |

3. Check for leftover files. A failed or cancelled export attempts to
   remove its own unfinished files. If the manifest is missing or incomplete,
   reconcile any surviving receipts and destinations before selecting
   targets manually. Never infer success from a filename or edit a manifest
   to force a retry.
4. Review the current template, profiles, parameters and masks. Repeat the
   [original batch command](batch-reports.md#try-csv-html-and-a-retry)
   with `--retry-failed PATH` pointing to this run's manifest. Add `--dry-run` first
   to check which targets are planned. Remove `--dry-run` to execute.
   Only failed and cancelled selections run, in a fresh directory. Keep
   both manifests to locate all successful files.

## Terminal SQL rerun

1. Return to the exporting tab with **Ctrl+B** then **n** or **p**.
   The number of rows written shows progress. Press **Ctrl+X** or **Esc**
   while saving to cancel. Wait for the final dialog before dismissing it.
   After a failure or cancellation, check that the partial file is gone.
2. If the connection is healthy, you can review the same completed result
   again. After a disconnect, press **F12** in that tab to
   [reconnect](reconnect.md). The tab keeps its drafts, buffers, focus,
   client and production guard. Reconnecting clears prior results and
   executes no draft or export automatically.
3. Verify the target and the intended SQL. The draft may have changed
   since the original result. After reconnecting, use **F6** for the
   selection or current statement, or **F5** for a reviewed whole draft.
   Wait for a completed grid.
4. Choose **Ctrl+K → Export SQL results** and the format. Press **F2**
   for [Rerun SQL](exports.md#choose-the-rows). Check the visible fields.
   **F3** switches to all fields, including hidden ones. Apply masks
   again with **F4**. Choose an unused path. Check the
   target, original statement and mask positions before **Ctrl+Y**.
   Require **Export complete** and check the final row count.
