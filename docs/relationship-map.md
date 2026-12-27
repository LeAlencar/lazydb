# Explore the relationship map

Open a table and choose **Relationship map** in **Ctrl+K**. The map works from any table tab, even when the table has no rows. It reads foreign key metadata visible to your connection. Moving through the map leaves the table and SQL editor in place.

## Try it in the demo

```sh
go run ./cmd/lazydb --demo
```

1. With `main.orders` open, press **Ctrl+K**, type `map` and choose **Relationship map**. The arrow points from `main.orders` to `main.customers`. The pair below it shows `customer_id → customer_id`.
2. Press **→** to center the map on `main.customers`. The same key now points left, toward the parent. Press **←** to return to `main.orders`.
3. Press **Enter** to open the highlighted table, `main.customers`, with no row filter. **Backspace** in the browser restores the previous table and selection. To follow a specific record, use [parent and child navigation](relationships.md).

![The demo map shows main.orders referencing main.customers through customer_id](images/relationship-map.png)

## Read and navigate the map

| Key | Action |
| --- | --- |
| **↑ / ↓** or **k / j** | Select a key. **Home / End** jump to the first or last one. |
| **→ / ←** or **l / h** | Explore the selected neighbor or retrace a step. |
| **Tab / Shift+Tab** | Inspect the next or previous column pair in a composite key. |
| **Enter** | Open the selected neighbor in the browser. |
| **Esc** | Cancel loading or close the map and return to the original pane. |

Arrows point from the foreign key to the referenced table. Each constraint has its own entry, so you can distinguish billing and shipping keys to the same table. Column pairs follow the declaration order. A **self** key references the same table. **cycle** marks a key on a directed loop in the loaded map. Below 68 columns, a list shows the same links under the current table.

![The compact list centered on main.customers shows the incoming key from main.orders](images/relationship-list.png)

The map starts at the open table and looks up to two hops away in either direction, across schemas listed in the Explorer. It holds at most 24 tables and 64 keys. **Limited** means a size limit cut discovery short. **Incomplete** means a lookup failed, an endpoint was missing from the Explorer or a column mapping was unavailable. An empty map only rules out visible keys in this snapshot. To look farther, open a neighbor and launch the map again. For candidate SQL paths between two tables, see [JOIN discovery](catalog.md#follow-declared-relationships).
