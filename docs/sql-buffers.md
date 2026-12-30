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

## View two buffers

Press **Ctrl+B** then **v** to keep the current buffer on the left. Choose
another buffer and press **Enter** to focus it on the right. If the tab
has only one buffer, the right pane starts with an empty draft. The headers
show **SQL L** and **SQL R** with each buffer's name. The arrow beside
**SQL** or **Results** marks where keyboard input goes.

| Key after Ctrl+B | Palette action | Effect |
| --- | --- | --- |
| **v** | Split SQL buffers / Collapse SQL split / Restore SQL split | Show both, show only the active pane or return to both |
| **Tab** | Switch SQL pane | Focus the other buffer, even when only one fits |
| **<** / **>** | Move SQL divider left / right | Move the divider four columns |
| **r** | Reset splits | Center the SQL divider and reset the explorer and SQL area sizes |
| **q** | Close SQL pane | Leave the other pane open. Keep both buffers and any running queries |

**Tab** and **Shift+Tab** without a prefix move through all visible panels.
Click a header to focus its pane, click SQL to place the caret or click a
result cell to select it. The wheel scrolls results under the pointer while
keyboard focus stays put. Drag the divider between the SQL panes to resize.
In the demo, press **f** on a city result to filter orders while split.

Each pane needs 32 columns, plus one column between them. With less than
65 columns available for SQL, only the active buffer appears. Press
**Ctrl+F** in SQL to use the full terminal. Widening the area brings both
panes back at the previous ratio. A split you collapsed yourself stays
collapsed until you restore it.

**Ctrl+B** then **e** selects a buffer for the active pane. Choosing the
other visible buffer moves focus to it. Opening a file or a new buffer
also uses the active pane. Closing a buffer with **Ctrl+B** then **d**
ends the split and focuses its partner after the usual checks.

The split belongs to this connection tab for the current session. Moving
focus, resizing and switching tabs never run SQL. **F5**, **F6**, **Ctrl+X**
and production confirmations apply only to the selected buffer. **F11**
still [compares retained results](compare-results.md) within that buffer.

## Focus on the editor or results

In SQL, press **Ctrl+K**, type `focus` and press **Enter**. Focus mode shows
the current editor or result grid. It hides the explorer, inspector, table
and second SQL pane. **Ctrl+O** switches between editing and browsing loaded
rows. Check the tab, target and draft name before running SQL. **PROD**
still requires review. While rows arrive, look for `partial` and use
**Ctrl+X** to cancel. A final `truncated` result omits rows.

Press **Esc** or choose **Exit focus mode** in the palette to restore the
layout, including a previously expanded SQL area. Dismiss a completion menu,
additional cursors or a field search first. Your caret, selections and
scroll position stay with the buffer. Moving to another panel or buffer
leaves focus mode. Switching connection tabs keeps each tab's mode in memory.
**Ctrl+F** still toggles expansion of the whole SQL area, including both panes
when they fit. None of these layout changes submits the draft.

Try `NO_COLOR=1 LAZYDB_REDUCE_MOTION=1 lazydb --demo` at 100 columns or more.
After the demo loads, press **:** and enter focus mode. Press **Ctrl+O**,
move to another city and column, shrink to 32×12, widen the terminal and
press **Esc**. Check that the same cell stays selected. For examples with
a synthetic production guard and truncated rows, see the plain
[editor](../internal/tui/testdata/layout/32x12-focus-editor.golden) and
[results](../internal/tui/testdata/layout/32x12-focus-results.golden) frames.

## Try it in the demo

To try a split, start `lazydb --demo` in a terminal at least 100 columns
wide. Press **Ctrl+B** then **v** and enter
`SELECT name, city FROM customers ORDER BY name;` on the right.
Press **F5**, then **Ctrl+O** to browse. Use **Ctrl+B** then **Tab** to
switch to the revenue query on the left and back. Resize with **Ctrl+B**
then **<**. Press **Ctrl+B** then **v** twice to collapse and restore.

To try the file commands in a fresh demo, follow these steps.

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
