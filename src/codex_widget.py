from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor, as_completed
from datetime import datetime
from decimal import Decimal, InvalidOperation, ROUND_HALF_UP
from pathlib import Path
import re
from shlex import quote
import tempfile
from threading import Event, Thread
from time import monotonic
from typing import Any

from src.dashboard_server import DEFAULT_DASHBOARD_PORT, create_dashboard_server
from src.desktop_account_switch import DesktopReloadError, switch_running_desktop
from src.local_project_sync import LocalProjectSync
from src.quota_service import QuotaService
from src.rate_windows import rate_limit_windows
from src.usage_monitor import UsageMonitor
from src.web_auth import WebAuthCancelledError, login_with_chatgpt, write_temporary_auth


def run_menubar(
    *,
    auth_file: Path,
    base_url: str,
    interval: int,
    width: int,
    height: int,
    alpha: float,
    account_store: Any | None = None,
    sync_local_projects: bool = False,
) -> int:
    """Run the native macOS menu-bar quota item."""
    return _run_menubar_impl(
        auth_file=auth_file,
        base_url=base_url,
        interval=interval,
        account_store=account_store,
        sync_local_projects=sync_local_projects,
    )


def _run_menubar_impl(
    *, auth_file: Path, base_url: str, interval: int, account_store: Any | None,
    sync_local_projects: bool,
) -> int:
    try:
        import AppKit
        import objc
        from Foundation import NSURL, NSObject, NSTimer, NSUserDefaults
    except ImportError:
        print("菜单栏模式需要 PyObjC，请使用项目 .venv 启动。")
        return 2

    class MultiAccountController(NSObject):
        def start(self) -> None:
            app = AppKit.NSApplication.sharedApplication()
            app.setActivationPolicy_(AppKit.NSApplicationActivationPolicyAccessory)
            self.status_item = AppKit.NSStatusBar.systemStatusBar().statusItemWithLength_(
                AppKit.NSVariableStatusItemLength
            )
            button = self.status_item.button()
            icon = AppKit.NSImage.alloc().initWithContentsOfFile_(_menubar_icon_path())
            if icon is not None:
                icon.setSize_(AppKit.NSMakeSize(18, 18))
                icon.setTemplate_(True)
                button.setImage_(icon)
            button.setTitle_("…")
            self.menu = AppKit.NSMenu.alloc().init()
            self.summary_items = {}
            for key, title in (
                ("account", "顶栏主账号：加载中"),
                ("main", "额度：刷新中"),
                ("main_reset", "重置时间：刷新中"),
                ("balance", "点数：刷新中"),
            ):
                self.summary_items[key] = self._info(self.menu, title)
            self.menu.addItem_(AppKit.NSMenuItem.separatorItem())
            self.credit_menu = AppKit.NSMenu.alloc().init()
            self.credit_root = AppKit.NSMenuItem.alloc().initWithTitle_action_keyEquivalent_(
                "重置卡到期时间（刷新中）", None, ""
            )
            self.credit_root.setSubmenu_(self.credit_menu)
            self.menu.addItem_(self.credit_root)
            self.accounts_menu = AppKit.NSMenu.alloc().init()
            accounts_root = AppKit.NSMenuItem.alloc().initWithTitle_action_keyEquivalent_(
                "账号监控", None, ""
            )
            accounts_root.setSubmenu_(self.accounts_menu)
            self.menu.addItem_(accounts_root)
            self._info(self.accounts_menu, "账号列表：加载中")
            self.menu.addItem_(AppKit.NSMenuItem.separatorItem())
            self._action(self.menu, "刷新所有账号", "refreshAll:")
            self._action(self.menu, "打开额度趋势面板", "openDashboard:")
            self.balance_toggle = self._action(
                self.menu, "菜单栏显示点数", "toggleMenubarBalance:"
            )
            self.balance_toggle.setState_(int(self.show_menubar_balance))
            self._action(self.menu, "退出", "quit:")
            self.status_item.setMenu_(self.menu)
            if self.project_sync is not None:
                Thread(
                    target=self.project_sync.watch, args=(self.project_sync_stop,),
                    name="codex-local-project-sync", daemon=True,
                ).start()
            self.refreshAll_(None)
            self.timer = NSTimer.scheduledTimerWithTimeInterval_target_selector_userInfo_repeats_(
                self.interval, self, "automaticRefresh:", None, True
            )
            app.run()

        @objc.python_method
        def _info(self, menu: Any, title: str) -> Any:
            item = AppKit.NSMenuItem.alloc().initWithTitle_action_keyEquivalent_(title, None, "")
            item.setTarget_(self)
            item.setAction_("noop:")
            menu.addItem_(item)
            return item

        @objc.python_method
        def _action(self, menu: Any, title: str, selector: str, value: Any = None) -> Any:
            item = AppKit.NSMenuItem.alloc().initWithTitle_action_keyEquivalent_(title, selector, "")
            item.setTarget_(self)
            if value is not None:
                item.setRepresentedObject_(value)
            menu.addItem_(item)
            return item

        def automaticRefresh_(self, sender: Any) -> None:
            self._start_refresh(monotonic() - self.last_all_refresh >= self.all_interval)

        def refreshCurrent_(self, sender: Any) -> None:
            self._start_refresh(False)

        def refreshAll_(self, sender: Any) -> None:
            self._start_refresh(True)

        def toggleMenubarBalance_(self, sender: Any) -> None:
            self.show_menubar_balance = not self.show_menubar_balance
            self.preferences.setBool_forKey_(
                self.show_menubar_balance, "huaQuotaShowMenubarBalance"
            )
            self.balance_toggle.setState_(int(self.show_menubar_balance))
            current = self.results.get(self.selected_name)
            if current is not None and current["usage"] is not None:
                self.status_item.button().setTitle_(
                    _format_menubar_title(
                        current["usage"], self.show_menubar_balance,
                        current.get("usage_cached", False),
                    )
                )

        def openDashboard_(self, sender: Any) -> None:
            if self.dashboard_server is None:
                try:
                    server, url = create_dashboard_server(
                        host="127.0.0.1",
                        port=DEFAULT_DASHBOARD_PORT,
                        auth_file=self.auth_file,
                        base_url=self.base_url,
                        store_dir=self.monitor_root,
                    )
                except Exception as exc:
                    self._alert("无法启动趋势面板", str(exc))
                    return
                self.dashboard_server = server
                self.dashboard_url = url
                Thread(
                    target=server.serve_forever,
                    name="codex-dashboard",
                    daemon=True,
                ).start()
            target = NSURL.URLWithString_(self.dashboard_url)
            if target is None or not AppKit.NSWorkspace.sharedWorkspace().openURL_(target):
                self._alert("无法打开趋势面板", self.dashboard_url)

        @objc.python_method
        def _start_refresh(self, all_accounts: bool) -> None:
            if self.refreshing:
                if all_accounts:
                    self.pending_refresh_all = True
                return
            if all_accounts:
                self.pending_refresh_all = False
            self.refreshing = True
            Thread(
                target=self._fetch,
                args=(all_accounts,),
                name="codex-accounts-refresh",
                daemon=True,
            ).start()

        @objc.python_method
        def _profiles(self) -> tuple[list[Any], str | None, str | None]:
            # Codex may rotate tokens in ~/.codex/auth.json at any time. Persist
            # the latest known credential before reading managed profiles so a
            # later account switch cannot restore a stale token.
            try:
                return self.quota_service.profiles(sync_canonical=True)
            except Exception as exc:
                # A temporarily unreadable canonical file should not prevent
                # monitoring the last valid credentials stored for each account.
                print(f"当前账号凭据自动同步失败：{exc}")
                return self.quota_service.profiles(sync_canonical=False)

        @objc.python_method
        def _fetch_profile(self, profile: Any, active_name: str | None) -> dict[str, Any]:
            return self.quota_service.fetch_profile(
                profile,
                active_name=active_name,
            )

        @objc.python_method
        def _fetch(self, all_accounts: bool) -> None:
            try:
                profiles, selected, active = self._profiles()
                targets = profiles if all_accounts else [
                    p for p in profiles if str(_profile_value(p, "name")) == selected
                ]
                if not targets and profiles:
                    targets, selected = [profiles[0]], str(_profile_value(profiles[0], "name"))
                fetched = {}
                with ThreadPoolExecutor(max_workers=3, thread_name_prefix="codex-account") as pool:
                    futures = {
                        pool.submit(self._fetch_profile, profile, active): profile
                        for profile in targets
                    }
                    for future in as_completed(futures):
                        profile = futures[future]
                        name = str(_profile_value(profile, "name") or "未命名账号")
                        try:
                            fetched[name] = future.result()
                        except Exception as exc:
                            fetched[name] = {
                                "profile": profile, "usage": None, "reset": None,
                                "error": str(exc), "updated": datetime.now(),
                            }
                payload = (profiles, selected, active, fetched, all_accounts, None)
            except Exception as exc:
                payload = ([], None, None, {}, all_accounts, str(exc))
            self.performSelectorOnMainThread_withObject_waitUntilDone_(
                "finishRefresh:", payload, False
            )

        def finishRefresh_(self, payload: tuple[Any, ...]) -> None:
            self.refreshing = False
            profiles, selected, active, fetched, all_accounts, fatal = payload
            if fatal:
                print(f"菜单栏刷新失败：{fatal}")
                self._set_failed_summary()
                self._run_pending_refresh()
                return
            self.selected_name = selected
            self.active_name = active
            selected_profile = next(
                (
                    profile
                    for profile in profiles
                    if str(_profile_value(profile, "name")) == selected
                ),
                None,
            )
            selected_display_name = (
                _profile_display_name(selected_profile) if selected_profile else None
            )
            self.results.update(fetched)
            if all_accounts:
                names = {str(_profile_value(p, "name")) for p in profiles}
                self.results = {k: v for k, v in self.results.items() if k in names}
                self.last_all_refresh = monotonic()
            self._build_accounts_menu(profiles)
            current = self.results.get(selected) if selected else None
            self.summary_items["account"].setTitle_(
                _format_account_summary(
                    selected_display_name or "未选择",
                    current.get("updated") if current else None,
                )
            )
            if current is None or current["usage"] is None:
                self._set_failed_summary()
            else:
                self._set_summary(selected_display_name or selected, current)
            self._run_pending_refresh()

        @objc.python_method
        def _run_pending_refresh(self) -> None:
            if not self.pending_refresh_all:
                return
            self.pending_refresh_all = False
            self._start_refresh(True)

        @objc.python_method
        def _set_failed_summary(self) -> None:
            for key in ("main", "main_reset", "balance"):
                self.summary_items[key].setTitle_(f"{self.summary_items[key].title().split('：')[0]}：查询失败")
            self.credit_root.setTitle_("重置卡到期时间（查询失败）")
            self.status_item.button().setTitle_("!")

        @objc.python_method
        def _set_summary(self, name: str, item: dict[str, Any]) -> None:
            usage, reset = item["usage"], item["reset"]
            windows = rate_limit_windows(usage.get("rate_limit") or {})
            window_label, primary = windows[0] if windows else ("额度", {})
            self.summary_items["account"].setTitle_(
                _format_account_summary(name, _usage_observed_datetime(item))
            )
            limit_title = _format_limit_item(window_label, primary)
            if item.get("usage_cached"):
                limit_title += f" · 缓存 {_format_cache_age(item.get('usage_observed_at'))}"
            self.summary_items["main"].setTitle_(limit_title)
            self.summary_items["main_reset"].setTitle_(_format_reset_item(primary))
            balance = (usage.get("credits") or {}).get("balance")
            positive = _has_positive_balance(balance)
            self.summary_items["balance"].setHidden_(not positive)
            if positive:
                self.summary_items["balance"].setTitle_(
                    f"点数：{_format_balance(balance)}（余额：{_format_balance_usd(balance)}）"
                )
            credits = reset.get("credits") or [] if reset else []
            count = (usage.get("rate_limit_reset_credits") or {}).get("available_count")
            self.credit_root.setTitle_(
                _format_credit_menu_title(count, credits, reset is not None)
            )
            self._build_credit_menu(self.credit_menu, credits, reset is not None)
            self.status_item.button().setTitle_(
                _format_menubar_title(
                    usage, self.show_menubar_balance, item.get("usage_cached", False)
                )
            )

        @objc.python_method
        def _build_credit_menu(
            self, menu: Any, credits: list[dict[str, Any]], reset_loaded: bool
        ) -> None:
            menu.removeAllItems()
            for title in _credit_expiry_items(credits, reset_loaded):
                self._info(menu, title)

        @objc.python_method
        def _build_accounts_menu(self, profiles: list[Any]) -> None:
            self.accounts_menu.removeAllItems()
            if not profiles:
                self._info(self.accounts_menu, "暂无账号")
            for profile in profiles:
                name = str(_profile_value(profile, "name") or "未命名账号")
                display_name = _profile_display_name(profile)
                result = self.results.get(name)
                root = AppKit.NSMenuItem.alloc().initWithTitle_action_keyEquivalent_(
                    ("✓ " if name == self.active_name else "")
                    + display_name + _account_title_suffix(result), None, ""
                )
                submenu = AppKit.NSMenu.alloc().init()
                self._account_details(submenu, result)
                submenu.addItem_(AppKit.NSMenuItem.separatorItem())
                if name == self.selected_name:
                    self._info(submenu, "顶栏主账号")
                elif self.account_store is not None:
                    self._action(
                        submenu, "设为顶栏主账号", "setMainAccount:", name
                    )
                if name == self.active_name:
                    self._info(submenu, "ChatGPT 当前账号")
                elif self.account_store is not None:
                    title = (
                        "切换到此账号并重启 ChatGPT" if self.project_sync is not None
                        else "切换 ChatGPT 登录账号"
                    )
                    self._action(
                        submenu, title, "switchAccount:", name
                    )
                if self.account_store is not None:
                    self._action(
                        submenu, "打开账号 JSON 所在位置", "revealAccountJSON:", name
                    )
                    self._action(submenu, "重新授权…", "reauthorizeAccount:", name)
                    self._action(submenu, "重命名账号…", "renameAccount:", name)
                    self._action(submenu, "删除账号…", "deleteAccount:", name)
                root.setSubmenu_(submenu)
                self.accounts_menu.addItem_(root)

            if self.account_store is not None:
                self.accounts_menu.addItem_(AppKit.NSMenuItem.separatorItem())
                self._action(self.accounts_menu, "添加当前账号…", "addCurrentAccount:")
                self._action(
                    self.accounts_menu,
                    "网页登录添加账号…",
                    "webAuthorizeAccount:",
                )
                self._action(
                    self.accounts_menu,
                    "网页登录生成临时 JSON…",
                    "webAuthorizeTemporaryJSON:",
                )
                self._action(
                    self.accounts_menu,
                    "从 auth.json 导入…",
                    "importAuthFile:",
                )
                self.accounts_menu.addItem_(AppKit.NSMenuItem.separatorItem())
                self._action(
                    self.accounts_menu,
                    "打开账号存储目录",
                    "openAccountStore:",
                )

        def setMainAccount_(self, sender: Any) -> None:
            name = str(sender.representedObject())
            try:
                self.account_store.set_current(name)
            except Exception as exc:
                self._alert("设置失败", str(exc))
                return
            self.refreshCurrent_(None)

        def renameAccount_(self, sender: Any) -> None:
            name = str(sender.representedObject())
            try:
                profile = self.account_store.get_account(name)
            except Exception as exc:
                self._alert("无法读取账号", str(exc))
                return
            display_name = self._prompt_display_name(_profile_display_name(profile))
            if display_name is None:
                return
            try:
                self.account_store.set_display_name(name, display_name)
            except Exception as exc:
                self._alert("重命名失败", str(exc))
                return
            self.refreshAll_(None)

        def deleteAccount_(self, sender: Any) -> None:
            name = str(sender.representedObject())
            try:
                profile = self.account_store.get_account(name)
            except Exception as exc:
                self._alert("无法读取账号", str(exc))
                return
            display_name = _profile_display_name(profile)
            alert = AppKit.NSAlert.alloc().init()
            alert.setMessageText_(f"删除监控账号“{display_name}”？")
            alert.setInformativeText_(
                "将删除此工具保存的本地账号凭据和显示名称；额度历史记录会保留。"
                "不会退出或切换 Codex 当前登录。"
            )
            alert.addButtonWithTitle_("删除账号")
            alert.addButtonWithTitle_("取消")
            if alert.runModal() != AppKit.NSAlertFirstButtonReturn:
                return
            try:
                self.account_store.delete_account(name)
            except Exception as exc:
                self._alert("删除账号失败", str(exc))
                return
            self.results.pop(name, None)
            self.refreshAll_(None)

        @objc.python_method
        def _account_details(self, menu: Any, result: dict[str, Any] | None) -> None:
            if result is None:
                self._info(menu, "额度：等待刷新")
                return
            usage = result["usage"]
            if usage is None:
                self._info(menu, "状态：登录态已失效或查询失败")
                self._info(menu, _short_error(result["error"] or "未知错误"))
                return
            if result.get("usage_cached"):
                self._info(
                    menu,
                    f"状态：使用 {_format_cache_age(result.get('usage_observed_at'))} 的缓存",
                )
                if result.get("error"):
                    detail = (
                        "网络暂时异常，本次额度未更新"
                        if result.get("usage_error_transient")
                        else _short_error(result["error"])
                    )
                    self._info(menu, detail)
            rate = usage.get("rate_limit") or {}
            plan = _format_plan_name(usage.get("plan_type") or usage.get("plan"))
            self._info(menu, f"计划：{plan or '未知'}")
            windows = rate_limit_windows(rate)
            if windows:
                for label, window in windows:
                    self._info(menu, _format_limit_item(label, window))
                self._info(menu, _format_reset_item(windows[0][1]))
            else:
                self._info(menu, "额度：暂无")
            balance = (usage.get("credits") or {}).get("balance")
            if _has_positive_balance(balance):
                self._info(menu, f"点数：{_format_balance(balance)}（{_format_balance_usd(balance)}）")
            reset = result["reset"]
            credits = reset.get("credits") or [] if reset else []
            count = (usage.get("rate_limit_reset_credits") or {}).get("available_count")
            credit_menu = AppKit.NSMenu.alloc().init()
            credit_root = AppKit.NSMenuItem.alloc().initWithTitle_action_keyEquivalent_(
                _format_credit_menu_title(count, credits, reset is not None), None, ""
            )
            credit_root.setSubmenu_(credit_menu)
            menu.addItem_(credit_root)
            self._build_credit_menu(credit_menu, credits, reset is not None)
            self._info(menu, f"更新：{result['updated'].strftime('%H:%M:%S')}")

        def switchAccount_(self, sender: Any) -> None:
            if self.switch_in_progress:
                return
            name = str(sender.representedObject())
            try:
                display_name = _profile_display_name(self.account_store.get_account(name))
            except Exception:
                display_name = name
            restart_app = self.project_sync is not None
            alert = AppKit.NSAlert.alloc().init()
            if restart_app:
                alert.setMessageText_(f"切换到“{display_name}”并重启 ChatGPT？")
                alert.setInformativeText_("ChatGPT 将正常退出并同步本地项目，然后重新打开。")
            else:
                alert.setMessageText_(f"切换 ChatGPT 登录到“{display_name}”？")
                alert.setInformativeText_("已打开的窗口会保留，Codex 将短暂断开并重新连接。")
            alert.addButtonWithTitle_("切换并重启" if restart_app else "切换")
            alert.addButtonWithTitle_("取消")
            if alert.runModal() != AppKit.NSAlertFirstButtonReturn:
                return
            self.switch_in_progress = True
            self.switch_name = name
            running = list(AppKit.NSRunningApplication.runningApplicationsWithBundleIdentifier_(
                "com.openai.codex"
            ))
            if not running:
                self._activate_in_background(name)
                return
            if not restart_app:
                bundle_url = running[0].bundleURL()
                if len(running) != 1 or bundle_url is None:
                    self.switch_in_progress = False
                    self._alert("切换已取消", "无法唯一识别 ChatGPT 桌面应用。")
                    return
                self._switch_in_running_app(
                    name, int(running[0].processIdentifier()), Path(str(bundle_url.path()))
                )
                return
            for application in running:
                application.terminate()
            self.switch_deadline = monotonic() + 10
            self.switch_timer = NSTimer.scheduledTimerWithTimeInterval_target_selector_userInfo_repeats_(
                0.25, self, "checkChatGPTExit:", None, True
            )

        def addCurrentAccount_(self, sender: Any) -> None:
            if self.account_store is None:
                self._alert("无法添加账号", "当前未启用多账号存储。")
                return
            source = Path(self.account_store.canonical_auth_path)
            if not source.is_file():
                self._alert(
                    "未找到当前授权",
                    "请先在 ChatGPT/Codex 中完成登录，再添加当前账号。",
                )
                return
            try:
                active_name = self.account_store.detect_active_name()
            except Exception:
                self._alert("无法识别当前账号", "请检查账号存储目录的访问权限。")
                return
            if active_name:
                try:
                    active_display_name = _profile_display_name(
                        self.account_store.get_account(active_name)
                    )
                except Exception:
                    active_display_name = active_name
                alert = AppKit.NSAlert.alloc().init()
                alert.setMessageText_(f"当前账号已保存为“{active_display_name}”")
                alert.setInformativeText_("是否使用最新的 ChatGPT 授权更新该账号？")
                alert.addButtonWithTitle_("更新凭据")
                alert.addButtonWithTitle_("取消")
                if alert.runModal() != AppKit.NSAlertFirstButtonReturn:
                    return
                try:
                    self.account_store.snapshot_canonical()
                except Exception:
                    self._alert("更新凭据失败", "请检查认证文件和存储目录权限。")
                    return
                self._alert("凭据已更新", f"已保存“{active_display_name}”的最新 ChatGPT 授权。")
                self.refreshAll_(None)
                return
            self._import_account_source(source)

        def reauthorizeAccount_(self, sender: Any) -> None:
            if self.account_store is None:
                self._alert("无法重新授权", "当前未启用多账号存储。")
                return
            if self.web_auth_in_progress:
                self._show_web_authorization()
                return
            name = str(sender.representedObject())
            try:
                profile = self.account_store.get_account(name)
            except Exception as exc:
                self._alert("无法读取账号", str(exc))
                return
            display_name = _profile_display_name(profile)
            alert = AppKit.NSAlert.alloc().init()
            alert.setMessageText_(f"重新授权“{display_name}”")
            identity = profile.email or "原账号"
            alert.setInformativeText_(
                f"将生成 Codex 官方登录链接，请使用 {identity} 登录。"
                "成功后更新此账号的凭据，保留名称、主账号设置和历史记录；"
                "若此账号是客户端当前账号，也会同步更新客户端凭据。"
                "登录其他账号时不会覆盖原凭据。"
            )
            alert.addButtonWithTitle_("获取授权链接")
            alert.addButtonWithTitle_("取消")
            if alert.runModal() != AppKit.NSAlertFirstButtonReturn:
                return
            self._start_web_authorization(display_name, name)

        def webAuthorizeAccount_(self, sender: Any) -> None:
            if self.account_store is None:
                self._alert("无法网页授权", "当前未启用多账号存储。")
                return
            if self.web_auth_in_progress:
                self._show_web_authorization()
                return
            display_name = self._prompt_display_name("新账号")
            if display_name is None:
                return
            alert = AppKit.NSAlert.alloc().init()
            alert.setMessageText_("在浏览器中授权 ChatGPT")
            alert.setInformativeText_(
                "将生成 Codex 官方登录链接。请确认浏览器中选择的是你想添加的账号；"
                "授权期间不会替换当前 ChatGPT 账号。"
            )
            alert.addButtonWithTitle_("获取授权链接")
            alert.addButtonWithTitle_("取消")
            if alert.runModal() != AppKit.NSAlertFirstButtonReturn:
                return
            self._start_web_authorization(display_name)

        def webAuthorizeTemporaryJSON_(self, sender: Any) -> None:
            if self.web_auth_in_progress:
                self._show_web_authorization()
                return
            self._start_web_authorization("临时授权", temporary_only=True)

        @objc.python_method
        def _start_web_authorization(
            self, display_name: str, target_name: str | None = None,
            *, temporary_only: bool = False,
        ) -> None:
            self.web_auth_in_progress = True
            self.web_auth_url = None
            self.web_auth_cancel = Event()
            Thread(
                target=self._run_web_authorization,
                args=(display_name, target_name, temporary_only),
                name="codex-web-authorization",
                daemon=True,
            ).start()

        @objc.python_method
        def _run_web_authorization(
            self, display_name: str, target_name: str | None = None,
            temporary_only: bool = False,
        ) -> None:
            credential = None
            error = None
            try:
                credential = login_with_chatgpt(
                    timeout=600,
                    cancel_event=self.web_auth_cancel,
                    on_authorization_url=lambda url: self.performSelectorOnMainThread_withObject_waitUntilDone_(
                        "webAuthorizationReady:", url, False
                    ),
                )
            except WebAuthCancelledError:
                pass
            except Exception as exc:
                error = str(exc)
            self.performSelectorOnMainThread_withObject_waitUntilDone_(
                "finishWebAuthorization:",
                (display_name, credential, error, target_name, temporary_only), False
            )

        def webAuthorizationReady_(self, url: str) -> None:
            if not self.web_auth_in_progress or self.web_auth_cancel.is_set():
                return
            self.web_auth_url = str(url)
            if self.web_auth_alert is not None:
                self.web_auth_alert.setMessageText_("正在等待授权")
                for button in list(self.web_auth_alert.buttons())[:2]:
                    button.setEnabled_(True)
                return
            self._show_web_authorization()

        @objc.python_method
        def _show_web_authorization(self) -> None:
            alert = AppKit.NSAlert.alloc().init()
            alert.setMessageText_("正在等待授权" if self.web_auth_url else "正在准备授权链接")
            alert.setInformativeText_(
                "可复制链接到你选择的浏览器登录，或在默认浏览器打开。"
                "关闭此提示后，可再次点击网页授权入口查看操作。"
            )
            copy_button = alert.addButtonWithTitle_("复制链接")
            open_button = alert.addButtonWithTitle_("打开默认浏览器")
            alert.addButtonWithTitle_("取消授权")
            alert.addButtonWithTitle_("稍后处理")
            copy_button.setEnabled_(bool(self.web_auth_url))
            open_button.setEnabled_(bool(self.web_auth_url))
            self.web_auth_alert = alert
            response = alert.runModal()
            self.web_auth_alert = None
            if not self.web_auth_in_progress:
                return
            if response == AppKit.NSAlertFirstButtonReturn and self.web_auth_url:
                pasteboard = AppKit.NSPasteboard.generalPasteboard()
                pasteboard.clearContents()
                pasteboard.setString_forType_(self.web_auth_url, AppKit.NSPasteboardTypeString)
            elif response == AppKit.NSAlertFirstButtonReturn + 1 and self.web_auth_url:
                target = NSURL.URLWithString_(self.web_auth_url)
                if not AppKit.NSWorkspace.sharedWorkspace().openURL_(target):
                    self._alert("无法打开浏览器", "请重新打开授权提示并复制链接。")
            elif response == AppKit.NSAlertFirstButtonReturn + 2:
                self.web_auth_cancel.set()
                self.web_auth_url = None

        @objc.python_method
        def _save_web_account(self, display_name: str, credential: bytes) -> str:
            temporary_path = None
            try:
                existing = {
                    str(_profile_value(profile, "name"))
                    for profile in self.account_store.list_accounts()
                }
                name = _suggest_account_name(Path(f"{display_name}.json"), existing)
                with tempfile.NamedTemporaryFile(
                    mode="wb",
                    prefix=".web-auth-",
                    suffix=".json",
                    dir=self.account_store.root,
                    delete=False,
                ) as handle:
                    handle.write(credential)
                    handle.flush()
                    temporary_path = Path(handle.name)
                had_current = self.account_store.get_current() is not None
                self.account_store.import_account(
                    name,
                    temporary_path,
                    display_name=display_name,
                    make_current=not had_current,
                )
                return name
            finally:
                if temporary_path is not None:
                    temporary_path.unlink(missing_ok=True)

        def finishWebAuthorization_(self, payload: Any) -> None:
            display_name, credential, error, target_name, temporary_only = payload
            if self.web_auth_alert is not None:
                AppKit.NSApplication.sharedApplication().abortModal()
                self.web_auth_alert = None
                self.performSelector_withObject_afterDelay_("finishWebAuthorization:", payload, 0)
                return
            cancelled = self.web_auth_cancel.is_set()
            self.web_auth_in_progress = False
            self.web_auth_url = None
            if cancelled:
                return
            if error:
                self._alert("网页授权失败", error)
                return
            if temporary_only:
                try:
                    auth_path = write_temporary_auth(credential)
                except Exception as exc:
                    self._alert("生成临时 JSON 失败", str(exc))
                    return
                try:
                    opened = AppKit.NSWorkspace.sharedWorkspace().selectFile_inFileViewerRootedAtPath_(
                        str(auth_path), ""
                    )
                except Exception:
                    opened = False
                if not opened:
                    self._alert("临时 JSON 已生成", f"请手动打开文件所在目录：\n{auth_path}")
                return
            try:
                if target_name is not None:
                    self.account_store.reauthorize_account(target_name, credential)
                else:
                    self._save_web_account(display_name, credential)
            except Exception as exc:
                self._alert("保存授权失败", str(exc))
                return
            self._alert(
                "授权已更新" if target_name is not None else "账号已添加",
                f"已通过 ChatGPT 网页授权并安全保存“{display_name}”的凭据。",
            )
            self.refreshAll_(None)

        def importAuthFile_(self, sender: Any) -> None:
            if self.account_store is None:
                self._alert("无法导入账号", "当前未启用多账号存储。")
                return
            panel = AppKit.NSOpenPanel.openPanel()
            panel.setCanChooseFiles_(True)
            panel.setCanChooseDirectories_(False)
            panel.setAllowsMultipleSelection_(False)
            panel.setAllowedFileTypes_(["json"])
            panel.setTitle_("选择 auth.json")
            panel.setPrompt_("导入")
            if panel.runModal() != AppKit.NSModalResponseOK:
                return
            url = panel.URL()
            if url is None:
                return
            self._import_account_source(Path(str(url.path())))

        def revealAccountJSON_(self, sender: Any) -> None:
            if self.account_store is None:
                self._alert("无法打开账号 JSON", "当前未启用多账号存储。")
                return
            try:
                profile = self.account_store.get_account(str(sender.representedObject()))
                auth_path = Path(_profile_value(profile, "auth_path"))
                if not auth_path.is_file():
                    self._alert("无法打开账号 JSON", "账号的 auth.json 文件不存在。")
                    return
                opened = AppKit.NSWorkspace.sharedWorkspace().selectFile_inFileViewerRootedAtPath_(
                    str(auth_path), ""
                )
            except Exception as exc:
                self._alert("无法打开账号 JSON", str(exc))
                return
            if not opened:
                self._alert("无法打开账号 JSON", "请检查文件是否存在及目录访问权限。")

        def openAccountStore_(self, sender: Any) -> None:
            if self.account_store is None:
                self._alert("无法打开目录", "当前未启用多账号存储。")
                return
            root = Path(self.account_store.root)
            if not AppKit.NSWorkspace.sharedWorkspace().openFile_(str(root)):
                self._alert("无法打开目录", "请检查账号存储目录是否存在。")

        @objc.python_method
        def _import_account_source(self, source: Path) -> None:
            try:
                profiles = list(self.account_store.list_accounts())
                existing = {
                    str(_profile_value(profile, "name")) for profile in profiles
                }
            except Exception:
                self._alert(
                    "无法读取账号列表",
                    "请检查账号存储目录的访问权限。",
                )
                return
            display_name = self._prompt_display_name(
                _suggest_display_name(source)
            )
            if display_name is None:
                return
            name = _suggest_account_name(source, existing)
            try:
                had_current = self.account_store.get_current() is not None
                self.account_store.import_account(
                    name,
                    source,
                    display_name=display_name,
                    make_current=False,
                )
                if not had_current:
                    self.account_store.set_current(name)
            except Exception:
                self._alert(
                    "账号导入失败",
                    "请确认所选文件是有效的 auth.json，"
                    "并检查账号存储目录的访问权限。",
                )
                return
            self._alert(
                "账号已导入",
                f"已安全保存账号“{display_name}”。",
            )
            self.refreshAll_(None)

        @objc.python_method
        def _prompt_display_name(self, suggestion: str) -> str | None:
            value = suggestion
            while True:
                field = AppKit.NSTextField.alloc().initWithFrame_(
                    AppKit.NSMakeRect(0, 0, 320, 24)
                )
                field.setStringValue_(value)
                alert = AppKit.NSAlert.alloc().init()
                alert.setMessageText_("设置账号名称")
                alert.setInformativeText_(
                    "可以使用中文、英文、数字和空格，长度为 1~64 个字符。"
                )
                alert.setAccessoryView_(field)
                alert.addButtonWithTitle_("继续")
                alert.addButtonWithTitle_("取消")
                alert.window().setInitialFirstResponder_(field)
                if alert.runModal() != AppKit.NSAlertFirstButtonReturn:
                    return None
                value = str(field.stringValue()).strip()
                if _is_valid_display_name(value):
                    return value
                self._alert(
                    "账号名称无效",
                    "请输入 1~64 个字符，不要包含换行或其他控制字符。",
                )

        @objc.python_method
        def _confirm_replace(self, name: str) -> bool:
            alert = AppKit.NSAlert.alloc().init()
            alert.setMessageText_(f"替换已有账号“{name}”？")
            alert.setInformativeText_(
                "将覆盖该别名下已保存的授权文件，此操作不会切换 ChatGPT 账号。"
            )
            alert.addButtonWithTitle_("替换")
            alert.addButtonWithTitle_("取消")
            return alert.runModal() == AppKit.NSAlertFirstButtonReturn

        def checkChatGPTExit_(self, timer: Any) -> None:
            running = AppKit.NSRunningApplication.runningApplicationsWithBundleIdentifier_(
                "com.openai.codex"
            )
            if not running:
                timer.invalidate()
                self._activate_in_background(self.switch_name)
            elif monotonic() >= self.switch_deadline:
                timer.invalidate()
                self.switch_in_progress = False
                self._alert("切换已取消", "ChatGPT 在 10 秒内未退出，账号文件未更改。")

        @objc.python_method
        def _switch_in_running_app(self, name: str, app_pid: int, bundle: Path) -> None:
            def activate() -> None:
                error = None
                activated = True
                try:
                    switch_running_desktop(app_pid, bundle, self.account_store, name)
                except DesktopReloadError as exc:
                    error = str(exc)
                except Exception as exc:
                    error, activated = str(exc), False
                self.performSelectorOnMainThread_withObject_waitUntilDone_(
                    "finishRunningSwitch:", (activated, error), False
                )
            Thread(target=activate, name="codex-desktop-switch", daemon=True).start()

        def finishRunningSwitch_(self, payload: tuple[bool, str | None]) -> None:
            activated, error = payload
            self.switch_in_progress = False
            if activated:
                self.refreshAll_(None)
            if error:
                title = "登录文件已更新，需确认桌面账号" if activated else "切换已取消"
                self._alert(title, error)

        @objc.python_method
        def _activate_in_background(self, name: str) -> None:
            def activate() -> None:
                error = None
                if self.project_sync is not None:
                    try:
                        self.project_sync.sync()
                    except Exception as exc:
                        print(f"切换账号前同步本地项目失败（{type(exc).__name__}）", flush=True)
                try:
                    self.account_store.activate(name)
                except Exception as exc:
                    error = str(exc)
                self.performSelectorOnMainThread_withObject_waitUntilDone_(
                    "finishSwitch:", (name, error), False
                )
            Thread(target=activate, name="codex-account-activate", daemon=True).start()

        def finishSwitch_(self, payload: tuple[str, str | None]) -> None:
            name, error = payload
            self.switch_in_progress = False
            if error:
                self._alert("账号切换失败", error)
                return
            workspace = AppKit.NSWorkspace.sharedWorkspace()
            app_url = workspace.URLForApplicationWithBundleIdentifier_("com.openai.codex")
            if app_url is None or not workspace.openURL_(app_url):
                self._alert("账号已切换", "无法自动打开 ChatGPT，请手动启动。")
            self.refreshAll_(None)

        @objc.python_method
        def _alert(self, title: str, detail: str) -> None:
            alert = AppKit.NSAlert.alloc().init()
            alert.setMessageText_(title)
            alert.setInformativeText_(detail)
            alert.addButtonWithTitle_("好")
            alert.runModal()

        def noop_(self, sender: Any) -> None:
            pass

        def quit_(self, sender: Any) -> None:
            self.project_sync_stop.set()
            AppKit.NSApplication.sharedApplication().terminate_(self)

    controller = MultiAccountController.alloc().init()
    controller.preferences = NSUserDefaults.standardUserDefaults()
    controller.preferences.registerDefaults_({"huaQuotaShowMenubarBalance": True})
    controller.show_menubar_balance = controller.preferences.boolForKey_("huaQuotaShowMenubarBalance")
    controller.auth_file = Path(auth_file)
    controller.base_url = base_url
    controller.account_store = account_store
    monitor_root = (
        account_store.root
        if account_store is not None
        else Path("~/.hua-quota").expanduser()
    )
    controller.usage_monitor = UsageMonitor(monitor_root / "usage-history.sqlite3")
    controller.quota_service = QuotaService(
        auth_file=controller.auth_file,
        base_url=controller.base_url,
        monitor=controller.usage_monitor,
        account_store=account_store,
    )
    controller.monitor_root = monitor_root
    controller.project_sync_stop = Event()
    controller.project_sync = (
        LocalProjectSync(
            state_path=controller.auth_file.with_name(".codex-global-state.json"),
            store_dir=monitor_root,
        )
        if sync_local_projects else None
    )
    controller.dashboard_server = None
    controller.dashboard_url = None
    controller.interval = max(60, int(interval))
    controller.all_interval = max(300, controller.interval)
    controller.refreshing = False
    controller.pending_refresh_all = False
    controller.last_all_refresh = 0.0
    controller.results = {}
    controller.selected_name = None
    controller.active_name = None
    controller.switch_in_progress = False
    controller.web_auth_url = None
    controller.web_auth_alert = None
    controller.web_auth_cancel = Event()
    controller.web_auth_in_progress = False
    controller.start()
    return 0


