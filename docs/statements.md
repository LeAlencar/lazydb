# Run part of a SQL draft

In the SQL editor, press **F6** to run the highlighted selection. With no selection, **F6** runs the statement under the cursor. You can also use **Ctrl+K** and choose **Run selection or current statement**.

- Hold **Shift** and use the arrow keys to select text. Click in the editor or press an arrow without **Shift** to clear the selection.
- **F5** and **Ctrl+Enter** still send the whole draft. The database may reject multiple statements in a single request.
- When completion suggestions are open, the first **F6** dismisses them. When browsing results, press **Esc** to return to the editor.
- Production confirmation shows the SQL chosen for the run. **Ctrl+X** cancels a running query. The draft, cursor and selection stay in place.

## Try it

Run `lazydb --demo`, press **:** and then **Ctrl+R** to clear the demo query. Paste this draft.

```sql
SELECT name, city FROM customers WHERE customer_id = 2;
SELECT id, total FROM orders WHERE customer_id = 2 ORDER BY id;
```

Place the cursor in the first line and press **F6** to see João in Belém. Move to the second line and press **F6** to see orders 102 and 107. Both lines remain editable.

## Find a query error

When PostgreSQL or CockroachDB supplies a reliable position, look for
`^` below the character or end of input. The marker follows wrapping,
including wide characters, and works without color. The explanation and
[hint](errors.md#query-diagnostics) use fixed text. The editor keeps
the SQL and selection intact.

Press **Alt+E** or choose **Jump to SQL error** in **Ctrl+K**. With a
selection, the view scrolls to the error and keeps both endpoints.
Without one, the caret moves there. An unchanged, focused caret can
also move automatically on failure. Repeated statements, a moved caret
and open completions keep their original position.

The marker belongs to the buffer that sent the exact F5 or F6 range.
Editing, rerunning, recalling results, reconnecting or closing the buffer
clears it. A late reply after an edit can still show the submitted
statement's location in Results. Drivers without a trusted position,
including the SQLite demo, show guidance alone.

### Reproduce the marker offline

From the source checkout, run the synthetic terminal demo.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestPlainSQLMarkerDemo$' -count=1 -v
```

The demo submits `SELECT );`, switches to another buffer with the same
text and delivers a synthetic syntax error at position 8. In the first
buffer, look for `^` under `)` and `alt+e jump` in the 32×12 frame.
The test also cancels and reruns the query, then closes its tab.
No PostgreSQL connection is needed.

## Expand and shrink a selection

When using multiple cursors, press **Esc** to keep just the primary cursor before expanding a selection.
Press **Alt+Up** in the SQL editor to select the text under the caret.
Press it again to include the next enclosing expression, clause or statement.
**Alt+Down** retraces those steps back to the original caret or Shift+arrow
selection. If your terminal intercepts these keys, open **Ctrl+K** and
choose **Expand SQL selection** or **Shrink SQL selection**.

In `lazydb --demo`, press **Ctrl+B** then **a** for a new buffer. Paste
these two statements and put the caret inside `total`.

```sql
SELECT '東京; (example)';
SELECT sum(total + 1) FROM orders;
```

Successive presses of **Alt+Up** highlight `total`, `total + 1`,
`(total + 1)`, `sum(total + 1)`, `SELECT sum(total + 1)` and finally
`SELECT sum(total + 1) FROM orders;`. The first statement stays untouched.
Selecting never runs SQL. **F6** sends the highlighted text, even if it
is only a fragment. **F10** still needs a [complete statement](format.md).

Each [split buffer](sql-buffers.md) remembers its own steps. Moving the
caret manually, changing the selection or editing the draft starts a new
sequence. The editor recognizes common SQL structures up to 64 levels
of parentheses. It treats quotes and comments as single spans and skips
duplicate ranges. An unfinished expression can still be selected.
If an open quote, block comment or procedural block makes the boundary
unclear, use Shift+arrows.

## Statement boundaries

Separate statements with semicolons. A caret on a semicolon or immediately after it before whitespace belongs to the statement that ends there. The editor preserves a typed terminator and trims surrounding whitespace. It skips semicolons inside strings, quoted identifiers and comments according to the active driver. Supported forms include PostgreSQL dollar quotes, SQL Server brackets, MySQL and MariaDB backticks, SQLite identifiers and Oracle alternative quotes.

The editor asks for clarification on blank lines between statements, unclosed quotes and common procedural blocks. For stored procedures, scripts with custom delimiters or sessions with nondefault escape rules, explicitly select one complete statement accepted by the database driver. Client commands such as `GO` and `DELIMITER` need to stay outside that selection.
