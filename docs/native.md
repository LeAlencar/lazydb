# Native terminal validation

Run the packaged binary in a native shell and terminal on each target OS
and CPU. Cross-compilation checks packaging only. Leave runs under Rosetta,
Windows emulation or WSL out of the native results. All checks use the
local, in-memory demo.

For Linux, see the [isolated foot and Alacritty smoke test](linux-terminal.md)
for emulator screenshots, injected input and a disposable Wayland clipboard.

## Reproduce a run

From the repository root, put the candidate archive and its matching
`sha256sums.txt` in `dist`. For example, use `lazydb_dev_darwin_arm64.tar.gz`
on Apple silicon or `lazydb_dev_windows_amd64.zip` on x64 Windows. For a
release, replace `dev` in both commands below with the version in the
filename, including the `v`.

On macOS, record the CPU shown in **About This Mac** and the terminal
name and version. Run these commands in that terminal.

```sh
sw_vers
uname -m
printf '%s %s\n' "$TERM_PROGRAM" "$TERM_PROGRAM_VERSION"
```

On Windows, open PowerShell in Windows Terminal. Record the system type
from **Settings → System → About**, and the terminal version from
**Windows Terminal → Settings → About**.

```powershell
[Environment]::OSVersion.Version
[Runtime.InteropServices.RuntimeInformation]::OSArchitecture
$PSVersionTable.PSVersion
```

On either OS, check the Go host and target against the hardware before
running the package. Go calls x86-64 `amd64` and ARM64 `arm64`. Use a
native Go toolchain and remove any cross-build overrides.

```sh
go version
go env GOHOSTOS GOHOSTARCH GOOS GOARCH
go run scripts/native.go dist dev
go run scripts/native.go -interactive dist dev
```

The [runner](../scripts/native.go) checks the SHA-256 manifest, extracts
only the binary to a temporary directory and compares its embedded OS and
architecture with the runner's. It checks `--version`, JSON help and a
limited demo query containing `São Paulo`, `92.75` and SQL NULL. A `dev`
archive can report the Go module version. Save the output including the
hash and any embedded revision. A matching build target alone cannot rule
out an emulated shell.

The interactive command repeats the CLI checks and opens the demo with
isolated configuration. Run it directly in the terminal. The runner removes
its working directory on exit. **The OS clipboard is shared.** Skip the
copy step unless the clipboard is disposable.

## Interactive checklist

Use a fresh demo near 120×36. These steps follow `main`. Check **F1** on
older releases and record shortcuts absent from that build separately.
If a terminal or media key intercepts a shortcut, record that and any
modifier needed to send it.

1. **Rendering.** Check for seven orders and five city results. Inspect
   column alignment, the `›` marker, `São Paulo` and `Belém`. Press **t**
   and check text contrast and selection colors in both themes.
2. **Resize.** Press **j** to select order 102. Check **Related** for
   João in Belém.
   Resize through 68×24 and 67×24 to 32×12, then back to 120×36. The
   Explorer should disappear below 68 columns. Check that order 102 stays
   selected, the footer fits and the panes return. Press **k** for 101.
3. **Keyboard.** Open the palette with **Ctrl+K**, then **Esc**. Open
   Columns with **F7**, then **Esc**. Press **:** to focus SQL. Check
   **F1** for help and **F10** for the format preview, dismissing each
   with **Esc**. Press **F5** once. The demo already showed five rows,
   so verify **Results 2/2**, then **F8** for **1/2** and **F9** for
   **2/2**. On builds without result history, use **Ctrl+R** to clear
   SQL, type `SELECT city FROM customers ORDER BY customer_id` and press
   **F5**. Look for a single city column with five rows.
4. **Clipboard.** With SQL focused, press **Ctrl+O** to browse results.
   Check the marker on `São Paulo` before pressing **y**. In the editor
   **y** types text. In the grid it copies the cell. Check for
   `copied to clipboard` and paste into a plain-text editor. Compare
   the exact text. Return to lazydb, press **j**, **y** and repeat for
   `Belém`. Press **Esc** in lazydb to edit again.
5. **Mouse.** Click order 104 in the upper grid. Check **Record** for
   104 and **Related** for Iara. Scroll down and back over the orders. Drag the
   Explorer edge and the SQL header, checking that each divider stops
   on release. Press **Ctrl+B**, release, then **c**. Click the first
   tab and check its selection and layout. If using tmux, send its
   prefix through to lazydb or run outside the multiplexer.
6. **Exit.** Press **:** to focus the editor again, then **Ctrl+C**.
   Repeat the interactive command and press **q** from the orders grid.
   After each exit check for a visible cursor, normal typing and
   scrolling. Record the runner's `Demo PID …, exit status 0` line.
   The shell's `$?` or `$LASTEXITCODE` reports the Go launcher.

## Separate interrupt check

Start another interactive run and wait for the orders. Treat a keyboard
**Ctrl+C** and an OS interrupt as separate observations.