def create_menubar_shortcut(
    *, project_root: Path, interval: int, name: str = "打开Codex顶栏",
    sync_local_projects: bool = False,
) -> Path:
    shortcut = Path("~/Desktop").expanduser() / f"{name}.command"
    shortcut.parent.mkdir(parents=True, exist_ok=True)
    python_bin = project_root / ".venv" / "bin" / "python"
    python_command = quote(python_bin.as_posix()) if python_bin.exists() else "python"
    main_path = quote((project_root / "main.py").as_posix())
    sync_flag = " --sync-local-projects" if sync_local_projects else ""
    script = f"""#!/bin/zsh
cd {quote(project_root.as_posix())}
launchctl remove com.xiaomeng.codexmenubar 2>/dev/null
launchctl submit -l com.xiaomeng.codexmenubar -- {python_command} {main_path} menubar --interval {int(interval)}{sync_flag}
"""
    shortcut.write_text(script, encoding="utf-8")
    shortcut.chmod(0o755)
    return shortcut


def _menubar_icon_path() -> str:
    svg_path = Path(__file__).resolve().parents[1] / "assets" / "codex-menubar.svg"
    if svg_path.exists():
        return str(svg_path)
    return "/Applications/ChatGPT.app/Contents/Resources/icon-codex-dark-color.png"


