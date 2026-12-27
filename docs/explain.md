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

In the SQL editor, press **F4** or search for **plan** in **Ctrl+K**.
Use **↑** and **↓** to scroll, **PgUp** and **PgDn** to move a page, or
**g** and **G** to jump to the first and last lines. Press **Esc** to
cancel planning or return to the same SQL draft and results.

## Reading the tree

- **SQLite and the demo** use [EXPLAIN QUERY PLAN](https://sqlite.org/eqp.html).
  Follow the branches under the correlated subquery. A `SCAN` visits the
  whole table or index. A `SEARCH` visits a subset and can show which index
  the planner chose, such as `orders_customer`.
- **PostgreSQL** uses [EXPLAIN](https://www.postgresql.org/docs/current/sql-explain.html).
  Indented arrows point to child operations. `cost=a..b` gives the estimated
  startup and total costs in planner units. `rows` estimates how many rows
  that operation will return. These figures are estimates, without timings.

Lazydb reads up to 10,000 plan rows and marks longer plans as truncated.
PostgreSQL delivers its JSON plan in one row. MySQL, MariaDB, SQL Server
and Oracle are unsupported.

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
