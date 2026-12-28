# Search database objects

## From the terminal browser

Press **Ctrl+K** and type `#city` in the demo. Press **Enter** to focus the `city` column of `main.customers`. Try `#orders_customer` to jump directly to the index. The palette waits for a pause before requesting metadata, shows up to 100 matches and cancels outstanding work when the term changes or you press **Esc**.

Use `@` instead of `#` to search [saved SQL](history.md) for the current connection when history is enabled. Selecting a query loads its text in the editor for review.

## Global search

Press **Ctrl+B**, release it and press **/** in a workspace. You can also
choose **Global search** in **Ctrl+K**. Type a name or several words from
the name and its source. Matching ignores case and recognizes equivalent
Unicode spellings. Exact names rank first. Each result keeps the original
spelling and a text badge such as `[column]`. On small screens the source
appears below each name.

Try this in `lazydb --demo` after the initial table appears.

1. Press **Ctrl+B** then **/** and type `column:customer_id`. Press
   **Ctrl+L** to load column metadata from the active catalog. Compare
   `main.customers` and `main.orders` in the source labels.
2. Press **Ctrl+U** and type `column:customers city`. Press **Enter** to
   focus that column. **Backspace** in the table returns to your previous
   location.
3. Start a new SQL buffer with **Ctrl+B** then **a**. Reopen global search,
   type `buffer:Draft 1` and press **Enter** to resume the original draft.

**Tab** and **Shift+Tab** cycle through types while keeping the search text.
Use **Up/Down**, **Page Up/Down** or **Home/End** to move. **Ctrl+U** clears
the search. **Esc** cancels it and returns to the original pane.

| Filter | Scope and effect of Enter |
| --- | --- |
| `profile:` | Highlight a saved name in Connections. Review it there and press **Enter** again to connect. |
| `client:` | Browse the [client workspace](clients.md) without switching connections. |
| `table:`, `view:`, `column:` | Open the object on the active tab. Use the schema or owning table to narrow a match. |
| `query:` | Review a named [bookmark](bookmarks.md) for this profile or insert a snippet at the caret. A query owned by a different client opens that client's browser. |
| `buffer:` | Switch to the indicated tab and buffer by draft name or filename. The tab and buffer numbers distinguish equal filenames. |
| `report:` | Open the [saved report form](browser-reports.md) for a template in `reports/`. A client label opens an offline description. |

For example, with the [two sample clients](clients.md#try-two-synthetic-clients),
compare `query:Orders` with `query:North Orders`. Client labels also match
the underlying snippet or report name. The usual production reviews,
required report masks and draft replacement prompts still apply.

Opening search lists local report filenames and reads bookmark names and
folders for the active profile or demo. Typing filters names from memory.
Search excludes SQL text, history, row values, full buffer paths and
credentials. It never calls a secret provider or searches other tabs'
database catalogs.

Search shows up to 100 matches. A **+** after the count means more matched.
Tables and views come from Explorer. Initially only cached column names are
available. **Ctrl+L** with no type filter or with `column:` checks the first
100 tables and views in Explorer order, with a 15-second deadline. Other
cached columns still participate. A partial result can omit columns. Open
a specific table to cache its columns. Editing the term or closing search
cancels pending work. Reopen search to pick up new local files.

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
