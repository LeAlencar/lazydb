# Filter a table and inspect its SQL

In **Data**, select a column and press **f**, or **Shift+click** its header. **Tab** cycles through operators and **Shift+Tab** goes back. **Enter** applies the criterion. **Esc** cancels the prompt.

Try this in the demo.

1. On `orders.id`, press **f** and **Shift+Tab** to choose `BETWEEN`. Enter `102,106` to see five orders.
2. Move to `status`, press **f** and **Shift+Tab** twice to choose `IN`, then enter `paid,shipped`. Orders 102, 103, 104 and 106 remain.
3. Press **V** to inspect the query. Press **Esc** to return to the table.
4. Press **F**, type `between` and press **Enter**. The status filter stays active. Press **Esc** in the table to clear all filters and sorting.

## Entering values

| Operator | Input | Effect |
| --- | --- | --- |
| `=`, `<>` | `O'Brien` | Equal or different, using the column's comparison rules |
| `>`, `>=`, `<`, `<=` | `25.50` | Compare against a bound value |
| `contains` | `20%_` | Find this literal substring, including the percent sign and underscore |
| `BETWEEN` | `10,20` | Include both endpoints |
| `IN` | `one,"two,three",""` | Match any of three values, including the empty string |
| `IS NOT NULL` | No input | Keep only non-NULL values |

**Ctrl+N** in the prompt matches SQL NULL. Typing `NULL` as a value matches the literal text. An empty equality input matches an empty string on engines that distinguish it from NULL. Oracle treats empty strings as NULL. **=** outside the prompt matches the selected cell directly, including SQL NULL. This shortcut is disabled for binary values.

Enter scalar values directly. For `IN` and `BETWEEN`, use one line of comma-separated values. Double quotes preserve commas and leading spaces inside a field. Write `"a""b"` for the value `a"b`. Database types, collations and driver parameter limits still apply.

Criteria combine with `AND`. You can use `>=` and `<` together on one column. Using the same operator again replaces its previous criterion. Matching SQL NULL replaces all conditions on that column, and a new comparison replaces a NULL match. **F** lets you remove one criterion without changing the sort. Filter changes return to the first page.

## Preview and copy

Press **V** or choose **Preview table SQL** in **Ctrl+K**. The preview uses the loaded metadata and the same identifier quoting, parameter markers, filters and ordering as the table. It includes primary-key tie breakers. It covers **all matching rows**, omitting page limits, cursor boundaries, extra rows used to detect the next page and the demo's local city filter.

Use the arrows to scroll, **y** to copy the SQL and **Esc** to close. Opening and copying leave the SQL editor unchanged and issue no SQL. The statement keeps placeholders. The list below it shows the driver parameters in binding order, including any escapes added for literal substring matching. Supply those parameters separately when running the query through a driver.
