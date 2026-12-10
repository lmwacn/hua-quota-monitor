from __future__ import annotations

import unittest
import sys
from datetime import datetime
from pathlib import Path
from threading import Event
from types import SimpleNamespace
from unittest.mock import Mock, patch

from src.codex_widget import (
    _account_title_suffix,
    _credit_expiry_items,
    _format_account_summary,
    _format_credit_menu_title,
    _format_limit_item,
    _format_menubar_title,
    _format_plan_name,
    _format_reset_item,
    _is_valid_display_name,
    _is_valid_account_name,
    _profile_display_name,
    _suggest_display_name,
    _suggest_account_name,
    _run_menubar_impl,
)


class TemporaryJSONFlowTests(unittest.TestCase):
    def setUp(self) -> None:
        controllers = []

        class FakeNSObject:
            @classmethod
            def alloc(cls):
                instance = cls()
                instance.start = Mock()
                controllers.append(instance)
                return instance

            def init(self):
                return self

        self.workspace = Mock()
        self.running_app = Mock()
        self.running_app.processIdentifier.return_value = 100
        self.running_app.bundleURL.return_value.path.return_value = "/Applications/ChatGPT.app"
        self.timer = Mock()
        self.confirmation = Mock()
        self.confirmation.runModal.return_value = 1000
        modules = {
            "AppKit": SimpleNamespace(
                NSWorkspace=Mock(sharedWorkspace=lambda: self.workspace),
                NSRunningApplication=Mock(
                    runningApplicationsWithBundleIdentifier_=Mock(return_value=[self.running_app])
                ),
                NSAlert=Mock(),
                NSAlertFirstButtonReturn=1000,
            ),
            "objc": SimpleNamespace(python_method=lambda method: method),
            "Foundation": SimpleNamespace(
                NSObject=FakeNSObject, NSURL=Mock(), NSTimer=self.timer, NSUserDefaults=Mock(),
            ),
        }
        modules["AppKit"].NSAlert.alloc.return_value.init.return_value = self.confirmation
        with patch.dict(sys.modules, modules), patch("src.codex_widget.UsageMonitor"), patch(
            "src.codex_widget.QuotaService"
        ):
            _run_menubar_impl(
                auth_file=Path("unused/auth.json"), base_url="unused", interval=60,
                account_store=Mock(root=Path("unused")), sync_local_projects=False,
            )
        self.controller = controllers[0]
        self.controller._alert = Mock()
        self.controller.refreshAll_ = Mock()

    def test_temporary_result_reveals_file_without_adding_account(self) -> None:
        path = Path("/tmp/test-auth/auth.json")
        with patch("src.codex_widget.write_temporary_auth", return_value=path) as write:
            self.controller.finishWebAuthorization_(("临时授权", b"{}", None, None, True))
        write.assert_called_once_with(b"{}")
        self.workspace.selectFile_inFileViewerRootedAtPath_.assert_called_once_with(str(path), "")
        self.assertEqual(self.controller.account_store.mock_calls, [])
        self.controller.refreshAll_.assert_not_called()

    def test_cancelled_authorization_does_not_write_file(self) -> None:
        self.controller.web_auth_cancel = Event()
        self.controller.web_auth_cancel.set()
        with patch("src.codex_widget.write_temporary_auth") as write:
            self.controller.finishWebAuthorization_(("临时授权", b"{}", None, None, True))
        write.assert_not_called()
        self.workspace.selectFile_inFileViewerRootedAtPath_.assert_not_called()

    def test_switch_from_menu_keeps_desktop_running_without_project_sync(self) -> None:
        self.controller._switch_in_running_app = Mock()
        self.controller.switchAccount_(Mock(representedObject=lambda: "second"))
        self.controller._switch_in_running_app.assert_called_once_with(
            "second", 100, Path("/Applications/ChatGPT.app")
        )
        self.running_app.terminate.assert_not_called()
        self.workspace.openURL_.assert_not_called()

    def test_switch_from_menu_still_waits_for_exit_with_project_sync(self) -> None:
        self.controller.project_sync = Mock()
        self.controller._switch_in_running_app = Mock()
        self.controller.switchAccount_(Mock(representedObject=lambda: "second"))
        self.running_app.terminate.assert_called_once_with()
        self.timer.scheduledTimerWithTimeInterval_target_selector_userInfo_repeats_.assert_called_once_with(
            0.25, self.controller, "checkChatGPTExit:", None, True
        )
        self.controller._switch_in_running_app.assert_not_called()


