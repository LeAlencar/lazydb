# Recover a connection without losing your draft

Press **F12** or choose **Reconnect this tab** in **Ctrl+K**. This opens
the same database using the target and SSH route already resolved for the
tab. For [1Password profiles](1password.md), each attempt reads the current
URL or [mapped fields](1password-fields.md) from the tab's original
profile. Check the target after rotation.
To pick up a changed profile definition or updated environment or keyring
credentials, press **c** outside the editor and open the profile in a new tab.

**Check the outcome of a write before trying again.** The server may have
committed a change even if the connection dropped, the query timed out or
you cancelled it. After reconnecting, inspect the affected rows or ask the
database operator to verify the outcome. Reconnecting never submits the
draft, retries a cell edit or resumes a partial result.

## While you wait

- Keep typing, switch panes with **Tab**, or use **Ctrl+B** then **n** or
  **p** to [switch tabs](tab-activity.md). Edits made during a run stay in
  the draft. The result belongs to the SQL submitted in the original tab.
- Press **Ctrl+X** to cancel SQL. Finish or cancel a running query before
  reconnecting. Editor queries have a two-minute deadline. An error or
  cancellation clears [partial rows](progressive.md). **F8** can show a
  previous completed result until you reconnect.
- For a slow [table page](table-loading.md), focus the table and press
  **Ctrl+X**. SQL takes priority if both are running. Press **r** in the
  table to retry that page, or in Explorer to refresh the catalog. These
  actions leave editor SQL alone.

## What F12 changes

The tab keeps all [SQL buffers](sql-buffers.md), including file paths,
drafts and carets, plus panel focus, layout and the production guard.
Starting a reconnect clears the old table, navigation trail and result
history. Other tabs keep working. Each attempt waits up to 15 seconds to
connect. Repeated presses while connecting have no effect. **Ctrl+X**
cancels the attempt. If it fails or you cancel, the draft stays available
offline and **F12** starts another attempt.

On success lazydb reloads the catalog. Select a table to read its rows.
To run SQL, review the target and draft, then press **F5** for the whole
draft or **F6** for a [selection or statement](statements.md). Production
tabs ask for **Ctrl+Y** again. Closing the tab discards all its drafts.
