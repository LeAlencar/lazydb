# Terminal layout snapshots

Run both layout tests from the repository root. They also run during `make check`.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestTerminal(Layout|Cells)$' -count=1
```

`TestTerminalLayout` uses the in-memory SQLite demo at 32×12, 80×24 and
144×44. At each size it selects order 102, follows the link to João, opens
the table SQL dialog and uses **Jump back** to restore the selected cell. It then moves
focus to the explorer, runs a query with wide characters, a combining accent
and a joined emoji, and moves through the results.

The test drives the model synchronously with reduced motion and delayed
relationship previews disabled. It clears the query duration before rendering.
No terminal, saved connection or network service is needed.

Each frame must contain valid UTF-8 and the expected number of rows. After
stripping ANSI styles, the test measures each row in terminal cells with
`ansi.StringWidth` before removing right padding. The snapshots retain blank
rows, indentation, selection markers and keyboard hints. Color changes alone
do not change the snapshots.

The [relationship diagram](relationship-map.md#read-the-diagram) also uses this
frame check. Run `GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestRelationshipDiagramLayout$' -count=1`
to compare a temporary four-table SQLite database with the
[96×30](../internal/tui/testdata/layout/96x30-diagram.golden),
[80×24](../internal/tui/testdata/layout/80x24-diagram.golden) and
[32×12](../internal/tui/testdata/layout/32x12-diagram.golden) frames. The first
selects the second pair of a composite key. The other two show the next key
before and after resizing. Use the same test name with `-args -update-layout`
to refresh just these frames.

## Review report and agent screens

[`TestOperatorLayout`](../internal/tui/operator_layout_test.go) resizes each
screen from 120×25 to 32×12 and back. The dark profile supplies the text
snapshots. The test checks styled cells in dark, light with reduced motion
and `NO_COLOR` with reduced motion and plain markers.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestOperatorLayout$' -count=1
```

Use these checkpoints when reviewing a change.

| Screen | What to check |
| --- | --- |
| [Quick Look](quick-look.md) | The selected route clips at a grapheme boundary. **Truncated** describes the result. **Esc** restores the original row and column. |
| [Template review](report-template-editor.md) | Check the history setting and replacement action. At 32 columns, press **Down** to reveal the relative filename. **Esc** leaves the SQL draft intact. |
| [Report Center](report-center.md) | **North / first** owns the selected **Orders 東京** template. The filter and selection return after closing the sample. |
| [Report review and sample](browser-reports.md) | Review the required email mask before approving the sample. Starting at order 102 leaves six matches. Five rows fit the sample limit, so **truncated** must stay visible beside the masked result. The chart shortcut stays visible at both widths. |
| [Pending MCP approval](mcp-approvals.md) | **Tab** selects the second synthetic request. Resizing after **a** must clear confirmation, preserve that request and show the read-more hint when space is short. |

The approval model receives in-memory events with a fixed deadline, displayed
in UTC in the snapshot. It opens no socket and sends no decision. The report
uses the in-memory demo and a temporary template. No desktop, clipboard or
saved credentials are needed.

For example, a longer action hint could push **esc back** off the narrow
Quick Look panel. Check both sizes and the plain marker before accepting
an intentional change. Refresh just that screen's text, inspect the diff,
then rerun all profiles.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestOperatorLayout$/^dark$/^quick-look$' -count=1 -args -update-layout
git diff -- internal/tui/testdata/layout/*-quick-look.golden
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestOperatorLayout$' -count=1
```

Keep the blank rows below centered dialogs. They count toward terminal
height. The flag leaves the cell assertions unchanged. Update a position
or style only after checking the corresponding selection and action.

## Review styled cells

[`TestTerminalCells`](../internal/tui/layout_cells_test.go) draws the demo's
ANSI output into Bubble Tea's in-memory cell buffer. It resizes each view
from 144×44 through 68×24, 67×24 and 32×12, then back to 80×24. This covers
the explorer appearing and disappearing while the same selection stays active.
The dark theme uses normal motion. The light theme and the `NO_COLOR`
profile use reduced motion. The latter also disables icons, bold and italic.
The test checks cell colors and attributes after color conversion. It cannot
check a real terminal's font or palette.

The small baselines live in the test. `cellLayout` records zero-based positions
and each `span` pairs visible graphemes with the expected palette roles and
attributes. No flag rewrites them. Review intentional changes in three steps.

1. Reproduce the failing profile, view and size. The failure shows the one-based
   row and column, expected and actual cells and the surrounding row. This
   example isolates the light editor at the explorer breakpoint.

   ```sh
   GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestTerminalCells$/^light-reduced$/^editor$/^68x24$' -count=1
   ```

2. Check order 102 and its selected customer ID, the caret on `東`, the
   combining accent in the SQL selection and the **F6** hint. Check the
   palette marker, mask checkboxes and cancel key without color. The mask
   backdrop must be blank and **Esc** must restore the editor selection.
3. Edit only the affected anchors or spans after confirming the new behavior.
   Review `git diff -- internal/tui/layout_cells_test.go`, rerun both layout
   tests above and run the [palette contrast checks](terminal-cues.md#reproduce-the-checks).
   Use the in-memory demo throughout. Never capture a personal desktop.

## Update the text snapshots

Normal runs only read the files in `internal/tui/testdata/layout`. To regenerate
them locally and review the changes, run

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestTerminalLayout$' -count=1 -args -update-layout
git diff -- internal/tui/testdata/layout
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestTerminal(Layout|Cells)$' -count=1
```

To update a single frame, replace the run pattern with
`'^TestTerminalLayout$/^80x24$/^results$'`. Check the changed rows for clipping,
focus and alignment before committing them with the layout change.
