# Preview command palette actions

Open **Ctrl+K**, type part of a name and move with **↑/↓** or the mouse
wheel. **Preview** follows the highlighted row. Check the target, scope and
what **Enter** will do. A shortcut, when shown, is the usual binding outside
the palette. **Esc** or **Ctrl+K** closes the palette and leaves focus where
you started. **Ctrl+U** clears the filter and returns the highlight to the
active tab.

## Find an action

With an empty search, tabs stay in number order. The first commands after
the tabs depend on the focused panel, current selection and available
features. In a record, for example, **Find field in record** moves up.
Selecting SQL favors **Format SQL**, which opens a preview. Ranking runs
locally without querying the database or saving SQL, cell values or usage
history.

Try this in a single tab with `lazydb --demo` after the results appear.

1. In **Data**, press **Ctrl+K**, then **↓** to highlight **View record**.
   Type `export` to highlight **Export table page as CSV**.
2. Press **Esc**, then **:** to focus the editor. **Ctrl+K**, then **↓**
   highlights **Complete SQL**.
3. Press **Esc**, then **Ctrl+O** to browse results. Open **Ctrl+K** and
   type `export` again. **Export SQL results as CSV** now comes first.
4. To find a less common action, clear the search and type its full name,
   such as `Export table page as Markdown`. Exact titles and keywords like
   `reports` come before fuzzy matches. Check **Preview** and press **Esc**
   to leave without exporting.

## Check the target

Try it in `lazydb --demo` using **Ctrl+K** before each example.

| Search | What to check before pressing Enter |
| --- | --- |
| `agent inbox` | Check **Status only** or **Listening**. Open the [Agent Inbox](agent-inbox.md) across tabs. Starting a listener and approving a call each require separate input. |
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
