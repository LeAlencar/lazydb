# Browse SQL results as they arrive

Run a draft with **F5** or **Ctrl+Enter**. Run a [selection or statement](statements.md) with **F6**. Each tab runs its SQL once. As soon as the driver delivers a row, the Results heading shows the current count and **partial**. The status bar tracks elapsed time.

- Press **Ctrl+O**, click a cell or use the mouse wheel to browse. More rows can arrive while you move, copy a cell with **y** or scroll an open record with **Enter** and the arrow keys. **Esc** returns to the draft.
- Press **Ctrl+X** to cancel. Closing the tab also cancels its query. A cancellation, timeout or database error clears provisional rows and discards late replies. Cancellation does not guarantee that the database rolled back a write.
- If the connection drops, [reconnect this tab](reconnect.md) with **F12**. Check the outcome of any write before running SQL again.
- When **partial** disappears and the final count appears, SQL result exports become available. The grid holds up to 1,000 rows. **Truncated** means another row existed. For larger read-only exports, [review a rerun with F2](exports.md) or use [reports](reports.md).

After the first row, the reader sends up to 128 rows per batch. It also flushes after a row takes the batch to 1 MiB of cell text or arrives at least 50 ms after the last delivery. Rows stay intact, so a large cell can exceed that threshold. The reader waits for the workspace to accept each batch. A database or driver that buffers rows can delay the first update.
