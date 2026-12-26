# Inspect a query plan

In the SQL editor, press **F4** or search for **plan** in **Ctrl+K**.
Use **↑** and **↓** to scroll, **PgUp** and **PgDn** to move a page, or
**g** and **G** to jump to the first and last lines. Press **Esc** to
cancel planning or return to the same SQL draft and results.

Try this query in the demo to see how SQLite looks up each customer's orders.

```sql
SELECT c.name,
       (SELECT sum(total) FROM orders o
        WHERE o.customer_id = c.customer_id) AS total
FROM customers c;
```

## Reading the tree

- **SQLite and the demo** use [EXPLAIN QUERY PLAN](https://sqlite.org/eqp.html).
  Follow the branches under the correlated subquery. A `SCAN` visits the
  whole table or index. A `SEARCH` visits a subset and can show which index
  the planner chose, such as `orders_customer`.
- **PostgreSQL** uses [EXPLAIN](https://www.postgresql.org/docs/current/sql-explain.html).
  Indented arrows point to child operations. `cost=a..b` gives the estimated
  startup and total costs in planner units. `rows` estimates how many rows
  that operation will return. These figures are estimates, without timings.

Lazydb marks the plan as truncated if it exceeds 10,000 lines. MySQL,
MariaDB, SQL Server and Oracle currently have no plan viewer.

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
