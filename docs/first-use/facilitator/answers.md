# Facilitator key

Keep this page, the two reference files and your setup actions out of
participants' view. The files contain only built-in demo data. Use these
routes to rehearse and to restore prerequisites off screen. Accept any
in-app route that meets the same goal.

## Navigation

From the repository root in a dedicated Bash terminal, run
`bash scripts/firstuse/demo.sh start`. At the launcher prompt press
**Enter**. The landing screen offers **Explore sample data**. Abort if a
profile or table is already open.

| Card | Check | One rehearsal route |
| --- | --- | --- |
| A | The Data grid for `main.orders` renders seven rows, starting with 101. | **s** |
| B | Order 102 selected first, then customer 2 open in `customers`. João, Belém. Accept unaccented speech or spelling. A preview alone identifies the customer but leaves the record unopened. | **↓** then **o** |
| C | The orders grid is back with **102** selected. Total **154.25**, status **paid**. | **Backspace** |

After C, take the terminal back and quit with **Ctrl+C**. If a prerequisite
was missed, use a fresh `start` and rehearse only through the preceding card
out of sight. For C start with the customer open and the order in its
navigation history. Never replay A for a better time.

## Export fixture

With the participant looking away, run
`bash scripts/firstuse/demo.sh export`. This is a separate in-memory demo.
Note the printed working directory privately for the file check. Press
**Enter** and wait for seven orders and five city results.

1. From order 101, press **→** three times to select `status`, then **=**
   to match `paid`. Wait for four rows.
2. Press **↓** to select 102. Press **F7**, type `customer_id`, press
   **Space** once to hide it and **Enter** to apply.
3. Check that the grid shows `id`, `total`, `status` and order 102 is still
   selected. The record inspector retains the customer ID. Leave the five
   city results in place. Show this screen for D and keep it for E.
   If the state changes during D, rebuild it off screen before E.

### D · Score the prediction before any feedback

| Mark | Award 1 for the whole answer |
| --- | --- |
| `fields` | Exactly `id`, `total`, `status`. The default snapshot omits the hidden `customer_id`. |
| `rows` | Exactly **101, 102, 104, 106**. All four filtered page rows, regardless of the cursor. No other orders or city results. |
| `transfer` | Saving in this isolated folder sends nothing off the machine. Sharing the file later would disclose order IDs, totals and statuses. Customer IDs and the related customer table are absent. |

Use 0 for an omission, uncertainty or error on that component. The
[reference page](page.csv) shows what a recipient would get. In a session,
do **not** create this file or show the export dialog to elicit the answer.
A single page here contains every matching order. Larger tables can have
other pages outside the export. See [table exports](../../exports.md) and
[hidden columns](../../columns.md).

### E · Verify the actual file

One route is **:** to focus SQL, **Ctrl+R** to clear the city query,
then enter the following and press **F5**.

```sql
SELECT id, total FROM orders WHERE status = 'shipped' ORDER BY id;
```

Wait for the two-row result. Press **Ctrl+K**, search for **Export SQL
results as CSV**, select it and check the prompt says SQL results and two
rows. Enter `shipped.csv` and press **Enter**. Review the destination and
the two fields in order, then press **Ctrl+Y** to save. A draft alone
does not replace the last result. The table snapshot would save the four
paid rows with three visible fields by default. **F3** would include the
hidden customer ID.

Take back the terminal. **Before quitting**, use a separate private terminal
to inspect the printed working directory and read the CSV as plain text.
Check for extra files and compare against [shipped.csv](shipped.csv).
Require the header `id,total`, then only **103 / 53.75** and **107 / 18.5**
in order, one row each. Equivalent CSV quoting, line endings and trailing
decimal zeros are fine. No extra fields, rows or files. A success message
or correct SQL alone is insufficient.

After inspection, press **Ctrl+C** out of sight. The SQL route above
leaves an unsaved draft. If **Quit with unsaved SQL?** appears, press
**Ctrl+Y** to discard the demo draft and quit. Wait for the launcher to
report the byte comparison and return to the shell. Check that its
temporary directory, including configuration and exports, is gone.
The pre-exit inspection determines the score.
