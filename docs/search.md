# Search database objects

## From the terminal browser

Press **Ctrl+K** and type `#city` in the demo. Press **Enter** to focus the `city` column of `main.customers`. Try `#orders_customer` to jump directly to the index. The palette waits for a pause before requesting metadata, shows up to 100 matches and cancels outstanding work when the term changes or you press **Esc**.

Use `@` instead of `#` to search [saved SQL](history.md) for the current connection when history is enabled. Selecting a query loads its text in the editor for review.

## Command line

Use `lazydb search [schema] TERM` to find tables, views, columns and indexes by name. Without a schema, search covers the same visible schemas as `lazydb tables`. Pass a schema to narrow the search.

```sh
lazydb --demo search customer_id --json
lazydb --demo search main ordcust --format table
lazydb --demo search orders --limit 1 --json
```

Matching ignores case and looks for characters in order. For example, `ordcust` finds the index `orders_customer`. Exact names rank ahead of fuzzy matches. Search reads catalog metadata on demand and never samples application rows.

The last command returns the highest-ranked match.

```json
{
  "matches": [
    {"kind": "table", "schema": "main", "table": "orders", "name": "orders"}
  ],
  "truncated": true,
  "partial": false
}
```

Each match preserves the catalog spelling. For a column or index, `table` identifies its owner. For a table or view, `table` and `name` are the same. Use `lazydb --demo describe main orders` to inspect the owner. An empty result has `"matches": []`.

Check both flags before concluding that an object is absent.

- `truncated` means more matches were found than returned. Raise `--limit` to see more. The default is 200 and the range is 1 to 10,000.
- `partial` means some column or index metadata was skipped. Search checks all listed table and view names, then looks up columns and indexes for the first 100 tables and views in catalog order. An unavailable lookup also sets this flag. Narrow the schema or use `describe SCHEMA TABLE` for a specific object. Increasing `--limit` leaves the lookup cap unchanged.

Piped output defaults to JSON. Use `--format table` for a readable grid with warnings when either flag is set. Cancellation, expiration of `--timeout` and failure to list tables stop the search with an error on stderr.
