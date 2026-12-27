"""Session isolation tests. These never launch a compositor."""

import os
from pathlib import Path
import socket
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import linux_terminal as smoke


class LinuxTerminalTest(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory(dir="/tmp")
        self.addCleanup(scratch.cleanup)
        self.home = Path(scratch.name)

    def test_no_session_inheritance(self):
        inherited = dict.fromkeys((
            "HOME", "TMPDIR", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "DBUS_SESSION_BUS_ADDRESS",
            "PATH", "DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "SWAYSOCK", "TMUX",
            "LAZYDB_DSN", "LAZYDB_AUDIT_DIR", "WLR_BACKENDS",
        ), "outside")
        with patch.dict(os.environ, inherited, clear=True):
            env = smoke.environment(self.home)
        self.assertNotIn("outside", env.values())
        self.assertEqual(env["WLR_BACKENDS"], "headless")
        for name in ("HOME", "TMPDIR", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR"):
            self.assertEqual(env[name], str(self.home))

    def test_only_one_private_display(self):
        display = self.home / "wayland-1"
        (self.home / "wayland-1.lock").touch()
        with self.assertRaises(RuntimeError):
            smoke.private_display(self.home)
        with socket.socket(socket.AF_UNIX) as first, socket.socket(socket.AF_UNIX) as second:
            first.bind(str(display))
            self.assertEqual(smoke.private_display(self.home), display)
            second.bind(str(self.home / "wayland-2"))
            with self.assertRaises(RuntimeError):
                smoke.private_display(self.home)
            display.rename(self.home / "hidden")
            display.symlink_to(self.home / "hidden")
            (self.home / "wayland-2").unlink()
            with self.assertRaises(RuntimeError):
                smoke.private_display(self.home)

    def test_stop_on_failure(self):
        options = dict(env=smoke.environment(self.home), cwd=self.home, stdin=subprocess.DEVNULL)
        with self.assertRaises(TimeoutError):
            with smoke.child(options, "sleep", "60") as proc:
                raise TimeoutError("simulated timeout")
        self.assertIsNotNone(proc.returncode)

    @patch("linux_terminal.subprocess.run")
    def test_exact_clipboard_bytes(self, run):
        value = "Belém".encode()
        options = dict(env=smoke.environment(self.home))
        for status, data, expected in [(0, value, True), (0, value + b"\n", False),
                                       (0, b"Belem", False), (1, value, False)]:
            run.return_value = subprocess.CompletedProcess([], status, stdout=data)
            self.assertEqual(smoke.clipboard_matches(options, "Belém"), expected)
