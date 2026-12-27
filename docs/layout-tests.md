# Terminal layout snapshots

Run the layout test from the repository root. It also runs during `make check`.

```sh
go test ./internal/tui -run '^TestTerminalLayout$' -count=1
```

The test uses the in-memory SQLite demo at 32×12, 80×24 and 144×44. At each
size it selects order 102, follows the link to João, opens the table SQL
dialog and uses **Jump back** to restore the selected cell. It then moves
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
frame check. Run `go test ./internal/tui -run '^TestRelationshipDiagramLayout$' -count=1`
to compare a temporary four-table SQLite database with the
[96×30](../internal/tui/testdata/layout/96x30-diagram.golden),
[80×24](../internal/tui/testdata/layout/80x24-diagram.golden) and
[32×12](../internal/tui/testdata/layout/32x12-diagram.golden) frames. The first
selects the second pair of a composite key. The other two show the next key
before and after resizing. Use the same test name with `-args -update-layout`
to refresh just these frames.

## Update after an intentional layout change

Normal runs only read the files in `internal/tui/testdata/layout`. To regenerate
them locally and review the changes, run

```sh
go test ./internal/tui -run '^TestTerminalLayout$' -count=1 -args -update-layout
git diff -- internal/tui/testdata/layout
go test ./internal/tui -run '^TestTerminalLayout$' -count=1
```

To update a single frame, replace the run pattern with
`'^TestTerminalLayout$/^80x24$/^results$'`. Check the changed rows for clipping,
focus and alignment before committing them with the layout change.
