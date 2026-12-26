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

## Statement boundaries

Separate statements with semicolons. A caret on a semicolon or immediately after it before whitespace belongs to the statement that ends there. The editor preserves a typed terminator and trims surrounding whitespace. It skips semicolons inside strings, quoted identifiers and comments according to the active driver. Supported forms include PostgreSQL dollar quotes, SQL Server brackets, MySQL and MariaDB backticks, SQLite identifiers and Oracle alternative quotes.

The editor asks for clarification on blank lines between statements, unclosed quotes and common procedural blocks. For stored procedures, scripts with custom delimiters or sessions with nondefault escape rules, explicitly select one complete statement accepted by the database driver. Client commands such as `GO` and `DELIMITER` need to stay outside that selection.