class CodexWidgetFormattingTests(unittest.TestCase):
    def test_menubar_balance_can_be_hidden_without_hiding_quota_or_cache(self) -> None:
        usage = {
            "rate_limit": {"primary_window": {"used_percent": 45}},
            "credits": {"balance": "41585.54"},
        }
        self.assertEqual(
            _format_menubar_title(usage), "55% · 41,585.54 点（$1,663.42）"
        )
        self.assertEqual(_format_menubar_title(usage, False), "55%")
        self.assertEqual(_format_menubar_title(usage, False, True), "55%*")
        self.assertEqual(
            _format_menubar_title(usage, True, True),
            "55% · 41,585.54 点（$1,663.42）*",
        )

    def test_menubar_handles_missing_quota_and_nonpositive_balance(self) -> None:
        self.assertEqual(_format_menubar_title({}), "—")
        for balance in (None, "0", "-10", "invalid"):
            with self.subTest(balance=balance):
                self.assertEqual(
                    _format_menubar_title({"credits": {"balance": balance}}), "—"
                )

    def test_missing_usage_never_reports_full_remaining_quota(self) -> None:
        self.assertEqual(_account_title_suffix(None), " · 等待刷新")
        self.assertEqual(
            _account_title_suffix({"usage": {"rate_limit": {"primary_window": {}}}}),
            " · 额度暂无",
        )
        self.assertEqual(_format_limit_item("5 小时", {}), "5 小时：暂无")

    def test_remaining_quota_is_formatted_from_used_percent(self) -> None:
        snapshot = {
            "usage": {
                "rate_limit": {"primary_window": {"used_percent": 27.6}}
            }
        }
        self.assertEqual(_account_title_suffix(snapshot), " · 额度 剩余 72%")
        self.assertEqual(
            _format_limit_item("5 小时", {"used_percent": 27.6}),
            "5 小时：剩余 72%",
        )
        snapshot["usage_cached"] = True
        self.assertEqual(_account_title_suffix(snapshot), " · 额度 剩余 72% · 缓存")

    def test_account_title_uses_actual_window_duration(self) -> None:
        def snapshot(seconds: int) -> dict:
            return {
                "usage": {
                    "rate_limit": {
                        "primary_window": {
                            "used_percent": 53,
                            "limit_window_seconds": seconds,
                        }
                    }
                }
            }

        self.assertEqual(_account_title_suffix(snapshot(18_000)), " · 5 小时 剩余 47%")
        self.assertEqual(_account_title_suffix(snapshot(604_800)), " · 周额度 剩余 47%")
        self.assertEqual(
            _account_title_suffix(snapshot(2_592_000)), " · 月额度 剩余 47%"
        )

    def test_account_title_includes_subscription_level(self) -> None:
        snapshot = {
            "usage": {
                "plan_type": "pro",
                "rate_limit": {
                    "primary_window": {
                        "used_percent": 30,
                        "limit_window_seconds": 604_800,
                    }
                },
            }
        }
        self.assertEqual(
            _account_title_suffix(snapshot), " · Pro · 周额度 剩余 70%"
        )
        self.assertEqual(_format_plan_name("plus"), "Plus")
        self.assertEqual(_format_plan_name("Custom Plan"), "Custom Plan")
        self.assertEqual(_format_plan_name(None), "")

    def test_account_reset_item_includes_local_date_and_time(self) -> None:
        reset_at = datetime(2026, 9, 16, 19).timestamp()
        self.assertEqual(
            _format_reset_item({"reset_at": reset_at}),
            "重置时间：9月16日 19:00 重置",
        )

    def test_account_alias_suggestion_is_safe_and_unique(self) -> None:
        self.assertTrue(_is_valid_account_name("work-2"))
        self.assertFalse(_is_valid_account_name("工作账号"))
        self.assertFalse(_is_valid_account_name("../escape"))
        self.assertEqual(
            _suggest_account_name(Path("/tmp/work/auth.json"), {"work"}),
            "work-2",
        )
        self.assertEqual(
            _suggest_account_name(Path("/tmp/账号/auth.json"), set()),
            "account",
        )

    def test_display_name_accepts_chinese_but_rejects_controls(self) -> None:
        self.assertTrue(_is_valid_display_name("个人 Pro"))
        self.assertFalse(_is_valid_display_name(""))
        self.assertFalse(_is_valid_display_name("工作\n账号"))
        self.assertEqual(
            _profile_display_name({"name": "work", "display_name": "工作账号"}),
            "工作账号",
        )
        self.assertEqual(_profile_display_name({"name": "work"}), "work")
        self.assertEqual(_suggest_display_name(Path("/tmp/个人/auth.json")), "个人")

    def test_summary_merges_nickname_and_update_minute(self) -> None:
        updated = datetime(2026, 9, 1, 21, 1, 27)
        self.assertEqual(
            _format_account_summary("超哥", updated),
            "顶栏主账号：超哥（21:01）",
        )
        self.assertEqual(_format_account_summary("超哥"), "顶栏主账号：超哥")

    def test_reset_credit_count_is_merged_into_submenu_title(self) -> None:
        self.assertEqual(
            _format_credit_menu_title(0, [], True),
            "重置卡到期时间（0 张）",
        )
        self.assertEqual(
            _format_credit_menu_title(None, [{}, {}], True),
            "重置卡到期时间（2 张）",
        )
        self.assertEqual(
            _format_credit_menu_title(None, [], False),
            "重置卡到期时间（暂时无法获取）",
        )

    def test_credit_expiry_items_are_sorted_and_handle_missing_data(self) -> None:
        credits = [
            {"title": "Later", "expires_at": "2026-10-05T10:00:00Z"},
            {"title": "Sooner", "expires_at": "2026-10-04T10:00:00Z"},
            {"title": "Unknown"},
        ]
        items = _credit_expiry_items(credits, True)
        self.assertEqual(len(items), 2)
        self.assertTrue(items[0].startswith("1. Sooner · "))
        self.assertTrue(items[1].startswith("2. Later · "))
        self.assertEqual(_credit_expiry_items([], True), ["暂无可用重置卡"])
        self.assertEqual(_credit_expiry_items([], False), ["暂时无法获取到期时间"])


if __name__ == "__main__":
    unittest.main()
