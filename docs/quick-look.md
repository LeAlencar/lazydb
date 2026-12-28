# Quick Look

Press **Space** on a table or view in Explorer, a row in **Data**, or a
SQL result while browsing with **Ctrl+O**. In the Explorer filter or the
**Saved reports** picker, press **F2** so you can keep typing spaces.

Use **↑/↓** or **j/k** to inspect fields, **PgUp/PgDn** to move a screen
and **Home/End** to jump to either end. **Esc** returns to the same selection
and filter. Long labels and values end in `…` when clipped. Widen the
terminal to see more.

| Selection | What Quick Look shows |
| --- | --- |
| Explorer table or view | Name, [cached columns](metadata-cache.md), types and primary keys. **Partial** means only some metadata is available. **Unavailable** means there is no usable preview. Opening the table with **Enter** loads it normally. |
| Data or SQL result | One loaded row in [F7 order](columns.md). Hidden fields stay out of the preview. The number after `#` identifies the original column even with duplicate labels. **Partial** means rows are still arriving. **Truncated** means more rows exist beyond this page or result. |
| Saved report | Required parameter names and types from the local template, plus the count of required profile masks when configured. The template SQL, parameter values and sample rows stay out of Quick Look. |

Quick Look starts no database requests and resolves no credentials. Existing
reads can finish while it is open. **Ctrl+X** still cancels a running SQL
query. In the report picker, **Enter** opens the regular
[review and export flow](browser-reports.md).

## Try it with synthetic data

On Linux, start the in-memory demo with a temporary configuration directory
and one example report.

```sh
demo_config="$(mktemp -d)"
mkdir -p "$demo_config/lazydb/reports"
cat > "$demo_config/lazydb/reports/order_sample.sql" <<'SQL'
SELECT id, status FROM orders WHERE id >= {{first:int}} ORDER BY id
SQL
XDG_CONFIG_HOME="$demo_config" lazydb --demo
```

1. Press **↓** then **Space**. Order **102** has a total of **154.25**.
   Move to another field and press **Esc**. The grid still selects order 102.
2. Press **Esc** to focus Explorer, then **Space** on `main.orders`. Check
   the primary key on `id`. Press **Esc**, type `/ord` and try **F2**.
   Press **Esc** twice to close the panel and clear the filter.
3. Press **:** then **Ctrl+O**, **↓** and **Space**. The demo result for
   **Belém** shows two orders. Press **Esc** to return to the result.
4. Press **Ctrl+K**, type `saved reports` and press **Enter**. Type
   `sample` and press **F2**. Check that `first` requires an `int`.
   Press **Esc** to return to the filtered list.
