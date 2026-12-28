# Recover an interrupted export

Keep the output directory private. A file can contain readable rows while
the query is still running. Wait for the final result before sharing it.
After a forced exit or a storage error, set aside any files whose completion
you cannot verify. A retry reads the database again and can return different
rows.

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
