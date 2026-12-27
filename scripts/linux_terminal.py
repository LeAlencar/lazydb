"""Optional Linux package smoke test. See docs/linux-terminal.md."""

import argparse
from contextlib import ExitStack, contextmanager
import json
import os
from pathlib import Path
import signal
import socket
import struct
import subprocess
import tempfile
import time


def environment(home):
    # Allowlist from scratch. In particular, never inherit display FDs, IPC
    # paths, a session bus, a multiplexer, a login shell or a database target.
    return {
        "PATH": "/usr/bin:/bin", "SHELL": "/bin/sh", "LANG": "C.UTF-8",
        "HOME": str(home), "TMPDIR": str(home), "XDG_CONFIG_HOME": str(home),
        "XDG_RUNTIME_DIR": str(home), "DBUS_SESSION_BUS_ADDRESS": f"unix:path={home}/no-bus",
        "WLR_BACKENDS": "headless", "WLR_HEADLESS_OUTPUTS": "1", "WLR_RENDERER": "pixman",
        "LIBGL_ALWAYS_SOFTWARE": "1", "LP_NUM_THREADS": "2", "GOMAXPROCS": "2",
        "LAZYDB_REDUCE_MOTION": "1",
    }


def wait_for(label, condition):
    deadline = time.monotonic() + 8
    while time.monotonic() < deadline:
        if condition():
            return
        time.sleep(0.05)
    raise TimeoutError(label)


def private_display(home):
    displays = [p for p in home.glob("wayland-*") if not p.is_symlink() and p.is_socket()]
    if len(displays) != 1:
        raise RuntimeError("Expected one Wayland socket in Sway's private runtime directory")
    return displays[0]


def clipboard_matches(options, expected):
    result = subprocess.run(
        ["wl-paste", "--no-newline"], **options, timeout=3,
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
    )
    return result.returncode == 0 and result.stdout == expected.encode()


@contextmanager
def child(options, *command):
    proc = subprocess.Popen(command, **options)
    try:
        yield proc
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def attach_pointer(client, display):
    # Headless Sway has no pointer. Bind a virtual one on its private seat.
    client.settimeout(3)
    client.connect(str(display))

    def send(obj, opcode, data):
        client.sendall(struct.pack("II", obj, (8 + len(data)) << 16 | opcode) + data)

    send(1, 1, struct.pack("I", 2))  # wl_display.get_registry
    send(1, 0, struct.pack("I", 3))  # wl_display.sync
    with client.makefile("rb") as events:
        while True:
            obj, header = struct.unpack("II", events.read(8))
            data = events.read((header >> 16) - 8)
            if obj == 3:
                raise RuntimeError("Sway did not advertise a virtual pointer manager")
            if obj == 2 and data[8:].startswith(b"zwlr_virtual_pointer_manager_v1\0"):
                # Reuse the advertised name and interface for wl_registry.bind.
                send(2, 0, data[:-4] + struct.pack("II", 1, 4))
                send(4, 0, struct.pack("II", 0, 5))  # create_virtual_pointer(default seat)
                break

    def pointer(opcode, *args):
        now = int(time.monotonic() * 1000) & 0xffffffff
        send(5, opcode, struct.pack("I" + "i" * len(args), now, *args))
        send(5, 4, b"")  # frame
        time.sleep(0.08)

    return pointer


# Run on the emulator's own tty. Observe geometry only once lazydb switches
# to raw mode. Let the native runner print the actual demo status on screen.
MONITOR = """
import os, subprocess, sys, termios, time
from pathlib import Path

before = termios.tcgetattr(0)
for action in ("ctrl-c", "q"):
    with subprocess.Popen(sys.argv[1:]) as demo:
        while demo.poll() is None:
            if not termios.tcgetattr(0)[3] & termios.ICANON:
                cols, rows = os.get_terminal_size(0)
                Path("size.tmp").write_text(f"{action} {cols} {rows}")
                Path("size.tmp").replace("size")
            time.sleep(0.05)
    if demo.returncode or termios.tcgetattr(0) != before:
        sys.exit("Runner failed or tty settings changed")
    Path(action).touch()
    if input("Type restored > ") != "restored":
        sys.exit("Unexpected input after exit")
    Path(action + ".ok").touch()
"""


