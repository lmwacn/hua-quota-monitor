from __future__ import annotations

import ctypes
import errno
import json
import os
import signal
import struct
import subprocess
from pathlib import Path
from time import monotonic, sleep

from src.account_store import AccountStore
from src.codex_usage import load_codex_auth


class DesktopReloadError(RuntimeError):
    """登录文件已写入，但桌面尚未确认完成切换。"""


def _process_arguments(pid: int) -> tuple[list[bytes], list[bytes]]:
    # macOS 的 KERN_PROCARGS2 同时返回 argv 和环境，避免从 ps 的拼接文本猜测边界。
    libc = ctypes.CDLL(None, use_errno=True)
    mib = (ctypes.c_int * 3)(1, 49, pid)
    size = ctypes.c_size_t()
    if libc.sysctl(mib, len(mib), None, ctypes.byref(size), None, 0):
        raise OSError(ctypes.get_errno(), "无法检查 Codex 进程参数")
    buffer = ctypes.create_string_buffer(size.value)
    if libc.sysctl(mib, len(mib), buffer, ctypes.byref(size), None, 0):
        raise OSError(ctypes.get_errno(), "无法读取 Codex 进程参数")
    raw = buffer.raw[:size.value]
    if len(raw) < struct.calcsize("i"):
        raise RuntimeError("Codex 进程参数不完整。")
    count = struct.unpack_from("i", raw)[0]
    _, _, fields = raw[struct.calcsize("i"):].partition(b"\0")
    values = fields.lstrip(b"\0").split(b"\0")
    if count < 1 or len(values) <= count:
        raise RuntimeError("Codex 进程参数不完整。")
    return values[1:count], values[count:]


def _desktop_servers(app_pid: int, bundle: Path, home: Path) -> set[tuple[int, str]]:
    snapshot = subprocess.run(
        ["/bin/ps", "-ww", "-axo", "pid=,ppid=,uid=,lstart=,comm="],
        capture_output=True, text=True, check=True, timeout=3,
    )
    parents: dict[int, int] = {}
    candidates: dict[int, str] = {}
    resources = bundle / "Contents" / "Resources"
    for line in snapshot.stdout.splitlines():
        pid, parent, uid, day, month, date, clock, year, command = line.split(maxsplit=8)
        if int(uid) != os.getuid():
            continue
        pid = int(pid)
        parents[pid] = int(parent)
        executable = Path(command)
        if executable.name == "codex" and executable.is_relative_to(resources):
            candidates[pid] = " ".join((day, month, date, clock, year))
    if app_pid not in parents:
        raise RuntimeError("ChatGPT 已退出，请重新发起切换。")

    servers: set[tuple[int, str]] = set()
    for pid, started in candidates.items():
        ancestor = parents[pid]
        while ancestor in parents and ancestor != app_pid and ancestor > 1:
            ancestor = parents[ancestor]
        if ancestor != app_pid:
            continue
        try:
            args, environment = _process_arguments(pid)
        except OSError as error:
            if error.errno in (errno.ESRCH, errno.ENOENT):
                continue
            raise
        # 打包客户端可在子命令前传入若干全局配置覆盖项。
        while args and args[0] in (b"-c", b"--config"):
            args = args[2:]
        if not args or args[0] != b"app-server":
            continue
        if any(arg == b"--listen" or arg.startswith(b"--listen=") for arg in args[1:]):
            continue
        env = dict(entry.split(b"=", 1) for entry in environment if b"=" in entry)
        configured_home = env.get(b"CODEX_HOME")
        if configured_home:
            server_home = Path(os.fsdecode(configured_home))
        elif env.get(b"HOME"):
            server_home = Path(os.fsdecode(env[b"HOME"])) / ".codex"
        else:
            continue
        if server_home.is_absolute() and server_home.resolve() == home:
            servers.add((pid, started))
    return servers


def _has_open_turn(path: Path) -> bool:
    # 从结尾找回合边界。单次工具输出可能很大，不能只看固定大小的文件尾部。
    markers = (b"task_started", b"task_complete", b"turn_aborted")
    with path.open("rb") as stream:
        offset = stream.seek(0, os.SEEK_END)
        tail = b""
        while offset:
            start = max(0, offset - 65536)
            stream.seek(start)
            lines = (stream.read(offset - start) + tail).split(b"\n")
            tail = lines.pop(0) if start else b""
            for line in reversed(lines):
                if not any(marker in line for marker in markers):
                    continue
                event = json.loads(line)
                if event.get("type") != "event_msg":
                    continue
                payload = event["payload"]
                if payload.get("root_turn_id") and payload["root_turn_id"] != payload.get("turn_id"):
                    continue
                kind = payload.get("type")
                if kind in ("task_started", "task_complete", "turn_aborted"):
                    return kind == "task_started"
            offset = start
    return False


def _server_busy(pid: int, home: Path) -> bool:
    files = subprocess.run(
        ["/usr/sbin/lsof", "-nP", "-a", "-p", str(pid), "-Fn"],
        capture_output=True, text=True, check=True, timeout=4,
    )
    for entry in files.stdout.splitlines():
        if not entry.startswith("n"):
            continue
        path = Path(entry[1:])
        if path.suffix == ".jsonl" and path.name.startswith("rollout-") and (
            path.is_relative_to(home / "sessions") or path.is_relative_to(home / "archived_sessions")
        ):
            if _has_open_turn(path):
                return True
    return False


def switch_running_desktop(app_pid: int, bundle: Path, store: AccountStore, name: str) -> None:
    home = store.canonical_auth_path.parent.resolve()
    servers = _desktop_servers(app_pid, bundle, home)
    if not servers:
        raise RuntimeError("未找到使用此登录文件的 ChatGPT 后台进程。请打开 Codex 界面后重试。")
    if any(_server_busy(pid, home) for pid, _ in servers):
        raise RuntimeError("Codex 还有任务在运行，请等任务结束后再切换。")
    if _desktop_servers(app_pid, bundle, home) != servers:
        raise RuntimeError("ChatGPT 后台进程正在变化，请稍后重试。")

    target = load_codex_auth(store.get_account(name).auth_path)
    store.activate(name)
    try:
        if _desktop_servers(app_pid, bundle, home) != servers:
            raise DesktopReloadError("ChatGPT 后台进程已变化。请检查桌面账号，必要时正常退出并重新打开。")
        for pid, _ in sorted(servers):
            os.kill(pid, signal.SIGTERM)
        deadline = monotonic() + 10
        while monotonic() < deadline:
            current = _desktop_servers(app_pid, bundle, home)
            if current and current.isdisjoint(servers):
                active = load_codex_auth(store.canonical_auth_path)
                if (target.account_id and active.account_id == target.account_id) or (
                    not target.account_id and active.access_token == target.access_token
                ):
                    return
                raise DesktopReloadError("登录文件在重连期间发生变化，请重新发起切换。")
            sleep(0.25)
    except DesktopReloadError:
        raise
    except (OSError, subprocess.SubprocessError, RuntimeError) as error:
        raise DesktopReloadError("无法确认 ChatGPT 已重新连接，请正常退出并重新打开。") from error
    raise DesktopReloadError("ChatGPT 未在 10 秒内重新连接，请正常退出并重新打开。")
