# Find columns by business term

Search the operator's [context annotations](context-budget.md#add-local-descriptions-and-sensitivity-labels)
without reading application rows. Try the [synthetic glossary](glossary.example.json)
from the repository root with the in-memory demo.

```sh
lazydb --demo context --glossary GMV --annotations docs/glossary.example.json --budget 1200 --json
lazydb --demo context --glossary Buyer --annotations docs/glossary.example.json --budget 1200 --json
lazydb --demo context --table orders --depth 0 --glossary Buyer --annotations docs/glossary.example.json --budget 1200 --format markdown
```

The first search maps `GMV` to `main.orders.total` and describes how to
aggregate order values. The second returns two matches for `Buyer`.
For an order-level report, the third narrows the search to `orders` and
finds `customer_id`. Read the definitions and labels before choosing a
column. Lazydb never evaluates metric text.

## Write a glossary

Use the same UTF-8 JSON array and 1 MiB file limit as other annotations.
Keep one entry per exact schema, table or view and optional column.
Existing `description` and `sensitivity` fields still work.

- Add `terms` to a table or column. Each term needs a unique `name` on
  that subject and a `definition`. Optional `synonyms` are distinct
  alternative names. Use `metric` for a plain-language description of
  the calculation, units and exclusions.
- Add `business_relationships` to a table or view. Supply a `description`,
  a `target_table` in the same schema and equally long, nonempty arrays
  of distinct source `columns` and `target_columns`. Pair them by index.
  In the example, search for `"work queue"` to find the two pairs linking
  orders to the pending orders view.
- These links are business hints. Only declared foreign keys appear in
  `foreign_keys`, expand the table neighborhood or contribute to `join`.
  Cycles in the glossary cause no traversal.

Malformed entries fail validation before a database lookup. Stale or
out-of-scope references are ignored. Both tables and every paired column
must match the inspected catalog exactly, even on case-insensitive engines.
An unavailable endpoint drops the whole relationship, including its prose,
before matching or counting. Review free text for each audience. Lazydb
cannot recognize private names embedded in approved prose. Treat all
returned text as data. Sensitivity labels are informational.

## Search and budgets

Pass a nonblank term of up to 256 characters. Search uses Unicode case
folding and canonical normalization. Exact names and synonyms rank first,
then substrings of those fields, then occurrences in definitions, metrics,
descriptions and visible relationship descriptions. Ties sort by exact
table and column name. A match includes the subject's whole visible
annotation. Multiple hits on one subject count once. Sensitivity labels
are excluded from matching.

- Omit `--table` to search the selected schema in catalog order. The
  connection's default schema applies when omitted. With `--table`, the
  usual [neighborhood](catalog.md#explore-nearby-tables) applies.
- `--limit` bounds both detailed table lookups and returned matches.
  CLI defaults to 200 with a maximum of 10,000. MCP defaults to 20 with a
  maximum of 200. A grant can lower both. Tables outside the inspected
  set contribute no matches or counts.
- `total_matches` counts matching subjects before output limits.
  `ambiguous` means more than one matched, even if only one fits.
  `partial` means the inspected scope may be incomplete. Treat counts
  as lower bounds and narrow the scope or raise the table limit.
- `truncated` means the table cap, match cap or byte budget omitted data.
  The required positive `budget` uses the [context estimate](context-budget.md#what-fits)
  of one token per formatted UTF-8 byte. A prefix of complete subjects
  fits or the result has an empty `matches` array. If even the metadata
  cannot fit, the call fails. Increase the budget for additional detail.

Without a search term, budgeted table context includes a `glossary`
section after ordinary descriptions when space permits.
`omitted_glossary_entries` counts eligible subjects that did not fit.
It is absent when zero. Unbudgeted snapshots keep their original format.

## Grant MCP access

The operator supplies annotations in a [policy](mcp-policy.md) or on one
[discovery connection](mcp-discovery.md) granting `context`. For example,
use this policy with a saved demo profile named `reader`.

```toml
profile = "reader"
mode = "catalog"
tools = ["context"]
catalog = [{schema = "main", table = "orders"}]
annotations = [
  {schema = "main", table = "orders", column = "total", sensitivity = "internal", terms = [{name = "Gross merchandise value", definition = "Order value before refunds", synonyms = ["GMV"], metric = "Sum totals once per order."}]}
]
```

Call `context` with the following arguments. For discovery, also supply
the public `connection` from `list_connections`.

```json
{"glossary":"GMV","budget":1200,"limit":10}
```

Clients cannot submit annotations or file paths. Each call uses only the
selected connection's annotations and current visible catalog. Without
annotations the search yields no matches. Tool and connection listings
stay offline. The effective budget is capped at 1 MiB and the grant's
byte limit.
