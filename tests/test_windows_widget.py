import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from src.account_store import AccountStore
from src.quota_service import QuotaService
from src.usage_monitor import UsageMonitor
import main


class WindowsWidgetTests(unittest.TestCase):
    def test_refresh_records_history_and_falls_back_to_cache(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            auth = base / 'auth.json'
            auth.write_text(json.dumps({'tokens': {'access_token': 'test', 'account_id': 'test-id'}}))
            store = AccountStore(base / 'store', canonical_auth_path=auth)
            store.import_account('test', auth, make_current=True)
            service = QuotaService(auth_file=auth, base_url='https://example.com',
                monitor=UsageMonitor(base / 'store' / 'usage.sqlite3'), account_store=store)
            usage = {'rate_limit': {'primary_window': {'limit_window_seconds': 18000, 'used_percent': 18}}}
            with patch('src.quota_service.get_codex_usage', return_value=usage), patch('src.quota_service.get_codex_reset_credits', return_value={}):
                result = service.fetch_profile(store.get_current())
            self.assertEqual(result['usage'], usage)
            self.assertFalse(result['usage_cached'])
            self.assertTrue(service.current_history(result))
            with patch('src.quota_service.get_codex_usage', side_effect=RuntimeError('offline')), patch('src.quota_service.get_codex_reset_credits', return_value={}):
                result = service.fetch_profile(store.get_current())
            self.assertTrue(result['usage_cached'])
            self.assertEqual(result['usage'], usage)


class WindowsLauncherTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve() / "项目 & 工具"
        self.root.mkdir()
        for target, value in (("main.__file__", str(self.root / "main.py")), ("main.sys.platform", "win32")):
            mock = patch(target, value)
            mock.start()
            self.addCleanup(mock.stop)

    def launch(self, *args):
        parsed = main.build_parser().parse_args(["widget", *args])
        return parsed.func(parsed)

    @patch("main.subprocess.run")
    def test_passes_arguments_and_exit_code_to_native_app(self, run):
        executable = self.root / "dist" / "Tide.exe"
        executable.parent.mkdir()
        executable.touch()
        run.return_value.returncode = 7
        auth = str(self.root / "用户数据" / "auth.json")
        store = str(self.root / "测试目录")
        base = "http://127.0.0.1:47831"
        self.assertEqual(self.launch("--auth-file", auth, "--account-store", store,
                                     "--base-url", base, "--interval", "95"), 7)
        run.assert_called_once_with([str(executable), "--base-url", base, "--account-store", store,
                                     "--interval", "95s", "--auth-file", auth], check=False)

    @patch("main.subprocess.run")
    def test_prefers_adjacent_executable_and_leaves_default_auth_to_go(self, run):
        executable = self.root / "Tide.exe"
        executable.touch()
        (self.root / "dist").mkdir()
        (self.root / "dist" / "Tide.exe").touch()
        self.launch()
        args = run.call_args.args[0]
        self.assertEqual(args[0], str(executable))
        self.assertNotIn("--auth-file", args)
        self.assertIn("60s", args)

    @patch("main.sys.stderr", new_callable=io.StringIO)
    @patch("main.subprocess.run")
    def test_launch_errors_are_visible(self, run, stderr):
        self.assertEqual(self.launch(), 2)
        run.assert_not_called()
        self.assertIn("Tide.exe", stderr.getvalue())
        (self.root / "Tide.exe").touch()
        run.side_effect = OSError("denied")
        self.assertEqual(self.launch(), 1)
        self.assertIn("denied", stderr.getvalue())

    @patch("main.sys.platform", "darwin")
    @patch("main.sys.stderr", new_callable=io.StringIO)
    @patch("main.subprocess.run")
    def test_rejects_other_platforms(self, run, stderr):
        self.assertEqual(self.launch(), 2)
        self.assertIn("Windows", stderr.getvalue())
        run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
