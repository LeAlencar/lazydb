# Tab activity

The top bar and the **Ctrl+K** palette show the state of each connection.
With multiple tabs, `›` (`>` with icons off) points to the active tab number.
A `P` after a number marks a production tab. **PROD** stays visible while
that tab is active, including during SQL execution.

| Marker | Icons off | Meaning |
| --- | --- | --- |
| ● | `*` | Active and connected |
| ○ | `-` | Inactive and idle, or disconnected |
| ◌ | `~` | Work is running |
| ◆ | `#` | Work finished successfully in the background. Visit the tab to clear the marker. |
| ! | `!` | An operation failed. Visit the tab for details. |

The markers are static and occupy one terminal cell, including with
`reduced_motion` enabled. On narrow terminals, open **Ctrl+K** to find tabs
outside the visible strip. The palette names the running or failed operation
when space permits.

## Working in another tab

Use **Ctrl+B** then **n**, **p** or **1–9**, click a tab, or scroll over the
top bar. You can also switch while searching the [catalog](search.md), loading
SQL history or child relationships, or saving an [export](exports.md).
Return to the original tab for the results or the export confirmation.
Production approvals and cell edits still require your attention before
switching.

A tab stays busy until all its work finishes. For example, the first page
can arrive before the indexes, foreign keys and optional row count. A
failure in any of those requests stays visible after the others finish.
A new operation on an idle tab starts a fresh status. A partial SQL result
doesn't signal completion.

**Ctrl+X** cancels a running SQL query. **Esc** dismisses a search and
discards late results. Use **Esc** to cancel an export before saving. While
saving, **Ctrl+X** or **Esc** requests cancellation and cleanup. Switching
tabs lets the write finish. Cancelled requests,
replaced searches and automatic row previews don't mark a tab unread.