- **macOS or Linux.** In a second terminal, list only the extracted
  demo's PID. Use the command below when there is one matching run.

  ```sh
  ps -axww -o pid=,command= | awk '/\/lazydb-native-[0-9]+\/lazydb --demo$/ {print $1}'
  ```

  Run `kill -INT PID` with that PID. Match it to the runner's final PID,
  check for exit status 0 and verify shell restoration again.
- **Windows.** If the keyboard and terminal support **Ctrl+Break**, try
  it with no text selected. Record whether the runner reported a
  console interrupt, the demo status and shell restoration. The runner
  can observe only its own event. If the terminal intercepted the key
  or no event was observed, leave console signal delivery unverified.

## Run log

Record date, OS build, hardware CPU, Go host and target, terminal and
version, package version, revision and SHA-256 for each run. Note any
multiplexer or injected input. For failures, include the window size,
exact action, expected result and observed result.

| Platform | CLI | Rendering and resize | Keyboard and mouse | Clipboard | Exit and signals |
| --- | --- | --- | --- | --- | --- |
| macOS amd64 | Unavailable | Untested | Untested | Untested | Untested |
| macOS arm64, dev | Passed | Unicode and resize passed in a PTY | Injected keys and mouse passed | Private pasteboard passed | **Ctrl+C**, **q**, SIGINT returned 0 |
| Windows amd64 | Unavailable | Untested | Untested | Untested | Untested |
| Windows arm64 | Unavailable | Untested | Untested | Untested | Untested |
| Linux amd64, dev | Passed | Unicode and resize passed | Injected keys and mouse passed | Private Wayland passed | **Ctrl+C**, **q**, SIGINT returned 0 |
| Linux amd64, v0.1.0 | Passed | Unicode and resize passed | **j**, palette and injected click passed | Untested | **Ctrl+C** and SIGINT returned 0 |

### macOS arm64

On 2026-12-29 an Apple M5 ran macOS 27.2.1 (26B131) with Go 1.27.5
host and target `darwin/arm64`. The shell ran natively. The interactive
checks used a macOS pseudo-terminal, `/bin/sh` (Bash 3.2.57) and
`charm.land/cvt` v1.0.0 with `TERM=xterm-256color` and no multiplexer.

- Built `lazydb_dev_darwin_arm64.tar.gz` with `make darwin-arm64` at
  clean commit `44636d5777cd58245b143eec336a833f18f14d08`.
  The runner reported `v0.7.1-0.20261229012533-44636d5777cd` and SHA-256
  `7c00d84132b3f7f3d7dadd4f1afa089be27ee327ac71c8474e42baf8e2644e08`.
- Both themes showed aligned orders and city names. Order 102 stayed
  selected through all four resizes. The Explorer disappeared at 67
  columns, the footer fit at 32×12 and João and Belém returned at 120×36.
- Injected keys opened the palette, Columns, help and format preview.
  **F5**, **F8** and **F9** showed results 2/2, 1/2 and 2/2. A click
  and wheel events selected 104, 105 and 104. Both dividers stopped
  on release. Switching back to tab 1 restored its layout and order 104.
- A test-only `pbcopy` replacement wrote to a uniquely named macOS
  `NSPasteboard`. Both city names matched byte for byte. Terminal.app
  contrast, physical input, system `pbcopy` and the shared clipboard
  remain unverified.
- All three exits restored the cursor and disabled mouse tracking and
  bracketed paste. Immediately after exit only the transient `PENDIN`
  flag differed. After the shell read a line, `stty -g` matched the
  starting settings exactly.

Run `GOFLAGS=-p=2 GOMAXPROCS=2 make check` with the default macOS
`TMPDIR`. Delivery tests resolve the system's `/var` symlink when
creating their fixtures. Reports still reject output paths containing
symbolic links. Receipt tests check for the specific input values so
that an output path under `/private/var` is valid.

### Linux amd64

Both Linux runs used Omarchy 4.6.2, kernel 7.3.6-17-omarchy and tmux 3.8
on 2026-12-26. These were pseudo-terminal checks. Physical input, visual
contrast and desktop clipboard integration remain unverified.

- **dev** at `6dfad745c5fafcacd1d5e6fa10f71fdc94cf58b0`, Go 1.27.5,
  SHA-256 `b9760dd778bcaf74412fe560006285586e88ae78b0094eef59f94d6af2135948`.
  Order 102 survived the four sizes above. Injected events exercised
  the palette, function keys, results, wheel, both dividers and tab
  switching. A private headless Sway session returned both city names
  exactly via `wl-paste`. All three exits restored `stty` settings,
  cursor visibility and mouse modes.
- **v0.1.0**, SHA-256
  `7b9dd6df730f93fca92fe33b595f72462bcbe9cca4ea19ce363b6f3d24d4c6b8`.
  Resized from 120×36 to 32×12 and back and selected order 104 with
  an injected mouse event.
