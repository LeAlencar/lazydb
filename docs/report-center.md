# Find a report and its latest outcome

Open a database tab, press **Ctrl+K**, type `report center` and press
**Enter**. Check the client and profile at the top. Browsing reads local
metadata. It leaves SQL, schedules, exports and the editor untouched.
The **Saved reports** picker remains available for opening a template by name.

## Try a two-row export

In a fresh Linux shell, use a temporary configuration and the built-in demo.
The CLI export creates one masked CSV and opts into receipt history.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
unset LAZYDB_DSN
mkdir -p "$XDG_CONFIG_HOME/lazydb/reports"
cat > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql" <<'SQL'
SELECT id, customer_id, total FROM orders ORDER BY id
SQL
lazydb --demo report run orders --limit 2 --mask customer_id \
  --csv "$XDG_CONFIG_HOME/sample.csv" --keep-receipts 10 --json
lazydb --demo
```

1. Open **Report Center** and type `orders`. **Templates** shows two rows,
   `incomplete` and mask index `[1]`. The export cap left more rows unread.
   Indexes start at zero, so the mask covered the second column.
2. Press **Tab** for **Receipts**. Check the CSV format and UTC completion
   time. Press **Ctrl+P** to reveal this receipt's paths and check file
   status. **Esc** hides them again.
3. Press **Enter** to review the current template. The form starts fresh.
   Enter `customer_id` again to use the same mask. **Esc** returns to the
   selected receipt and another **Esc** returns to the original pane.

## Browse with the keyboard

| Key | Action |
| --- | --- |
| Tab / Shift+Tab or Left / Right | Cycle through Templates, Receipts and Schedules with the same filter. |
| Type or paste | Match words in names, client labels, receipt IDs, formats and outcomes. Paths stay out of search. |
| Backspace / Ctrl+U | Remove the last character or clear the filter. |
| Up / Down, PgUp / PgDn, Home / End | Move the selection. Each section remembers its selected item while it still matches. |
| Ctrl+R | Reload local metadata, keeping the selection by name or receipt ID. |
| Ctrl+D | Read all details, including long names and mask indexes. Scroll with the arrows or page keys. |
| Ctrl+P in Receipts | Show private paths and [file status](report-history.md#locate-one-export) when retained. Summary-only entries have no path action. |
| Enter | Open a [fresh template review](browser-reports.md) when available. A disconnected tab shows the template's parameters offline. Summary-only receipts and entries without a template show details. |
| Esc | Return from details or review, then close the center. |

**Templates** shows unassigned reports and this [client's](clients.md)
reports under their local labels. The latest known outcome compares receipt
completion times with the start times of attempts for schedules that name
the template. **Schedules** shows the saved state and latest attempt
separately. A paused job can still show a previous success or failure.
A preset schedule shows the preset name and outcome without loading its
defaults. Manage jobs separately with the [schedule commands](report-schedules.md).

**Receipts** shows [opted-in exports](delivery-history.md) newest first.
Filter by source (`cli`, `tui`, `mcp`), scope, format or verification.
SQL history is independent. Start with `--conn PROFILE --keep-receipts N`
to retain terminal exports on that profile. Receipts
and schedules use the exact saved profile name, even when several profiles
share a database. The built-in demo has its own receipts. Direct targets
and withheld profile names cannot identify a receipt's owner. Use
`lazydb receipts list` for a separate offline search. Reopen a pinned
profile after changing its client assignment.

A review uses the current template and required profile masks. A receipt
does not restore prior parameters, optional masks, preset settings or
destinations. Confirm the masks before approving a sample. A full export
requires a separate review and confirmation.
