# Spot a saved cell

After you [save an edit](edit.md), lazydb refreshes the current page and underlines the saved cell for 750 ms in the theme’s success color. The cursor stays in place. If sorting moves the row, the underline follows it. Copying with **y** still uses the selected cell.

Try it with a temporary SQLite database from the repository root.

```sh
dir=$(mktemp -d)
sqlite3 "$dir/example.db" <<'SQL'
CREATE TABLE inventory (id INTEGER PRIMARY KEY, item TEXT);
INSERT INTO inventory VALUES (1, 'apple'), (2, 'pear');
SQL
go run ./cmd/lazydb --sqlite "$dir/example.db"
```

Open **main.inventory** and move right to **apple**. Press **s** to sort by item, then **e**. Type `plum`, press **Enter** to review the change and **Ctrl+Y** to save. The first row now shows **pear** under the cursor. Look for the underline on **plum** in the second row.

lazydb matches the complete primary key, column name and stored value, including SQL NULL. Hiding a key or rearranging columns with **F7** is safe. If the cell leaves the page, another write replaces the value, or the refresh fails or is cancelled, no cell is marked. The grid never scrolls to reveal a match.

Set `LAZYDB_REDUCE_MOTION=1` or `appearance.reduced_motion` to `true` for a static **cell saved** status instead.
