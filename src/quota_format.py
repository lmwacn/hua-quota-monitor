from __future__ import annotations

from datetime import datetime
from decimal import Decimal, InvalidOperation, ROUND_HALF_UP
from typing import Any

from src.rate_windows import rate_limit_windows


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


def _to_percent(value: Any) -> int:
    try:
        return max(0, min(100, int(round(float(value)))))
    except (TypeError, ValueError):
        return 0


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
