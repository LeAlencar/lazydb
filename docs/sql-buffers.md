# Edit several SQL files on one connection

Open a tab for the database you want. Each tab starts with one SQL buffer.
Use more buffers to keep queries side by side in the same workspace. They
share the connection pool, profile and production guard. Each keeps its own
draft, caret, selection, scroll position, formatting undo, recalled queries
and [result history](result-history.md).

Press **Ctrl+B**, release it, then press the key below. You can also search
for the action in **Ctrl+K**. **F1** lists the shortcuts.

| Key after Ctrl+B | Palette action | Effect |
| --- | --- | --- |
| **a** | New SQL buffer | Start an empty draft |
| **o** | Open SQL file | Enter a path and press **Enter** |
| **e** | Switch SQL buffer | Filter by name or path, then press **Enter** |
| **[** / **]** | | Move to the previous or next buffer |
| **f** | Save SQL file | Save the current buffer. **Ctrl+S** also works in the SQL pane |
| **Shift+S** | Save SQL file as | Choose a new destination |
| **d** | Close SQL buffer | Close only this buffer. Closing the last one leaves a blank draft |

The SQL header shows the buffer number, filename or draft name, and target.
An asterisk means the text has changed since opening or saving. The switcher
marks the current buffer with `>`. **Ctrl+B** then **n** or **p** still
changes connection tabs.

## Try it in the demo

1. Run `lazydb --demo`. Press **Ctrl+B** then **a** and type
   `SELECT name, city FROM customers ORDER BY name;`.
2. Press **Ctrl+S**, enter a new path such as `cities.sql` and press **Enter**.
   Press **F5** to run the query.
3. Press **Ctrl+B** then **[** to see the original revenue query and its
   results. Switch back with **Ctrl+B** then **]**. Edit the query and
   look for the asterisk.
4. Try closing the changed buffer with **Ctrl+B** then **d**. **Esc** keeps
   your edits. **Ctrl+Y** discards them. Reopen the saved version with
   **Ctrl+B** then **o**. Opening a file never executes SQL.

## Execution and cancellation

**F5** runs the current draft. **F6** runs the selection or statement under
the caret. You can switch buffers or tabs as rows arrive. The submitted SQL,
partial rows, final result and any error stay with the original buffer.
The switcher marks running queries and pending reviews. If you switch before
a production or template prompt appears, return to that buffer to review it.

**Ctrl+X** cancels SQL in the selected buffer. Finish or cancel its query
before closing the buffer. Finish or cancel all queries on the tab before
[F12 reconnect](reconnect.md). Reconnecting keeps all drafts and file
paths and clears their old results. Closing a tab with **Ctrl+B** then
**x** and **y** closes all its buffers. Cancellation cannot guarantee that
a write was rolled back.

## Files and privacy

- Enter a literal absolute path or a path relative to the launch directory.
  Use regular UTF-8 files up to 1 MiB and 10,000 lines with spaces for
  indentation. The editor refuses symlinks and text it cannot preserve,
  including tabs. CRLF is displayed as LF and restored on save. Mixed
  line endings become CRLF.
- Opening the same path again in this tab selects its existing buffer,
  including unsaved changes. To reload from disk, close the buffer and
  open the file again.
- Save As asks before replacing an existing file. Save checks whether the
  file changed or disappeared. Review the destination, then press **Ctrl+Y**
  to replace or recreate it, or **Esc** to keep your edits in memory.
  A further change during review requires fresh confirmation. Saves use a
  temporary file in the same directory and publish a private file (mode
  `0600` on Unix). Avoid simultaneous writes from other programs during
  the final replacement.
- **Ctrl+G** sends the active draft to the [external editor](external-editor.md)
  as a temporary copy. Saving there updates the buffer. Use **Ctrl+S** in
  lazydb to write the associated file.
- Drafts stay in memory by default. **Ctrl+R** asks before clearing unsaved
  text. **q** outside the editor or **Ctrl+C** asks before quitting with
  unsaved buffers in any tab. Optional [session drafts](sessions.md) save
  just the active text per tab, without file paths. [SQL history](history.md)
  has its own opt-in and stores submitted SQL.
