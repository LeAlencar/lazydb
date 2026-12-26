# Paging through large tables

Use **n** and **p** to move through 200-row pages. Each request checks for one additional row. A last page with exactly 200 rows stops there.

To avoid running a separate count query when browsing a large table or view, set this top-level option in the configuration file and restart lazydb.

```json
{
  "skip_count": true
}
```

Use `lazydb config path` to find the file. The default is `false`. The header normally shows the exact count once it arrives. With counts disabled or still pending, a plus next to the page number means another page is available. Page navigation works even if the count query fails.

## Choosing a page boundary

For supported primary keys, lazydb remembers the key of the last row and requests the next rows in key order. Going back uses the first row as a boundary and restores the original display order. Returning to page one starts at the beginning. **Backspace** reloads the saved page boundary when returning from a related record.

- Supported keys include non-null integer, variable-length text and UUID keys, including composite keys. Every key column must be usable. Oracle `NUMBER` values must fit a signed or unsigned 64-bit integer.
- The default order and explicit sorts on primary key columns support these boundaries. Other sorts, views without a primary key and unsupported key types use offset paging. This also covers dynamic SQLite BLOB values stored in text columns. Changing the filters or order restarts on page one.
- Filters remain active in both directions. The best performance comes from an index matching the requested order and filters.
- Pages are live reads. Other transactions can change page contents, and displayed page positions may diverge from a fresh count after inserts or deletes.

Run `go test ./internal/db -run '^$' -bench BenchmarkDeepPage` to compare both strategies on the last 200 rows of a 100,000-row in-memory SQLite table.
