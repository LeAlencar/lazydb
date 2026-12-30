# Follow a foreign key in either direction

In **Data**, select a row. Press **o** to open its parent or **O** (Shift+O) to find rows that reference it. You can also press **Ctrl+K** and choose **Open child records**. The shortcuts use the `parent` and `children` bindings in your configuration.

## Try it in the demo

1. Run `lazydb --demo` and move down to order 102.
2. Press **o** to open João’s customer record. The order’s `customer_id` is 2.
3. Press **O** and choose `main.orders`. The child table opens with `customer_id = 2`, showing orders 102 and 107.
4. Press **Backspace** to return to João, then **Backspace** again to return to order 102. Use **Esc** in the table to clear the filters and browse all rows.

## Which rows match?

The **Related** inspector shows the outgoing foreign key under the cursor, or the first one if the selected column has no link. To open the full parent table, press **4**, select the link and press **Enter**.

Incoming relationships come from declared foreign keys visible to your connection. Each constraint is a separate choice. For example, if `orders` has both a billing address and a shipping address, select the key for the role you want. A self-reference works the same way. From a manager’s row in `employees`, follow the key on `manager_id` to see their direct reports.

For a composite key, lazydb pairs columns in constraint order. If `orders(tenant_id, buyer_id)` references `customers(tenant_id, id)`, the child query matches both the tenant and the customer. The database receives each value as a separate parameter. The filters stay active across [pages](paging.md).

Child navigation requires every parent key column to be present and unambiguous. A SQL NULL or a binary value that cannot be bound back safely prevents the lookup. The text `NULL` and an empty string remain ordinary values when the database stores them as text.

SQLite checks the tables in the selected database for references. It identifies constraints by a per-table number such as `fk_0`. If the declaration omits the referenced columns, lazydb uses the parent’s primary key order.

## Return to a previous row

The [location bar](location-bar.md) shows recent table names as space allows. Click the active label to revisit a record and keep your current place for Back. Press **Ctrl+B** then **Backspace**, or search for **Jump back** in the command palette. Select a table to restore its page, criteria, sort order, pinned column and cursor. Each tab remembers up to 100 previous views. Rows are read again from the database. See [record transitions](record-motion.md) for how lazydb handles a row that moved or disappeared.