def _profile_value(profile: Any, key: str) -> Any:
    if isinstance(profile, dict):
        return profile.get(key)
    return getattr(profile, key, None)


def _profile_display_name(profile: Any) -> str:
    if profile is None:
        return "未命名账号"
    return str(
        _profile_value(profile, "display_name")
        or _profile_value(profile, "name")
        or "未命名账号"
    )


def _format_account_summary(name: str, updated: Any = None) -> str:
    suffix = f"（{updated.strftime('%H:%M')}）" if isinstance(updated, datetime) else ""
    return f"顶栏主账号：{name}{suffix}"


def _format_credit_menu_title(
    count: Any, credits: list[dict[str, Any]], reset_loaded: bool
) -> str:
    if count is not None:
        value = count
    elif reset_loaded:
        value = len(credits)
    else:
        return "重置卡到期时间（暂时无法获取）"
    return f"重置卡到期时间（{value} 张）"


def _credit_expiry_items(credits: list[dict[str, Any]], reset_loaded: bool) -> list[str]:
    visible = sorted(
        (credit for credit in credits if credit.get("expires_at")),
        key=lambda credit: str(credit["expires_at"]),
    )
    if not visible:
        return ["暂无可用重置卡" if reset_loaded else "暂时无法获取到期时间"]
    return [
        f"{index}. {credit.get('title') or 'Full reset'} · "
        f"{_format_credit_expiry(str(credit['expires_at']))}"
        for index, credit in enumerate(visible, 1)
    ]


