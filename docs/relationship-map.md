# Explore the relationship map and diagram

Open a table and press **Ctrl+K**. Choose **Relationship map** for the keys touching one table or **Relationship diagram** to trace paths across tables. Both work from any table tab, even on an empty table. They use the same snapshot of visible foreign key metadata. Moving, inspecting keys and switching views leave the browser and SQL editor in place and read no table rows.

## Try it in the demo

```sh
go run ./cmd/lazydb --demo
```

1. With `main.orders` open, move down to order 102. Press **Ctrl+K**, type `diagram` and choose **Relationship diagram**.
2. The demo has one foreign key. At 80×24, the highlighted arrow joins the two `customer_id` fields and points toward `main.customers`. Press **→** to put `main.customers` on the left. The arrow still points to the customer, now shown as `customer_id ← customer_id`. Press **i** to inspect the declaration, then **Esc** to return.
3. Press **←** to restore the original view and **d** to see the same key in the map. Press **d** again to return to the diagram.
4. Press **Enter** to open `main.customers` with no row filter. **Backspace** in the browser restores the previous table and selection. To follow a specific record, use [parent and child navigation](relationships.md).

## Read the diagram

Arrows point from foreign key columns toward the referenced columns. The heavier arrow shows one pair from the selected constraint. Read its endpoints, key name and column pair below the boxes. **Tab** steps through a composite key in declaration order and updates both ends of the highlighted arrow. Other arrows show as many columns as fit. A `?` in place of a column means the mapping is incomplete.

Follow the [four-table example](../internal/tui/testdata/layout/96x30-diagram.golden) from `main.orders` to `main.customers` and then to `main.regions`. Each table expands once, along a shortest path from the current center. Its name can appear again so that separate keys, loops and alternate paths each have their own arrow. The counter tracks constraints in screen order. **Enter** opens the table on the right, even when the arrow points left.

The view scrolls with the selection. Below 68 columns or 16 rows it switches to a [compact list](../internal/tui/testdata/layout/32x12-diagram.golden) with both endpoints and the selected pair. Resize back to see the same selection in boxes. Set [`appearance.icons`](../README.md#profiles-and-shortcuts) to `false` for ASCII boxes and connectors. `===>` or `<===` marks the selection.

## Navigate either view

| Key | Action |
| --- | --- |
| **↑ / ↓** or **k / j** | Select a key across the diagram or among the current table's neighbors in the map. **Home / End** jump to the first or last one. |
| **PgUp / PgDn** | Move the selection by a screen in the diagram. |
| **→ / ←** or **l / h** | Center on the selected neighbor or restore the previous center, key and column pair. |
| **Tab / Shift+Tab** | Inspect the next or previous column pair in a composite key. |
| **i** | Show the full table names, constraint and all column pairs, with the declaring table first. Scroll with **↑ / ↓** and return with **Esc**. |
| **d** | Switch between diagram and map without another lookup. |
| **Enter** | Open the selected neighbor in the browser. |
| **Esc** | Cancel loading or close the map and return to the original pane. |

![The demo map shows main.orders referencing main.customers through customer_id](images/relationship-map.png)

Each constraint has its own entry, so you can distinguish billing and shipping keys to the same table. A **self** key references the same table. **cycle** marks a key on a directed loop in the snapshot. Below 68 columns the map lists links under the current table.

![The compact list centered on main.customers shows the incoming key from main.orders](images/relationship-list.png)

## Discovery limits

Discovery starts at the open table and looks up to two hops away in either direction, across schemas listed in the Explorer. The snapshot holds at most 24 tables and 64 keys. **Limited** means a size limit cut discovery short. **Incomplete** means a lookup failed, an endpoint was missing from the Explorer or a column mapping was unavailable. An empty map only rules out visible keys in this snapshot. Recentering keeps the original snapshot. To look farther, open a neighbor and launch the diagram again. For candidate SQL paths between two tables, see [JOIN discovery](catalog.md#follow-declared-relationships).
