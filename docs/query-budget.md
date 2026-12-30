# Fit a read-only query into a response budget

Use a positive `--budget` for a JSON preview of complete rows. Try the same
query twice on the in-memory demo.

```sh
sql='SELECT id FROM orders ORDER BY id'
printf '%s\n' "$sql" | lazydb --demo query --json --limit 20 --budget 150
printf '%s\n' "$sql" | lazydb --demo query --json --limit 20 --budget 250
```

The first response fits four rows in 149 bytes, including the newline.
The second fits all seven in 172 bytes. To measure the bytes yourself,
pipe each command directly to `wc -c`. Shell command substitution strips
the final newline.

For the [MCP](mcp.md) `query` tool, pass the same options as JSON.

```json
{"sql":"SELECT id FROM orders ORDER BY id","limit":20,"budget":150}
```

## Which rows fit

Lazydb keeps the longest prefix of the rows in database order that fits.
Use a deterministic `ORDER BY` to control which rows come first. Match
values to `columns` by position, even when labels repeat. SQL NULL stays
JSON `null`. Empty strings and the text `"NULL"` stay strings.

`row_count` counts only the returned rows. A budget adds `limited_by`
to explain `truncated`.

| `limited_by` | Meaning |
| --- | --- |
| `none` | `truncated=false`. The whole query result fit, including an exact fit. |
| `rows` | Another row existed beyond the effective row limit. All rows within that limit fit. |
| `budget` | The next complete row would exceed the requested estimate. |
| `bytes` | An MCP byte cap was tighter than or equal to the requested budget and prevented the next row from fitting. |

If both the row cap and the response size cut the result, the size limit
is reported because it stopped the output earlier. Treat every
`truncated=true` result as partial. **Zero rows with truncation means even
the first row was too large.** Lazydb never splits cells, skips a large row
to include a later one, or requests more rows automatically. If the column
names and required metadata alone cannot fit, the command fails with no
result. Check stderr on the CLI or the MCP tool error.

Try a single oversized row, then request just its length.

```sh
printf '%s\n' "SELECT printf('%500s', 'x') AS note" | lazydb --demo query --json --budget 200
printf '%s\n' "SELECT length(printf('%500s', 'x')) AS n" | lazydb --demo query --json --budget 200
```

For a narrower result, select fewer columns, use shorter aliases, filter
with `WHERE` or aggregate in SQL. Each new query reads fresh data.
`--budget` implies JSON and excludes CSV, table output and
[paging](query-paging.md). It never returns `next_page_token`. Omit the
budget to use `--page` or `--page-token` (`page` or `page_token` in MCP).

## Bytes, estimates and limits

- Like [schema context](context-budget.md), `estimated_tokens` conservatively
  counts one token per UTF-8 byte. The serialized byte count is exact.
  Actual token counts depend on the model. The measurement includes labels,
  escapes, punctuation and all metadata, including the estimate itself.
  CLI counts the final newline. MCP counts compact `structuredContent`
  once, without a newline. Allow extra room for protocol framing, duplicate
  text, instructions and other client context.
- `budget` reports the effective ceiling. On the CLI this is the supplied
  value. MCP uses the smallest of the requested value, 1 MiB, the selected
  connection's [policy](mcp-policy.md#set-an-expiry-and-execution-limits)
  or grant byte ceiling and any remaining [task allowance](mcp-grant-budgets.md).
  Successful previews spend the actual structured bytes and returned rows.
- The row limit still applies independently. CLI defaults to 200 and accepts
  1 through 10,000. MCP defaults to 20 and accepts 1 through 200. Policies
  and grants can reduce these bounds. These response limits do not bound
  database work or memory needed to read the query. SQL filters and SQL
  limits define the result itself.
- Omit the budget for the original JSON shape and behavior. In particular,
  an oversized unbudgeted MCP response still fails as a whole.