def _is_valid_display_name(name: str) -> bool:
    return (
        isinstance(name, str)
        and 1 <= len(name) <= 64
        and not any(ord(character) < 32 or ord(character) == 127 for character in name)
    )


def _is_valid_account_name(name: str) -> bool:
    return bool(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]{0,63}", name))


def _suggest_display_name(source: Path) -> str:
    raw = source.parent.name if source.name.lower() == "auth.json" else source.stem
    value = raw.strip()
    return value[:64] if _is_valid_display_name(value[:64]) else "新账号"


def _suggest_account_name(source: Path, existing: set[str]) -> str:
    """Build a non-secret, store-safe alias from a selected file location."""

    raw = source.parent.name if source.name.lower() == "auth.json" else source.stem
    base = re.sub(r"[^A-Za-z0-9_-]+", "-", raw.encode("ascii", "ignore").decode())
    base = base.strip("_-")[:64]
    if not base or not base[0].isalnum():
        base = "account"
    if base not in existing:
        return base
    index = 2
    while True:
        suffix = f"-{index}"
        candidate = f"{base[: 64 - len(suffix)]}{suffix}"
        if candidate not in existing:
            return candidate
        index += 1


def _account_title_suffix(result: dict[str, Any] | None) -> str:
    if result is None:
        return " · 等待刷新"
    usage = result.get("usage")
    if usage is None:
        return " · 查询失败"
    plan = _format_plan_name(usage.get("plan_type") or usage.get("plan"))
    plan_suffix = f" · {plan}" if plan else ""
    windows = rate_limit_windows(usage.get("rate_limit") or {})
    if not windows:
        return f"{plan_suffix} · 额度暂无"
    label, primary = windows[0]
    used_percent = primary.get("used_percent")
    if used_percent is None:
        return f"{plan_suffix} · {label} 暂无"
    remaining = max(0, 100 - _to_percent(used_percent))
    cached = " · 缓存" if result.get("usage_cached") else ""
    return f"{plan_suffix} · {label} 剩余 {remaining}%{cached}"


