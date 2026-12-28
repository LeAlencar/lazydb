# Schema context and JOIN paths

Both commands inspect catalog metadata on a single read-only connection. They never sample application rows or execute generated SQL. Use `--json` for scripts and agents. Output sent to a pipe defaults to JSON. Use `--format table` to keep terminal formatting.

## Inspect a schema

```sh
lazydb --demo context main --limit 2 --json
lazydb --demo context --format table
```

`context [schema]` uses the connection's default schema when omitted. The result includes the driver, schema and an ordered `tables` array. Each table or view has a schema, table name, columns and outgoing foreign keys. Columns include the data type, nullability and a `primary_key` flag when applicable. In the terminal, `PK` marks a primary key column and `?` marks a nullable type.

The default limit is 200 tables and views. Use `--limit` from 1 to 10,000 to control how many objects receive detailed lookups. Compare `total_tables` with the array length and check `truncated` before assuming an object is absent. The first example returns customers and orders with `truncated` set to true. A foreign key can point to a table outside the snapshot. Run `describe SCHEMA TABLE` for a specific object, including its indexes and default expressions.

## Explore nearby tables

```sh
lazydb --demo context main --table customers --json
lazydb --demo context --table orders --depth 0 --format table
lazydb --demo context --table customers --depth 2 --limit 1 --json
```

`--table` takes the exact table or view name, including any dots. Supply the schema separately. The first example returns `customers` and its referencing table `orders`. The second returns only `orders`, including its outgoing key to `customers`.

`--depth` requires `--table` and accepts 0 through 3, defaulting to 1. Each hop follows declared foreign keys in both directions within the selected schema. The root comes first, followed by progressively more distant tables. Cycles and multiple keys to the same table never duplicate a table. Each table retains its own outgoing keys in constraint order.

The result records the root and requested depth in `scope`. Check these fields before inferring that a relationship is absent.

- `total_tables` counts the visible tables discovered in this neighborhood, including the root.
- `truncated` means more tables were found than `--limit` permits. Only returned tables receive detailed lookups.
- `partial` appears when a relationship points outside the visible schema or the table limit stops expansion before the requested depth. In this case `total_tables` is a lower bound. The last example returns only `customers` and sets both flags. Increase `--limit` or start at the omitted table to investigate further.

## Refresh an existing snapshot

Use `context --snapshot NEW` to save a private baseline, then repeat the
selection with `--since FILE` for a JSON delta. See [incremental schema
context](context-incremental.md) for MCP handles, completeness and reset.

## Fit a context budget

Use `lazydb --demo context --table orders --budget 1200 --json` for compact
JSON or choose `--format markdown`. See [context budgets](context-budget.md)
for ranking, omission counts and optional local annotations.
Use [glossary search](glossary.md) to find approved columns by business
term or metric without reading rows.

## Follow declared relationships

```sh
lazydb --demo join orders customers
lazydb --demo join main customers orders --json
```

`join FROM TO` accepts a table name or `schema.table` for each endpoint. `join SCHEMA FROM TO` treats both table names literally, including embedded dots. Preserve the spelling and case returned by the catalog.

For the first example, the only shortest path has this SQL template.

```sql
SELECT t0.*
FROM "main"."orders" t0
JOIN "main"."customers" t1
   ON t0."customer_id" = t1."customer_id"
```

The command checks direct references in both directions first. For indirect paths it reads foreign keys for visible tables in the schema. If the endpoints are in different schemas, it searches across visible user schemas. Large catalogs may require a longer `--timeout`. A self join requires a declared self-reference.

Each entry in `paths` contains ordered `steps` and a quoted `sql` template for the connected engine. Pair each step's `columns` on `from` with `target_columns` on `to` by index. The second example traverses from customers to orders, so `reverse` is true and the constraint belongs to orders.

When `ambiguous` is true, inspect the keys and choose the relationship that fits the question. Up to eight shortest paths are returned, with `truncated` set if more exist. An inaccessible endpoint and a missing relationship produce distinct errors on stderr. Inspect templates before use, choose the required columns and bound any subsequent query with `--limit`.
