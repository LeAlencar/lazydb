# Linux terminal smoke test

Run the [packaged demo](native.md) in a real Wayland terminal on a
disposable Sway output. This opt-in check exercises rendering and input
through the emulator. The [layout tests](layout-tests.md) cover individual
frames without a desktop.

## Reproduce

Use an unprivileged Linux account with Python 3, Sway and swaymsg, wtype,
grim, wl-clipboard, a monospace font and either foot or Alacritty in
`/usr/bin` or `/bin`. Alacritty also needs software OpenGL. Sway must
support headless outputs and virtual input. Use a native Go toolchain
matching the CPU and a trusted archive and manifest in `dist/`. For a
local candidate, start at a clean commit and run `make dist VERSION=dev`.

From the repository root, run the isolation tests and build the
[native runner](../scripts/native.go). Then run the
[smoke test](../scripts/linux_terminal.py) once per installed terminal.

```sh
python3 -IB -m unittest discover -s scripts -p test_linux_terminal.py
go build -o bin/native-runner scripts/native.go
python3 -I scripts/linux_terminal.py foot dev
python3 -I scripts/linux_terminal.py alacritty dev
```

For a release, replace `dev` with the version from the filename, including
the `v`. The runner verifies the archive checksum, target and CLI behavior
before each `--demo` launch. Each emulator gets a fresh home, working
directory, config, runtime sockets and clipboard. The script starts Sway
with a headless backend, Xwayland disabled and no inherited desktop
environment. It addresses that Sway process's IPC socket and requires one
private Wayland socket and one headless output. **Never run the individual
input, capture or clipboard commands against a login session.**

## Reading the evidence

The script prints a private screenshot directory. It fails on a size,
clipboard, exit, tty or typing mismatch. Review the PNGs even on success.
They capture the compositor output before any manual interpretation.

| Action | What to check |
| --- | --- |
| Start at 120×36 and press **t** twice | Seven orders, five city results, selection marker and readable accents in both themes |
| Press **j** and resize through 68×24, 67×24, 32×12 and back | Explorer disappears below 68 columns. Order 102 stays selected. Check the footer and the restored João and Belém preview. |
| **Ctrl+K**, **Esc**, **F7**, **Esc** | Palette and column picker appear in turn |
| Click column 36, row 7 at 120×36, then scroll down and back | Order 104 with Iara in Recife, then 105 and back to 104 |
| **:** then **F5** | Results history advances to 2/2 |
| **Ctrl+O**, **y**, **j**, **y** | The marker moves from São Paulo to Belém. Check the copy message. |
| **Esc**, **Ctrl+C**, then **q** in a new demo | Both runner screens show `exit status 0` and a visible input prompt. Check the reported hash, revision and TERM. |

The test reads cell counts from the emulator's tty, sends keys with
wtype and injects clicks and wheel events through a Wayland virtual
pointer. It clears the disposable clipboard before each **y** and compares
the exact bytes returned by `wl-paste --no-newline`. After each exit it
compares the tty attributes with their starting values and types
`restored` followed by **Enter** at the prompt.

The script stops its own children and removes the temporary session on
exit, including on a failed check. Remove only the printed screenshot
directory after reviewing the images. The build products in `bin/`
and `dist/` are reusable.

## Recorded run

The 2026-12-27 run used Omarchy 4.6.2, Linux 7.3.6-17-omarchy x86_64
and Go 1.27.5 with host and target `linux/amd64`. Sway 1.12 used one
headless output with software rendering and no multiplexer.

- Archive `lazydb_dev_linux_amd64.tar.gz` built with `make linux-amd64`
  at clean commit `ced5f1b3af4eb0048b723844fd16de3354e8aa2d`.
- Reported version `v0.3.1-0.20261227123732-ced5f1b3af4e`.
- SHA-256 `286eda724d73f9d1cfd2db80db19b9b82955a114abd9e3da077c678e5f224e3f`.

| Emulator | TERM | Automated checks | Sample compositor capture |
| --- | --- | --- | --- |
| foot 1.28.0 | `foot` | Passed | [Order 102 at 68×24](images/linux-foot.png) |
| Alacritty 0.17.0 (94e7c887) | `alacritty` | Passed | [Belém copied at 120×36](images/linux-alacritty.png) |

The grids lined up in both themes in each emulator. The accents in João,
São Paulo and Belém were visible. Order 102 stayed selected through
all four sizes. The Explorer disappeared at 67 columns, the footer fit at
32×12 and the panes returned at 120×36. The palette and column picker
opened and **F5** showed **Results 2/2**. After the click and wheel events
the copied IDs were `104`, `105`, `104`. Both city names matched byte for
byte. **Ctrl+C** and **q** each returned status 0, with a visible cursor,
unchanged tty attributes and successful typing at the prompt.

foot warned that the compositor lacked the optional xdg-toplevel-icon
protocol. The warning did not prevent these checks.

Ghostty, Kitty and WezTerm were absent from PATH and remain untested.
All keyboard and pointer input was injected. Physical input, hardware
acceleration, clipboard sharing with a desktop, X11, a separate OS
interrupt and other platforms remain unverified by this run.
