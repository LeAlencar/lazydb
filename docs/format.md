# Format SQL

Press **F10** in the SQL editor or choose **Format SQL** from **Ctrl+K**. The preview uses the current tab's database dialect. It works locally and leaves your draft, results and query history in place.

- Scroll with **↑** and **↓**, **PgUp** and **PgDn**, or **Home** and **End**.
- Press **Esc** to cancel or **Enter** to apply the preview to the whole draft. Both return to the editor. Execution keys are inactive in the preview.
- Press **Ctrl+Z** to undo the last format and restore the original cursor position. Editing or replacing the draft clears this undo in that tab.

## Try it

Run `lazydb --demo`, press **:** to focus SQL and **Ctrl+R** to clear the demo draft. Paste this query and press **F10**.

```sql
select  city,count(*) as orders from orders join customers using (customer_id) group by city order by orders desc;
```

The SQLite preview shows the proposed line breaks and spacing.

```sql
select city, count(*) as orders
from orders
join customers using (customer_id)
group by city
order by orders desc;
```

Press **Enter** to apply. Use **F5** separately if you want to run the query. The usual production confirmation still applies.

## Scope

Format one complete `SELECT`, `INSERT`, `UPDATE` or `DELETE` draft, optionally with a `WITH` prefix and a trailing semicolon. Clear any selection first. If you're browsing results, press **Esc** to return to the editor.

Formatting puts common top-level clauses on separate lines, normalizes horizontal spacing and adds spaces after list commas. It preserves keyword case, operator adjacency, existing line breaks within the statement, comments, quoted names, literals and bind markers. Examples include PostgreSQL dollar quotes and `E'…'`, SQLite named parameters, MySQL and MariaDB backticks and `#` comments, SQL Server brackets and Oracle alternative quotes.

The formatter checks token boundaries and statement structure. It doesn't validate the full database grammar. Batches, procedural blocks, custom delimiters, executable MySQL or MariaDB comments, unclosed quotes, unbalanced parentheses and ambiguous backslash-escaped quotes are outside its scope. When it cannot safely prepare a replacement, the original draft stays editable.
