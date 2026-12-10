import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from urllib.request import urlopen


class MenuServiceTests(unittest.TestCase):
    def test_dashboard_reuses_server_until_menu_exits(self):
        script = Path(__file__).resolve().parents[1] / "menu_services.py"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            with subprocess.Popen(
                [sys.executable, str(script), str(root / "auth.json"),
                 str(root / "store"), "http://127.0.0.1", "false"],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
            ) as service:
                try:
                    service.stdin.write("dashboard\ndashboard\n")
                    service.stdin.flush()
                    url = json.loads(service.stdout.readline())["url"]
                    self.assertEqual(json.loads(service.stdout.readline())["url"], url)
                    with urlopen(url, timeout=3) as page:
                        self.assertIn(b"<html", page.read())
                    with urlopen(url + "/api/accounts", timeout=3) as accounts:
                        self.assertEqual(json.load(accounts)["accounts"], [])
                finally:
                    service.stdin.close()
                    self.assertEqual(service.wait(timeout=5), 0)
