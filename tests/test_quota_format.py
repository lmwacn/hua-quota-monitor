import unittest
from datetime import datetime

from src.quota_format import (
    _account_title_suffix, _format_credit_menu_title, _format_limit_item,
    _format_plan_name, _format_reset_item,
)


class QuotaFormatTests(unittest.TestCase):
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