def _format_plan_name(value: Any) -> str:
    if not isinstance(value, str):
        return ""
    name = value.strip()
    if not name:
        return ""
    display_names = {
        "free": "Free",
        "plus": "Plus",
        "pro": "Pro",
        "team": "Team",
        "business": "Business",
        "enterprise": "Enterprise",
        "edu": "Edu",
    }
    return display_names.get(name.casefold(), name)


def _usage_observed_datetime(item: dict[str, Any]) -> datetime | None:
    value = item.get("usage_observed_at")
    try:
        return datetime.fromtimestamp(float(value))
    except (TypeError, ValueError, OverflowError, OSError):
        return item.get("updated")


def _format_cache_age(observed_at: Any) -> str:
    try:
        seconds = max(0, int(datetime.now().timestamp() - float(observed_at)))
    except (TypeError, ValueError):
        return "时间未知"
    if seconds < 60:
        return "刚刚"
    return f"{seconds // 60} 分钟前"


def _short_error(error: str, limit: int = 90) -> str:
    text = " ".join(str(error).split())
    return text if len(text) <= limit else text[: limit - 1] + "…"


def _to_percent(value: Any) -> int:
    try:
        return max(0, min(100, int(round(float(value)))))
    except (TypeError, ValueError):
        return 0


def _format_menubar_title(
    usage: dict[str, Any], show_balance: bool = True, cached: bool = False,
) -> str:
    windows = rate_limit_windows(usage.get("rate_limit") or {})
    primary = windows[0][1] if windows else {}
    used_percent = primary.get("used_percent")
    title = "—" if used_percent is None else f"{max(0, 100 - _to_percent(used_percent))}%"
    balance = (usage.get("credits") or {}).get("balance")
    if show_balance and _has_positive_balance(balance):
        title += f" · {_format_balance(balance)}（{_format_balance_usd(balance)}）"
    return title + ("*" if cached else "")


