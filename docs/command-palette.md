# Preview command palette actions

Open **Ctrl+K**, type part of a name and move with **↑/↓** or the mouse
wheel. **Preview** follows the highlighted row. Check the target, scope and
what **Enter** will do. A shortcut, when shown, is the usual binding outside
the palette. **Esc** or **Ctrl+K** closes the palette and leaves focus where
you started. **Ctrl+U** clears the filter and returns the highlight to the
active tab.

## Find an action

With an empty search, tabs stay in number order. The first commands
after [pins and recent actions](#pin-a-command) depend on the focused panel,
current selection and available features. In a record, for example,
**Find field in record** moves up.
Selecting SQL favors **Format SQL**, which opens a preview. Ranking runs
locally without querying the database.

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

## Pin a command

In **Ctrl+K**, highlight a command and press **Ctrl+P** to pin it.
Press **Ctrl+P** again to unpin it. The highlight follows the command.
**Ctrl+R** in the command palette resets all pins and recents, clears
the search and selects the active tab. These controls leave SQL history,
bookmarks, favorite objects and pinned table columns alone.

- **P** marks pins in the order you added them. **R** marks up to five
  other commands you chose in the palette, newest first. Choosing one
  again moves it up. A pin occupies a single row and leaves recents.
- Commands appear only when available in the current workspace. The
  preview and action use the current selection, draft and production
  guard. Opening the list never replays an action. Check the preview
  before pressing **Enter** or clicking a row.
- Tabs retain their numbers and the initial highlight. Search still
  prioritizes exact titles and keywords. Tabs, catalog objects, snippets
  and named appearance profiles are individual resources and cannot be
  pinned as commands. Use [favorites](favorites.md) for objects.

### Try it in the demo

1. Run `lazydb --demo`. Press **Ctrl+K**, type `Preview table SQL` and
   press **Ctrl+P**. The marker changes to **P** without opening SQL.
2. Press **Ctrl+U**, type `Choose columns`, press **Enter**, then **Esc**.
   Reopen the palette and press **Down**. Look for **P** beside
   **Preview table SQL** and **R** beside **Choose columns**. At 32×12,
   move down to scroll through the group.
3. Press **Esc**, then **:** and **Ctrl+K**. The column chooser drops
   out while editing. **Ctrl+R** restores the normal ranking.

Print synthetic frames at three widths and test the current target with
`GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestPalettePreferences' -count=1 -v`.

### Remember choices between runs

Pins and recents are shared by tabs in this process. By default both
disappear on exit. To keep them, set `"remember_palette": true` at the
top level of `config.json` and restart. On a clean exit after changes,
lazydb replaces a private `palette.json` beside the configuration file.
A reset followed by a clean exit removes it if you make no further
choices. If several instances save, the last one to exit wins.

Only built-in command IDs are stored. For example, `page-csv` means the
table CSV export command. SQL, parameters, paths, connection names, search
text and cell contents stay out of this file. Unknown IDs and duplicate
entries are ignored. Remove the setting or set it to false to stop reading
and writing the file. To erase a disabled snapshot, close lazydb and
delete only `palette.json`.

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
