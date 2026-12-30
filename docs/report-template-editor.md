# Create or edit a report template

Open **Ctrl+K**, type `template` and choose **Report template editor**.
**New from SQL draft** copies the entire active SQL buffer, even when a
selection is highlighted. Choose a saved name instead to edit that file.
Opening, reviewing and saving work offline. Your SQL buffer, cursor and
results stay in place.

On a replacement review, press **h** to [keep and restore prior SQL](template-versions.md).
Retention is off by default. Review the old SQL for sensitive literals first.

## Try it with demo orders

Start `lazydb --demo`. Press **Ctrl+B** followed by **a** to open an empty
[SQL buffer](sql-buffers.md). Paste this draft without running it.

```sql
SELECT id, status, total
FROM orders
WHERE id >= {{first:int}}
ORDER BY id
```

1. Choose **Ctrl+K** → **Report template editor** → **New from SQL draft**.
   Enter a new name such as `demo_orders`. Use **Tab** or **Shift+Tab** to
   move between the name and SQL. **Enter** adds a line in SQL.
2. Press **Ctrl+P**. Review `reports/demo_orders.sql`, one required
   parameter named `first` of type `int`, and the entire SQL text. Scroll
   with **↑/↓**, **PgUp/PgDn** or **Home/End**. **Tab** returns to editing.
3. Press **Ctrl+Y** on the review to create the file. Find it under
   **Ctrl+K** → [Saved reports](browser-reports.md) → **demo_orders**.
   The run form asks for `first`. Press **Esc** to leave without reading rows.
4. Reopen **Report template editor** and choose **demo_orders**. Change
   `{{first:int}}` to `{{minimum:int}}`. Check the new parameter with
   **Ctrl+P**. Only **Ctrl+Y** on **Replace template?** replaces the file.
   Enter a different unused name to save a copy instead.

Check the definition offline with `lazydb report describe demo_orders --json`.
After replacement it lists `minimum` as a required integer. Preview and
export each require separate approval in the browser.

## Validation and file safety

- Follow the [report name and marker rules](report-templates.md#definition-and-value-rules).
  Validation checks names, typed markers and the shape of one SELECT or
  VALUES query, optionally with WITH. The database checks dialect, objects
  and permissions when you explicitly run a report.
- Only the SQL source is saved. Replace sensitive literals with unquoted
  markers before saving. Literals and comments remain in plain text.
  The editor never collects parameter values. All profiles share the
  definition, so check uses in presets and schedules before replacing it.
- The editor supports UTF-8 up to 1 MiB and 10,000 lines. Use spaces for
  indentation and consistent LF or CRLF line endings. If the editor cannot
  load the text exactly, edit the file separately.
- The file goes in `reports/` beside `config.json`. New directories use
  mode 0700 and files use 0600 on Unix. On Windows, check the directory ACL.
  The editor rejects symbolic links and stages a complete file beside the
  destination. A new name cannot overwrite another file. A replacement
  checks file identity, metadata and exact contents again before rename.
  After a crash, a leftover `.lazydb-NAME.sql.tmp` can block another save.
  Check that no writer is active before moving that file aside.
- **Esc** closes the editor or review and leaves the source untouched.
  During a save, **Esc** requests cancellation. A completed write stands.
  A failed or cancelled save keeps the edit available. If the file changed,
  save under a new name or reopen the current version before editing again.
