# SQL completion and snippets

Press **F2** or **Ctrl+Space** in the SQL editor. You can also open **Ctrl+K** and choose **Complete SQL**. Suggestions temporarily appear in the results pane. The previous result returns when you insert or dismiss a suggestion.

Use **↑** and **↓** to select a suggestion, **PgUp** and **PgDn** to move a page, and **Tab**, **Enter** or a click to insert. **Esc** dismisses the list. Typing closes it and continues editing. While the list is open, **F5** and **Ctrl+Enter** dismiss it without running SQL.

## Try the demo

Run `lazydb --demo`, press **:** to focus the editor and **Ctrl+R** to clear its draft. Type the following incomplete query and press **F2**.

```sql
SELECT o.id
FROM orders o
JOIN cu
```

The first suggestion includes the predicate from the foreign key. Accept it with **Enter**.

```sql
SELECT o.id
FROM orders o
JOIN "main"."customers" ON o."customer_id" = "customers"."customer_id"
```

For an existing join with aliases, place the caret after the space following `ON`. The editor can suggest the paired columns in either direction. In a query such as `SELECT o.to FROM orders o`, place the caret immediately after `to` to complete the column `total`.

Each request uses the active tab's catalog and reads metadata for up to eight referenced tables. The lookup has a five-second timeout. Narrow the prefix to refine a list of up to 256 suggestions. Complex scopes such as nested subqueries, CTEs and dialect-specific syntax may need manual completion. Review the inserted text before running the query.

## Snippets

Add a `snippets` object to your configuration file. Use `lazydb config path` to find the file and `lazydb config check` to validate it.

```json
{
  "snippets": {
    "Customer lookup": "SELECT name, city\nFROM customers",
    "Paid orders": "WHERE status = 'paid'"
  }
}
```

Restart lazydb, press **Ctrl+K**, search for the snippet name and press **Enter**. The text is inserted at the caret, preserving the surrounding draft. **Esc** cancels the selection.
