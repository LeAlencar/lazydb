# Loading table pages

When you open a table, refresh it, change a filter or move between pages,
lazydb waits 150 ms before showing placeholders. A quick refresh keeps
the previous page visible. Opening another table clears the previous rows
immediately.

On a slower request, **Loading…** appears below the grid. The shaded bars
use the previous page’s column widths, pin and horizontal position. For a
new table, lazydb uses the column names if the catalog has returned them
by then. Otherwise it shows generic bars until the page arrives. The bars
stay still with or without reduced motion. Set `icons` to `false` in your
appearance settings for plain text markers.

While a page is pending, you can switch panels, views and connection tabs.
The grid ignores clicks, scrolling, copying and edits. The new rows appear
in the original tab without moving focus back to it.

With the table focused, press **Ctrl+X** to cancel. If a SQL query is also
running in that tab, **Ctrl+X** cancels the query first. Press **r** to retry
after cancellation or an error. Opening another table or closing the tab
also cancels the previous request.
