# Preview command palette actions

Open **Ctrl+K**, type part of a name and move with **↑/↓** or the mouse
wheel. **Preview** follows the highlighted row. Check the target, scope and
what **Enter** will do. A shortcut, when shown, is the usual binding outside
the palette. **Esc** or **Ctrl+K** closes the palette and leaves focus where
you started. **Ctrl+U** clears the filter.

Try it in `lazydb --demo` using **Ctrl+K** before each example.

| Search | What to check before pressing Enter |
| --- | --- |
| `main.customers` | The target is `main.customers` on the read-only demo. Opening it loads the first page. |
| `Export table page as CSV` | Check the page and table. Choose a destination and review the [export and masks](masking.md) before saving. |
| `reports` | Open the list of [saved reports](browser-reports.md). Highlighting a name describes the next step. Sample and full export each need separate approval. |
| `report center` | Browse [templates, retained receipts and schedules](report-center.md) for this profile. Enter opens the center without running a report. |
| `bookmarks` | Open the [bookmark list](bookmarks.md). Enter on a bookmark opens its review. A snippet inserts SQL at the caret, and a history entry opens SQL for editing. Neither runs it. |

The preview sits beside the list when the terminal has at least 108 columns
and 16 rows. On smaller terminals it sits above the key hints, down to
32×12. Long names may be shortened. Widen the terminal to see more.
The selection marker, **PROD** and **READ ONLY** work without color.
The preview is static with or without [reduced motion](terminal-cues.md).
Click a list row to choose it. Clicking the preview does nothing.

## What the preview can show

- For a tab switch, check the destination tab's profile and guard. **PROD**
  means the production guard is enabled. **READ ONLY** describes the known
  connection mode. It still allows local actions such as saving a SQL file.
  A connection's actual permissions are determined by the database.
- Previewing uses names and state already in memory. It never resolves a
  secret, opens a file, reads a row, runs SQL or approves a change. Some
  actions take effect immediately when chosen. For example, saving an
  existing unchanged file can write the current draft on **Enter**.
- Explicit searches still load their own results. `#` searches the
  [catalog](search.md), `*` opens [favorites](favorites.md) and `@` opens
  [SQL history](history.md). History rows can contain SQL. Filter lists can
  contain values. The preview does not repeat those contents.
