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

Each request uses the active tab's catalog and reads metadata for up to eight referenced tables. The lookup has a five-second timeout. Narrow the prefix to refine a list of up to 256 suggestions. Completion never runs the draft. Review the inserted text before running the query.

## CTEs and nested queries

In the demo, put the caret after `sale.am` and press **F2**, then **Tab**.

```sql
WITH recent (buyer, amount) AS (
  SELECT customer_id, total FROM orders
)
SELECT sale.am
FROM (SELECT buyer, amount AS amount_paid FROM recent) sale
WHERE EXISTS (
  SELECT 1 FROM customers c WHERE c.customer_id = sale.buyer
)
```

The editor inserts `sale."amount_paid"`. Inside `EXISTS`, `c.` offers customer columns and `sale.` still offers `buyer` and `amount_paid`. Reusing `sale` as the alias for `customers` hides the outer `sale` inside that subquery.

- Completion reads both sides of the caret in the current statement, even while a closing parenthesis is missing. It skips strings and comments. Local sources appear in declaration order, followed by visible outer sources from nearest to farthest.
- After `FROM` or `JOIN`, visible non-recursive CTEs precede catalog names. A CTE body can use earlier CTEs. Schema-qualified names refer to catalog objects. Foreign-key predicates come first when available and use only catalog tables in the current query.
- An explicit CTE column list takes precedence. Otherwise, CTEs and aliased derived tables expose simple column references and expressions with `AS` aliases. Simple references and function calls also support aliases without `AS`. A single `*` from one source or a single `alias.*` forwards that source's columns. Projected aliases are also offered in the same query's `ORDER BY`.
- Duplicate names, unnamed expressions and ambiguous wildcards can leave columns out of the list. Complete recursive CTEs, set operations, lateral references and other unsupported syntax manually.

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
