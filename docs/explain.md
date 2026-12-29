# Inspect a query plan

Use `lazydb explain` to see how SQLite looks up each customer's orders.

```sh
lazydb --demo explain --format table <<'SQL'
SELECT c.name,
       (SELECT sum(total) FROM orders o
        WHERE o.customer_id = c.customer_id) AS total
FROM customers c;
SQL
```

Pass the query on stdin, as one quoted argument or with `--file PATH`
(`-f PATH`). Use `-f -` to select stdin explicitly.

```sh
lazydb --demo explain 'SELECT id FROM orders WHERE customer_id = 1' --json
lazydb --demo explain --file lookup.sql --json  # if you saved the query above
```

The terminal shows the tree. Redirected output defaults to JSON. Use
`--format table` or `--json` to choose explicitly. The JSON object contains
`driver`, `plan` and `truncated`. Check `truncated` before using the plan.

- **SQLite** returns an ordered array of root operators. Each has `id`,
  `parent`, `detail` and, for branches, an ordered `children` array.
- **PostgreSQL** returns its native JSON array in `plan`. Start at
  `plan[0].Plan`, read `Node Type`, `Startup Cost`, `Total Cost` and
  `Plan Rows`, then follow each operator's `Plans` array if present.

Plan details can include filter values. Review them before sharing.

## Navigate the plan in the SQL editor

Run `lazydb --demo`, press **:** to focus SQL and **Ctrl+R** to clear the
sample draft. Paste the `SELECT` above and press **F4**. You can also search
for **Explain query plan** in **Ctrl+K**. Press **↓** to select the correlated
subquery and **Space** to fold it. Press **n** to reveal the index search
inside it, then **Enter** to read the full `orders_customer` lookup.

| Key | Action |
| --- | --- |
| **↑/↓** or **k/j** | Select the previous or next visible operator. |
| **PgUp/PgDn**, **Home/End** or **g/G** | Move a page or jump to the first or last visible operator. |
| **←/→** or **h/l** | Fold or expand a branch. Left on a leaf or closed branch goes to its parent. Right on an open branch selects its first child. |
| **Space** | Toggle the selected branch. Folded descendants remain in the plan. |
| **n/N** | Jump to the next or previous highlighted estimate on PostgreSQL or scan/search on SQLite. Jumps wrap and open the path to a hidden match. |
| **Enter** or **Tab** | Focus the operator details. Scroll with the same movement keys. Press **Esc** to return to the tree. |
| **Esc** | Cancel a pending request or close the tree and return to the same SQL draft and results. **q** closes either view. |

Details follow the selection beside the tree or below it on narrow screens.
The counter tracks visible operators. Operator numbers stay fixed when
branches fold. With icons disabled, `>` marks focus, `+` a folded branch
and `-` an open one.

## Reading the tree

- **SQLite and the demo** use [EXPLAIN QUERY PLAN](https://sqlite.org/eqp.html).
  Follow the branches under the correlated subquery. A `SCAN` visits the
  whole table or index. A `SEARCH` visits a subset and can show which index
  the planner chose, such as `orders_customer`. F4 keeps SQLite's detail
  text and shows no synthetic costs or row estimates.
- **PostgreSQL** uses [EXPLAIN](https://www.postgresql.org/docs/current/sql-explain.html).
  Indented arrows point to child operations. `cost=a..b` gives the estimated
  startup and total costs in planner units. `rows` estimates how many rows
  that operation will return. These figures are estimates, without timings.
  Total cost includes the expected work of children, so adding the costs
  down a branch would count work twice. In F4, `!` marks positive values at
  least half the largest total cost or row count, each compared separately
  across all loaded operators. A parent such as `Limit` can cost less than
  a child. A dash means the estimate was unavailable.

Lazydb reads up to 10,000 plan rows. A **Truncated** warning means operators
may be missing. Navigation covers only the returned rows. PostgreSQL
delivers its JSON plan in one row. An invalid tree or an incomplete
PostgreSQL document produces an error. MySQL, MariaDB, SQL Server and
Oracle are unsupported.

## Supported SQL

Start with one `SELECT` or `VALUES` query. You can use read-only `WITH`
clauses, comments and a final semicolon. Supply literal values for parameters.
The viewer rejects multiple statements, writes (including inside a CTE),
`SELECT INTO`, locking reads and user-supplied `EXPLAIN` commands.

Lazydb requests a plan through a read-only connection or transaction and
never adds `ANALYZE`. The database still parses and optimizes the SQL.
For example, PostgreSQL can [evaluate immutable functions with constant
arguments](https://www.postgresql.org/docs/current/xfunc-volatility.html)
while planning. Use trusted SQL and a restricted database account.