def _format_balance(value: Any) -> str:
    try:
        amount = Decimal(str(value)).quantize(Decimal("0.01"), rounding=ROUND_HALF_UP)
        return f"{amount:,.2f} 点"
    except (InvalidOperation, TypeError, ValueError):
        return "暂无"


def _format_balance_usd(value: Any) -> str:
    try:
        amount = (Decimal(str(value)) / Decimal("25")).quantize(
            Decimal("0.01"), rounding=ROUND_HALF_UP
        )
        return f"${amount:,.2f}"
    except (InvalidOperation, TypeError, ValueError):
        return "暂无"


def _has_positive_balance(value: Any) -> bool:
    try:
        return Decimal(str(value)) > 0
    except (InvalidOperation, TypeError, ValueError):
        return False


def _format_limit_item(label: str, window: dict[str, Any]) -> str:
    if not window or window.get("used_percent") is None:
        return f"{label}：暂无"
    remaining = max(0, 100 - _to_percent(window.get("used_percent")))
    result = f"{label}：剩余 {remaining}%"
    reset_at = window.get("reset_at")
    if reset_at is not None:
        result += f" · {_format_remaining(float(reset_at)).removeprefix('剩余 ')}"
    return result


def _format_reset_item(window: dict[str, Any]) -> str:
    reset_at = window.get("reset_at") if window else None
    if reset_at is None:
        return "重置时间：暂无"
    formatted = _format_reset_at(reset_at)
    date_time, _, remaining = formatted.partition("，")
    return f"重置时间：{date_time or '未知'}"


def _format_reset_at(value: Any) -> str:
    try:
        timestamp = float(value)
        return _format_expiry_timestamp(timestamp, "重置")
    except (TypeError, ValueError, OverflowError, OSError):
        return "时间未知"


def _format_credit_expiry(value: str) -> str:
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00")).astimezone()
        return _format_expiry_timestamp(parsed.timestamp(), "到期")
    except (TypeError, ValueError):
        return value[:16].replace("T", " ")


def _format_expiry_timestamp(timestamp: float, label: str) -> str:
    local_time = datetime.fromtimestamp(timestamp)
    return f"{local_time.month}月{local_time.day}日 {local_time:%H:%M} {label}，{_format_remaining(timestamp)}"


def _format_remaining(timestamp: float) -> str:
    seconds = max(0, int(timestamp - datetime.now().timestamp()))
    if seconds == 0:
        return "已到期"
    days, remainder = divmod(seconds, 86400)
    hours, remainder = divmod(remainder, 3600)
    minutes = remainder // 60
    if days:
        return f"剩余 {days}天{hours}小时"
    if hours:
        return f"剩余 {hours}小时{minutes}分钟"
    return f"剩余 {max(1, minutes)}分钟"
