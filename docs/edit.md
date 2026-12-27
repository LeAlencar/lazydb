# Edit a single cell

1. Open a table on a writable connection. In **Data**, select the cell and press **e**.
2. Type a value and press **Enter** to preview it. For SQL NULL, press **Ctrl+N** instead.
3. Check the connection, table, column and before/after values. Press **Ctrl+Y** to save, or **Esc** to cancel before saving.

Text goes to the database exactly as entered. Typing `NULL` stores the four letters in a text column. Leaving the input blank stores an empty string. Oracle treats an empty string as NULL, so lazydb requires **Ctrl+N** there to clear the cell. A column must allow NULL to accept it.

## Which cells can I edit?

Use a base table with a declared primary key. Every part of the key must be present in the table result, non-NULL and of a supported type. You can hide key columns in the grid with **F7**. Key columns, identity columns and generated columns are read-only. The demo, read-only connections, views and SQL query results do not support edits.

| Engine | Supported key and cell types |
| --- | --- |
| PostgreSQL | Integer types, `text`, `varchar`, `numeric`, `uuid` |
| SQLite | Integer and text columns, including `varchar`, with matching storage types |
| MySQL and MariaDB | InnoDB tables with integer types, `varchar`, text types and `decimal` |
| SQL Server | Integer types, `varchar`, `nvarchar`, `decimal`, `numeric`, `uniqueidentifier` |
| Oracle | `NUMBER`, `VARCHAR2`, `NVARCHAR2` |

Enter numbers in plain decimal notation, such as `-15` or `3.75`. Omit thousands separators. Binary values, floating-point types and date/time types are excluded. Tables with hidden columns or a deferred primary key can also be unavailable.

## What happens when I save?

The transaction starts after confirmation. lazydb checks the current catalog, looks up the row by its full primary key and compares the original cell with the stored value. The update includes the key and the original value in its conditions. Other columns can change independently. The database receives quoted identifiers and bound values.

lazydb commits only when the update reports one affected row and the cell reads back as expected. A conflict, constraint failure or unexpected conversion cancels the edit. Press **r** to refresh and review the current row before retrying. If the connection drops during commit, [reconnect with F12](reconnect.md) and check the stored value first.

After a successful refresh, a [brief underline](edit-highlight.md) identifies the saved cell even when sorting moves its row. Your cursor stays in place.

Database triggers and cascading constraints can affect additional data. Check those rules before editing a production table.
