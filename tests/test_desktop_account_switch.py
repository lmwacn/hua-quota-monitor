from __future__ import annotations

import json
import signal
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, patch

from src.account_store import AccountStore
from src.desktop_account_switch import (
    DesktopReloadError,
    _desktop_servers,
    _has_open_turn,
    switch_running_desktop,
)
from test_account_store import _auth


class DesktopAccountSwitchTests(unittest.TestCase):
    def setUp(self) -> None:
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.bundle = self.root / "ChatGPT.app"
        self.canonical = self.root / "codex" / "auth.json"
        self.store = AccountStore(root=self.root / "accounts", canonical_auth_path=self.canonical)
        for name in ("first", "second"):
            source = self.root / f"{name}.json"
            source.write_bytes(_auth(name, f"{name}@example.com", f"token-{name}"))
            self.store.import_account(name, source)
        self.store.activate("first")

    def test_only_the_desktop_app_servers_for_this_home_are_selected(self) -> None:
        executable = self.bundle / "Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
        lines = [
            f"30 1 501 Thu Dec 10 09:00:00 2026 {self.bundle}/Contents/MacOS/ChatGPT",
            f"31 30 501 Thu Dec 10 09:00:00 2026 {self.bundle}/Contents/Helpers/Codex Helper",
        ]
        for pid, parent in ((32, 31), (33, 30), (34, 30), (35, 1), (36, 30)):
            lines.append(f"{pid} {parent} 501 Thu Dec 10 09:00:00 2026 {executable}")
        env = [f"CODEX_HOME={self.canonical.parent}".encode()]
        argv = {
            32: ([b"-c", b"features.code_mode_host=true", b"app-server"], env),
            33: ([b"app-server", b"--listen", b"stdio://"], env),
            34: ([b"exec-server"], env),
            36: ([b"app-server"], [b"CODEX_HOME=/tmp/another-home"]),
        }
        with patch("src.desktop_account_switch.os.getuid", return_value=501, create=True), patch(
            "src.desktop_account_switch.subprocess.run",
            return_value=SimpleNamespace(stdout="\n".join(lines)),
        ), patch("src.desktop_account_switch._process_arguments", side_effect=argv.__getitem__):
            servers = _desktop_servers(30, self.bundle, self.canonical.parent)
        self.assertEqual(servers, {(32, "Thu Dec 10 09:00:00 2026")})

    def test_waits_for_replacement_after_writing_selected_account(self) -> None:
        old, new = {(32, "old")}, {(38, "new")}

        def signal_server(pid: int, sig: signal.Signals) -> None:
            self.assertEqual((pid, sig), (32, signal.SIGTERM))
            self.assertEqual(self.store.detect_active_name(), "second")

        end = Mock(side_effect=signal_server)
        with patch(
            "src.desktop_account_switch._desktop_servers", side_effect=[old, old, old, set(), new]
        ), patch("src.desktop_account_switch._server_busy", return_value=False), patch(
            "src.desktop_account_switch.os.kill", end
        ), patch("src.desktop_account_switch.sleep"):
            switch_running_desktop(30, self.bundle, self.store, "second")
        end.assert_called_once()
        self.assertEqual(self.store.get_current().name, "second")
        self.assertEqual(
            self.store.get_account("first").auth_path.read_bytes(),
            (self.root / "first.json").read_bytes(),
        )

    def test_running_turn_preserves_login_and_process(self) -> None:
        with patch(
            "src.desktop_account_switch._desktop_servers", return_value={(32, "old")}
        ), patch("src.desktop_account_switch._server_busy", return_value=True), patch(
            "src.desktop_account_switch.os.kill"
        ) as end:
            with self.assertRaisesRegex(RuntimeError, "还有任务在运行"):
                switch_running_desktop(30, self.bundle, self.store, "second")
        end.assert_not_called()
        self.assertEqual(self.store.detect_active_name(), "first")

    def test_missing_replacement_reports_that_login_was_written(self) -> None:
        old = {(32, "old")}
        with patch(
            "src.desktop_account_switch._desktop_servers", return_value=old
        ), patch("src.desktop_account_switch._server_busy", return_value=False), patch(
            "src.desktop_account_switch.os.kill"
        ), patch("src.desktop_account_switch.monotonic", side_effect=[0, 11]):
            with self.assertRaises(DesktopReloadError):
                switch_running_desktop(30, self.bundle, self.store, "second")
        self.assertEqual(self.store.detect_active_name(), "second")

    def test_busy_turn_is_detected_across_large_logs_and_nested_completion(self) -> None:
        def event(kind: str, turn: str = "root") -> str:
            return json.dumps({
                "type": "event_msg",
                "payload": {"type": kind, "turn_id": turn, "root_turn_id": "root"},
            })

        path = self.root / "rollout-test.jsonl"
        with path.open("w") as log:
            print(event("task_started"), file=log)
            print(json.dumps({"type": "response_item", "payload": "x" * 600_000}), file=log)
            print(event("task_complete", "nested"), file=log)
        self.assertTrue(_has_open_turn(path))
        with path.open("a") as log:
            print(event("turn_aborted"), file=log)
        self.assertFalse(_has_open_turn(path))
