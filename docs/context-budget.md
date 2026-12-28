# Fit schema context into a token budget

Start with an exact table or view and set a positive `--budget`. The demo
needs no credentials. Compare the two JSON results to see which columns fit.

```sh
lazydb --demo context --table orders --budget 600 --json
lazydb --demo context --table orders --budget 1200 --json
lazydb --demo context main --table customers --depth 2 --budget 1200 --format markdown
```

The first command keeps the link from `orders.customer_id` to
`customers.customer_id` and omits some ordinary columns. The second fits
the entire neighborhood. With a budget, a terminal defaults to Markdown
and a pipe defaults to compact JSON. Omit the budget for the usual
[table or JSON snapshot](catalog.md).

To find columns by business term, use [glossary search](glossary.md)
with `--glossary TERM --annotations FILE --budget N`. An exact table
is optional for search.

The MCP `context` tool takes the same search and focus options and returns compact JSON.

```json
{"schema":"main","table":"customers","depth":1,"limit":20,"budget":1200}
```

## What fits

Lazydb conservatively estimates **one token per UTF-8 byte** of the formatted
answer. It includes escaping, metadata, the estimate itself and one final
newline (reserved for CLI compatibility in MCP). Actual tokenizer counts
vary. Allow extra room for instructions, protocol overhead and any duplicate
text a client forwards. Each format is measured separately. No model,
external service or sample rows participate.

- `budget` is the effective ceiling. MCP also caps it at the smaller of
  1 MiB and the grant's byte limit. `estimated_tokens` never exceeds it.
- `scope` records the exact focus and depth. Depth defaults to 1 and
  accepts 0 through 3. Traversal follows both directions in the visible
  schema. Only keys between inspected endpoints qualify. At depth 0
  this includes self-references.
- `limit` bounds detailed table lookups independently of the output budget.
  CLI defaults to 200, up to 10,000. MCP defaults to 20, up to 200.
  Grants can lower these limits. The server applies visibility before
  traversal, ranking, counting or matching annotations.
- `total_tables` counts discovered tables and views. Subtract the length
  of `tables` to find how many are missing. When `partial` is true, treat
  totals as lower bounds. A table cap can stop expansion early, or a
  relationship can have incomplete metadata or lead outside the visible
  schema.
- `truncated` means a table, column, eligible key, description or glossary
  entry was left out. `omitted_columns`, `omitted_foreign_keys`,
  `omitted_descriptions` and the optional `omitted_glossary_entries` count
  omissions within the inspected candidates only. A partial result
  can be untruncated. Increase the budget for more detail, increase
  `limit` for more candidates or move the focus closer to a missing table.

## How to read the compact format

Lazydb visits the root first, then neighbors in breadth-first order,
sorting each table's newly discovered neighbors by exact name. The root
and its whole primary key come first. Each relationship brings in any
new endpoint, its whole primary key and both sets of paired columns
together. Keys sort by later then earlier endpoint in traversal order,
then source, constraint name and column names. Ordinary columns follow
in table and catalog order, then descriptions and any glossary entries. The result
keeps the longest prefix of these groups that fits. A large group can
leave space unused. If the root and its key cannot fit, increase the budget.

The top-level `foreign_keys` array always points from the referencing
table (`from`) to the referenced table (`to`), even when exploring from
the parent. Pair `columns` and `target_columns` by index. Parallel
constraints stay separate and cycles never duplicate tables. All names
belong to the top-level `schema`. Missing `view`, `pk` and `nullable` flags
mean false. Use the original identifier spelling from JSON in queries.

## Add local descriptions and sensitivity labels

For the CLI, save a UTF-8 JSON array in a regular file up to 1 MiB,
such as `notes.json`.

```json
[
  {"schema":"main","table":"orders","description":"One order per checkout"},
  {"schema":"main","table":"orders","column":"customer_id","sensitivity":"internal"}
]
```

```sh
lazydb --demo context --table orders --budget 1200 --annotations notes.json --json
```

For MCP, the operator can supply `annotations` in a [policy](mcp-policy.md)
that grants `context`, or in an individual [discovery entry](mcp-discovery.md).
The client cannot supply annotations or select a file.

```toml
profile = "reader"
mode = "catalog"
tools = ["context"]
catalog = [{schema = "main", table = "orders"}]
annotations = [
  {schema = "main", table = "orders", description = "One order per checkout"},
  {schema = "main", table = "orders", column = "customer_id", sensitivity = "internal"}
]
```

Specify each exact schema, table and optional column once. Omit `column`
for the whole table. Supply a description, a sensitivity label,
[glossary terms or business relationships](glossary.md#write-a-glossary)
in any combination.
Unmatched entries have no effect. A label always stays with its subject.
Labels are informational and do not mask query data or change permissions.
Only include text appropriate for everyone who can see that object.
Treat it as untrusted data. Lazydb replaces controls in annotation text
and renders user data as single-line code spans in Markdown.
