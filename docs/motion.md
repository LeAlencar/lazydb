# Panel, record and loading feedback

Try the built-in SQLite demo in an 80×24 terminal with icons and motion enabled.

```sh
go run ./cmd/lazydb --demo
```

1. In **Data**, press **Enter**. The selected record opens immediately. A small mark rises at the right of the heading when there is room. Press **Right** during the cue to read the next record, then **Enter** to return to the grid.
2. Press **:** to focus SQL, **Esc** to close it, then **:** again. Start typing immediately. The editor accepts input from the first frame. Closing SQL returns focus to the explorer.
3. Resize to 32×12 while switching panels. The editor takes the available height. Enlarge the terminal to recover the split. Switching tabs also stops motion. Returning to a tab shows its settled layout.

For instant transitions, use `LAZYDB_REDUCE_MOTION=1` or set
`appearance.reduced_motion` to `true`. A nonempty `NO_COLOR`, `TERM=dumb`
or `appearance.icons` set to `false` also keeps these cues static.
Panel sizes snap into place below 21 lines.

## Slow reads

SQL and catalog reads show a running label immediately. **Ctrl+X** cancels the
active SQL run. After 150 ms a shared indicator cycles through four
positions, 105 ms apart, then stays still while the read continues. The elapsed time
updates on the next input, result or other redraw. Typing or changing tabs
stops the indicator and leaves the read running. Partial results remain
available for browsing.

Panel transitions, record expansion and [related record arrows](record-motion.md)
use up to four 35 ms steps. Late frames skip ahead. An interrupted transition
releases its timer and ignores any frame already queued for delivery.

## Reproduce the frames offline

The following tests use synthetic rows and a virtual clock. They check focus,
terminal cell widths, late messages, rapid direction changes, tab switches,
resizing and the absence of further timer commands. The slow-read test holds
back the SQL command, so it needs no server or artificial database delay.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestMotion|^TestAnimationFramesFit|^TestRecordMotionClock' -count=1 -v
```

Selected output with spacing shortened for the record headings follows.

```text
  0 ms  Row 1 · #1 id     ▁
 35 ms  Row 1 · #1 id     ▃
 70 ms  Row 1 · #1 id     ▅
105 ms  Row 1 · #1 id     ▇
140 ms  Row 1 · #1 id

  0 ms  ◌ Loading…   ◌ Executing query…   ctrl+x cancel
150 ms  ◴ Loading…   ◴ Executing query…   ctrl+x cancel
255 ms  ◷ Loading…   ◷ Executing query…   ctrl+x cancel
360 ms  ◶ Loading…   ◶ Executing query…   ctrl+x cancel
465 ms  ◵ Loading…   ◵ Executing query…   ctrl+x cancel
570 ms  ◌ Loading…   ◌ Executing query…   ctrl+x cancel
```

## Rendering cost

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^$' -bench '^BenchmarkMotionRecord' -benchmem -benchtime=200ms -count=1
```

One local Linux amd64 run on an AMD Ryzen 7 8745HS rendered the same open
record from 200 synthetic rows. Each iteration calls the full terminal
`View` with a fixed heading state. The measurement excludes timers, input,
database calls and terminal output. The tests impose no timing thresholds.

| Size | Heading | ns/frame | Bytes/frame | Allocations/frame |
| --- | --- | ---: | ---: | ---: |
| 80×24 | Cue | 201,265 | 82,145 | 1,116 |
| 80×24 | Settled | 194,494 | 81,983 | 1,115 |
| 144×44 | Cue | 334,509 | 141,583 | 1,553 |
| 144×44 | Settled | 334,679 | 141,149 | 1,552 |
