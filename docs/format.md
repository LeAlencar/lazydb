# Review SQL formatting

In the SQL editor, put the cursor in a statement or select one complete
statement with **Shift+Arrow**. Press **F10** or choose **Format SQL** from
**Ctrl+K**. If you're browsing results, press **Esc** to return to the editor
first.

The dialog shows **Before** and **After** for just that statement. Scroll
with **↑** and **↓**, **PgUp** and **PgDn**, or **Home** and **End**. Long
lines wrap to fit the dialog. These visual wraps never enter the draft.

- **Esc** cancels and returns to the original cursor and selection.
- **Enter** applies the proposed spacing in this buffer. A selected statement
  stays selected. Other statements, comments around the statement and the
  rest of the file stay in place.
- **Ctrl+Z** in the editor restores the original text, cursor and selection.
  You can undo the latest format in each buffer until you edit or replace
  its text.

Formatting works locally using the current tab's dialect. It never executes
SQL, saves a file, changes results or adds to query history. Execution keys
are inactive during review. See [SQL buffers](sql-buffers.md) for saving.

## Try it

Run `lazydb --demo` and press **Ctrl+B**, then **a** to open an empty buffer.
Paste both statements and press **F10** with the cursor in the second one.

```sql
select  'leave me alone;';
with totals as (select customer_id,count(*) as n from orders group by customer_id) select customer_id,rank() over (order by n desc) as r from totals;
```

The **After** section shows the proposed replacement.

```sql
with totals as (
  select customer_id, count(*) as n
  from orders
  group by customer_id
)
select customer_id, rank() over (
  order by n desc
) as r
from totals;
```

Press **Enter** to apply, then **Ctrl+Z** to return to the draft. The extra
space and the quoted semicolon in the first statement survive both steps.

## Scope and limits

Use a complete `SELECT`, `INSERT`, `UPDATE` or `DELETE`, optionally with a
`WITH` prefix. Separate statements with semicolons. You can include or omit
the final semicolon in a selection. A partial selection or one that crosses
statements is refused.

The formatter indents CTEs, nested queries and window clauses. It changes
whitespace between tokens and keeps keyword case, operator adjacency,
comments, quoted names, literal contents and bind names intact. It recognizes
PostgreSQL and CockroachDB dollar quotes and escape strings, SQLite named
parameters, MySQL and MariaDB backticks and `#` comments, SQL Server brackets,
Oracle alternative quotes, simple ClickHouse binds such as `{id:UInt64}` and
DuckDB parameters such as `$name`.

The formatter checks statement structure and quoting without validating the
full database grammar. It declines ambiguous input such as procedural blocks,
custom delimiters, executable MySQL or MariaDB comments, ambiguous backslash
escapes, unclosed quotes and unmatched parentheses. Nesting is limited to
64 levels. When the source location is clear, the dialog gives the line and
column in the original draft, counting from one. Press **Esc** to keep editing.
