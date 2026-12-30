# Saved reports in the terminal browser

Open the tab for the database you want to read. Press **Ctrl+K**, search for
**Saved reports** and press **Enter**. Filter by name, move with **↑/↓** and
press **Enter** to open a [reviewed template](report-templates.md). The picker
lists files from `reports/` beside `config.json`. Your SQL draft, results and
current table stay in place.

For a grouped profile, check the [client and profile](clients.md) on the
review screen. Changing the target invalidates the review. The client
palette describes templates offline. Open **Saved reports** on the
connected tab to preview or export one.

## Try a masked demo

Save this statement as `reports/order_sample.sql` under a new name beside your
config. Run `lazydb config path` to locate the config directory.

```sql
SELECT id, name, status
FROM orders JOIN customers USING (customer_id)
WHERE id >= {{first:int}}
ORDER BY id
```

1. Open `lazydb --demo` and choose **Saved reports** → **order_sample**.
2. Enter `101` for **first**. Use **Tab** and **Shift+Tab** to move between
   fields. Enter `name,status` in **Masks**. Choose new CSV and offline HTML
   paths, such as `orders.csv` and `orders.html`. Leave either path blank to
   omit that format, or both blank for a preview only.
3. Press **Ctrl+P**. Check the target, masks and inputs, then press **Ctrl+Y**
   to read up to five rows. The demo shows five rows with `[REDACTED]` in both
   masked columns. **Truncated** means more rows exist. Move with the arrow
   keys and press **Enter** to inspect or close a record. Press **i** to
   [inspect a cell](cell-view.md) with the sample masks applied.
4. Press **e** to review the full export. Check the new paths, then press
   **Ctrl+Y** again to run a fresh read and stream **all matching rows** to the
   selected files. The demo receipt lists seven rows. Data can change between
   reads. Use a deterministic `ORDER BY` to make the samples comparable.

## Review and cancellation

- Every parameter is required. Use the [declared type](report-templates.md#definition-and-value-rules)
  and one line per value. **Ctrl+T** supplies an explicit empty text value.
  [Masks](masking.md) take comma-separated output labels. A missing label
  fails even on an empty result. A saved profile can [require masks](masking.md#require-masks-on-a-saved-profile)
  for a report. Both review screens show the required labels and any
  additional labels you entered. Leaving **Masks** blank keeps required
  masks in force. Restart lazydb after editing the rules. If the saved
  profile or its rules become unavailable or change before a read, the
  browser discards the review.
- The export review lists [suggested masks](mask-suggestions.md) for
  additional columns. Press **a** to add them to **Masks** and review a
  new preview. **Tab** lets you edit the selection before confirming.
- Both reads require confirmation. **PROD** also shows the statement with
  driver placeholders for each review. Scroll with **↑/↓** or **PgUp/PgDn**.
  **Tab** from a review or sample returns to editing and discards the preview,
  even when changing just a filename. A changed connection or template
  requires a new selection.
- **Esc** closes the flow or cancels work. **Ctrl+X** also cancels a running
  report. You can [switch tabs](tab-activity.md) while it runs. Return to the
  original tab for the sample or receipt. Existing files are preserved. The
  [report writer](reports.md) removes incomplete outputs on failure or
  cancellation. A write that already finished keeps its files.
- The preview has a 30-second deadline and a 4 MiB display budget. The
  five-row cap limits displayed rows. The database may still scan or sort
  the full result. Export has a two-minute deadline.
- The browser keeps the report and its inputs out of SQL history and saved
  drafts. Parameter values appear during entry and review. Unmasked values
  can appear in results and files. Use a restricted database account and
  review files before sharing them.
