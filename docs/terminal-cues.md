# Reading the TUI without color or motion

Set these fields in your [active appearance](../README.md#appearance) for
plain navigation markers, keyboard input and instant transitions.

```json
{
  "appearance": {
    "icons": false,
    "mouse": false,
    "reduced_motion": true
  }
}
```

Try `NO_COLOR=1 lazydb --demo` in a shell that supports inline environment
variables. The markers below work without highlighting. Plain markers
do not transliterate data. Unicode text, punctuation and some widget
decorations still depend on the terminal's font and character widths.

| Cue | What to do |
| --- | --- |
| `> EXPLORER`, `[1 Data]`, `> SQL`, `> Results` | **Tab** changes panes. **Ctrl+O** switches between SQL and results. |
| `>` beside a row and a column name | Their intersection is the selected cell. Use the arrows to move and **Enter** to read the full record. |
| `> [x]` or `> [ ]` in **F7** | **Space** toggles a column. **Enter** applies the draft and **Esc** discards it. |
| `~` and `partial` | Rows are still arriving. **Ctrl+X** cancels the query. |
| `...` in a grid cell | The value was clipped for display. Open the record to read it. |
| `truncated` in SQL results | More rows existed. A snapshot exports only the loaded rows. |
| `partial` in export review | Check the row range. A snapshot can omit rows. **F3** on the path screen switches between visible and all columns. |
| `[x]` in **F4** masks | The field will be redacted. Move with **Up/Down** and press **Space** to toggle. **Enter** returns to the path. |
| `left` and `esc` in export review | **Left** returns to the path. **Esc** cancels. Read the scope and check the hidden field count before **Ctrl+Y**. |
| `Warning`, `Error` or `!` | Read the message before retrying. **F8** can recall the previous successful result when offered. |
| `PROD` | Check the target and scroll through the SQL. **Ctrl+Y** runs it. **Esc** cancels and keeps the draft. |

## Measured contrast

The test measures seven foreground roles against the canvas, selection, bar
and sidebar in each built-in RGB palette. For each role the lowest ratio is
on the selection. The first seven columns report those minima, rounded to
two decimals. The last two compare the selection fill and border to the
canvas separately.

| Theme | Text | Accent | Secondary | Success | Muted | Warning | Error / PROD | Fill | Border |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Dark | 10.04 | 8.29 | 6.27 | 8.29 | 5.25 | 8.03 | 5.85 | 1.49 | 2.85 |
| Light | 12.37 | 5.32 | 5.69 | 5.32 | 5.16 | 4.97 | 4.91 | 1.28 | 2.33 |
| Catppuccin Mocha | 7.33 | 5.22 | 5.03 | 7.13 | 4.76 | 5.99 | 4.58 | 1.55 | 5.26 |
| Tokyo Night | 7.40 | 4.74 | 5.16 | 6.54 | 5.66 | 5.97 | 4.51 | 1.43 | 4.97 |
| Gruvbox Dark | 7.59 | 6.14 | 5.46 | 5.04 | 4.78 | 4.62 | 4.60 | 1.42 | 4.52 |
| Nord | 7.49 | 4.90 | 5.13 | 4.93 | 4.57 | 5.52 | 4.65 | 1.45 | 4.69 |

Ratios are relative to 1. The test uses opaque sRGB relative luminance,
dividing the lighter luminance plus 0.05 by the darker plus 0.05. It
checks the unrounded text ratios against the project's 4.5:1 target. The
lowest of 168 pairs is Tokyo Night error text on selection at 4.51:1.
The small fill differences explain why keyboard focus and cell selection
also use visible marks.

`auto` resolves to dark or light. The `terminal` palette uses ANSI indexes
and the user's foreground and background. Its actual RGB pairs are unknown.
Overrides, Omarchy colors, transparency, terminal color reduction and
reverse video can change the displayed colors. These measurements cover
the palette values only. They do not establish accessibility certification.

## Reproduce the checks

From a source checkout, run the following commands separately.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/theme -run '^TestBuiltinContrast$' -count=1 -v
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^Test(Plain|ReducedMotionWithIcons|ProductionAndEdit)' -count=1
```

The first prints every pair. The second drives Bubble Tea with key events
and synthetic input, strips ANSI styles and resizes the same views through
80×24, 144×44 and 32×12. It checks terminal cell widths and cues even
without bold, underline or reverse video. It uses the in-memory demo,
synthetic profiles and a temporary SQLite file for edits. See also the
[layout snapshots](layout-tests.md).

### Manual color-vision review

1. Run the demo with color enabled. Try dark, light and the four
   [presets](palettes.md). Repeat with grayscale and your display's
   protanopia, deuteranopia and tritanopia simulations when available.
2. Use **Tab**, the arrow keys and **F7**. Identify the focused pane, row,
   column and checked columns by shape. Repeat at the three sizes above.
3. Press **:** then **Ctrl+R** and type `SELECT 'open`. Compare the warning
   from **F6** with the error from **F5**. Check the text and the failure
   marker. Return to the last result with **F8**.
4. On a disposable SQLite profile marked as production, preview a long
   read-only statement. Check **PROD**, the target and both action labels
   as you scroll. Cancel with **Esc**. Repeat with color disabled.
5. Record the emulator, font, palette, filter and size for any missing
   cue. These manual steps cover display behavior outside the model tests.
