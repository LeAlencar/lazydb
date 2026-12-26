# Native terminal validation

Run the packaged binary in a terminal on each target operating system and
architecture. Cross-compilation verifies packaging only. Use a native shell
and Go toolchain, without Rosetta, Windows emulation or WSL. These checks
run locally and use the in-memory demo.

## Reproduce a run

From the repository root, put the candidate archive and the matching
`sha256sums.txt` together in `dist`. Substitute the candidate version
for `v0.1.0`. Use `dev` for archives named `lazydb_dev_…`.

On macOS, record the operating system version, CPU and terminal.

```sh
sw_vers
uname -m
printf '%s %s\n' "$TERM_PROGRAM" "$TERM_PROGRAM_VERSION"
```

On Windows, open PowerShell in Windows Terminal and record its version
from **Settings → About**. Record the Windows build and CPU as well.

```powershell
[Environment]::OSVersion.Version
[Runtime.InteropServices.RuntimeInformation]::OSArchitecture
$PSVersionTable.PSVersion
```

Run the same commands on either platform. Check that Go's host architecture
matches the machine.

```sh
go env GOHOSTOS GOHOSTARCH
go run scripts/native.go dist v0.1.0
go run scripts/native.go -interactive dist v0.1.0
```

The [local runner](../scripts/native.go) checks the archive checksum, extracts
only the host binary to a temporary directory and runs it with an isolated
configuration. It checks JSON help, the release version and a limited demo
query containing `São Paulo`, `92.75` and SQL NULL. Save the printed package
hash and version with the results. The interactive run repeats these checks
and opens the demo in the current terminal. Files in the temporary working
directory disappear when the runner exits.

## Interactive checklist

1. **Rendering.** Check that the demo opens on seven orders, columns align,
   and `São Paulo`, `Belém` and the selection marker display correctly.
   Toggle the theme with **t** and check text contrast and selection colors.
2. **Resize.** Start near 120×36, shrink through 68 columns to 32×12,
   then restore the original size. Check that the selected row survives,
   the panes redraw and the footer stays within the window.
3. **Keyboard.** Press **j** to select order 102, **k** to return, then
   **Ctrl+K** and **Esc** to open and dismiss the palette. Focus SQL with
   **:**, run the supplied query with **F5** and check for five rows.
4. **Clipboard.** With a demo cell selected, press **y** and paste into
   a plain-text editor. Compare the full value. This replaces the current
   clipboard. Use a disposable clipboard or record the check as untested.
5. **Mouse.** Click an order and check the record pane. Scroll the wheel,
   drag a pane divider and click a different tab after **Ctrl+B**, **c**.
   Check that focus follows the click and resizing stops on mouse release.
6. **Exit and interrupts.** Use **Ctrl+C** with the editor focused.
   Check for a clean exit, a visible cursor and normal typing and scrolling
   in the shell. Record the exit status with `echo $?` or `$LASTEXITCODE`.
   Repeat the interactive run and exit with **q** from the browser.
   On macOS, test SIGINT separately from a second terminal by identifying
   the extracted demo process with `ps -ax -o pid,command` and running
   `kill -INT PID` with that process's PID. Record signal delivery separately
   from the keyboard shortcut.

## Run log

Record the date, package hash, OS build, CPU, terminal and version on every
run. For each failure, include the exact keys or mouse action, window size,
expected result and observed result. Leave unavailable checks open.

| Platform and terminal | CLI | Rendering and resize | Keyboard and mouse | Clipboard | Exit and signals |
| --- | --- | --- | --- | --- | --- |
| macOS amd64 and arm64 | Unavailable | Untested | Untested | Untested | Untested |
| Windows amd64 and arm64 | Unavailable | Untested | Untested | Untested | Untested |
| Linux amd64, Omarchy 4.6.2, kernel 7.3.6-17-omarchy, tmux 3.8 | Passed | Unicode and 120×36 → 32×12 → 120×36 passed, colors unverified | **j**, palette and simulated mouse selection passed | Untested | **Ctrl+C** and direct SIGINT each returned 0 |

The Linux run used the local `v0.1.0` package on 2026-12-26, SHA-256
`7b9dd6df730f93fca92fe33b595f72462bcbe9cca4ea19ce363b6f3d24d4c6b8`.
The tmux check used a pseudo-terminal and injected a mouse event to select
order 104. Physical mouse input, dragging and OS clipboard behavior still
need an interactive check. No macOS or Windows host was available for this
run.