def exercise(home, captures, options, ipc, pointer):
    def run(*args):
        return subprocess.run(args, **options, timeout=5, check=True, stdout=subprocess.PIPE).stdout

    def key(*keys):
        run("wtype", "-s", "75", *keys, "-s", "75")

    def snap(name):
        # Allow the client and compositor to repaint. Review the PNGs by eye.
        time.sleep(0.3)
        run("grim", "-o", "HEADLESS-1", captures / f"{name}.png")

    def copy(expected):
        run("wl-copy", "--clear")
        key("y")
        wait_for(f"copy {expected}", lambda: clipboard_matches(options, expected))
        print("Copied", expected)

    size = home / "size"
    wait_for("demo raw mode", size.exists)
    time.sleep(0.4)
    _, cols, rows = size.read_text().split()
    cell_w, cell_h = 1440 // int(cols), 900 // int(rows)

    def resize(cols, rows, name=None):
        ipc(f"output HEADLESS-1 mode {cols * cell_w}x{rows * cell_h}")
        wait_for(f"resize {cols}x{rows}", lambda: size.read_text() == f"ctrl-c {cols} {rows}")
        snap(name or f"{cols}x{rows}")

    resize(120, 36, "start")
    key("t")
    snap("theme")
    key("t")
    key("j")
    for cols, rows in [(68, 24), (67, 24), (32, 12), (120, 36)]:
        resize(cols, rows)
    copy("102")
    key("-M", "ctrl", "-k", "k", "-m", "ctrl")
    snap("palette")
    key("-k", "Escape")
    key("-k", "F7")
    snap("columns")
    key("-k", "Escape")

    # Column 36, row 7 (one-based) is inside order 104's ID at 120x36.
    pointer(1, 71, 13, 240, 72)  # motion_absolute in half-cell units
    pointer(2, 0x110, 1)  # BTN_LEFT down
    pointer(2, 0x110, 0)
    snap("click")
    copy("104")
    pointer(7, 0, 15 * 256, 1)  # axis_discrete, vertical, 24.8 fixed-point
    snap("down")
    copy("105")
    pointer(7, 0, -15 * 256, -1)
    copy("104")

    key(":")
    key("-k", "F5")
    snap("results")
    key("-M", "ctrl", "-k", "o", "-m", "ctrl")
    copy("São Paulo")
    snap("first-city")
    key("j")
    copy("Belém")
    snap("clipboard")
    key("-k", "Escape")
    key("-M", "ctrl", "-k", "c", "-m", "ctrl")
    for action in ("ctrl-c", "q"):
        if action == "q":
            wait_for("second demo", lambda: size.read_text().startswith("q "))
            time.sleep(0.3)
            key("q")
        wait_for(f"{action} exit and tty restoration", (home / action).exists)
        snap(action)
        key("restored", "-k", "Return")
        wait_for(f"typing after {action}", (home / f"{action}.ok").exists)
        print(action, "exit, tty settings and typing passed")


def smoke(terminal, version, home, captures):
    env = environment(home)
    options = dict(cwd=home, env=env, stdin=subprocess.DEVNULL, start_new_session=True)
    config = home / "sway.conf"
    config.write_text("xwayland disable\nswaybg_command -\ndefault_border none\n"
                      "output HEADLESS-1 mode 1440x900\nseat seat0 fallback true\n")
    with ExitStack() as stack:
        sway = stack.enter_context(child(options, "sway", "-c", config))
        ipc_path = home / f"sway-ipc.{os.getuid()}.{sway.pid}.sock"
        wait_for("private Sway socket", lambda: not ipc_path.is_symlink() and ipc_path.is_socket())
        display = private_display(home)
        env["WAYLAND_DISPLAY"] = display.name

        def ipc(*args):
            return json.loads(subprocess.check_output(
                ["swaymsg", "-s", ipc_path, "-r", *args], **options, timeout=3))

        if [output["name"] for output in ipc("-t", "get_outputs")] != ["HEADLESS-1"]:
            raise RuntimeError("Expected a single headless output")
        pointer = attach_pointer(stack.enter_context(socket.socket(socket.AF_UNIX)), display)
        # Keep a virtual keyboard attached between short wtype invocations.
        stack.enter_context(child(options, "wtype", "-s", "60000"))
        wait_for("pointer and keyboard", lambda: ipc("-t", "get_seats")[0]["capabilities"] & 3 == 3)
        for program in ("sway", terminal):
            subprocess.run([program, "--version"], **options, check=True, timeout=3)
        if terminal == "foot":
            (home / "foot.ini").write_text("font=monospace:size=12\npad=0x0\n")
            command = ["foot", "-c", home / "foot.ini"]
        else:
            (home / "alacritty.toml").write_text("font.size=12\n")
            command = ["alacritty", "--config-file", home / "alacritty.toml", "-e"]
        runner = Path("bin/native-runner").resolve(strict=True)
        dist = Path("dist").resolve(strict=True)
        term = stack.enter_context(child(options, *command, "python3", "-I", "-c", MONITOR,
                                         runner, "-interactive", dist, version))
        exercise(home, captures, options, ipc, pointer)
        if term.wait(timeout=5):
            raise RuntimeError("Terminal exited with an error")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("terminal", choices=("foot", "alacritty"))
    parser.add_argument("version", nargs="?", default="dev")
    args = parser.parse_args()
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    with tempfile.TemporaryDirectory(prefix="lazydb-sway-", dir="/tmp") as directory:
        captures = Path(tempfile.mkdtemp(prefix=f"lazydb-{args.terminal}-", dir="/tmp"))
        print("Review and remove screenshots in", captures, flush=True)
        smoke(args.terminal, args.version, Path(directory), captures)
