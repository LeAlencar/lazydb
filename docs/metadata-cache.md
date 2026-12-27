# Catalog metadata in the browser

Run the built-in demo from a checkout.

```sh
go run ./cmd/lazydb --demo
```

1. Press **Ctrl+K**, type `#customer_id` and wait for matches. Press **Esc**, reopen **Ctrl+K** and try `#orders_customer`. Both searches can reuse the same table list, columns and indexes.
2. Press **Esc**, then **o** on an order to open its customer. Press **O** to see child relationships. Parent previews and table pages still query live rows.
3. Press **Esc**, then **r** in the table to reload the current page and its metadata. Use **Ctrl+K** → **Refresh catalog** (or **r** in Explorer) to reload schema and table names. This leaves the displayed rows in place.

Each live tab keeps up to 256 metadata entries and an estimated 8 MiB in memory. [SQL completion](autocomplete.md), [search](search.md) and [relationship navigation](relationships.md) share these entries. The least recently used entries are evicted first. Oversized results are returned in full without being retained. Errors and cancelled lookups are retried on demand.

A refresh discards the tab's cache. Closing or reconnecting drops it, even for the same profile. The browser also refreshes after recognized schema or permission changes in the SQL editor. If a live page returns different column names or order, the browser checks the descriptor again. For changes made elsewhere, including type, key or privilege changes that leave column names intact, refresh the catalog and the open table.

The cache stays in memory. CLI and MCP requests, session restore checks and cell update validation continue to use the live database.
