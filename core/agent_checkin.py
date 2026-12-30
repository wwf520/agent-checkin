#!/usr/bin/env python3
"""Qoder CN 每日签到核心引擎。

纯 Python 标准库实现,零第三方依赖,可直接部署到腾讯云/青龙面板/NAS。
- 多账号:配置文件中 accounts[] 列出任意数量账号,逐账号签到与汇总
- 幂等:以服务端 campaigns.claimStatus 为准,已领取/无可领活动自动跳过
- 稳健:网络错误指数退避重试;503/429 限流重试;504 结果未知时复查
- 可观测:本地日志轮转 + 可选 webhook 通知(Server酱/企业微信/Telegram/通用)

接口(逆向自 Qoder CN 0.6.x 客户端,均为非公开内部接口):
    GET  https://gateway.qoder.com.cn/sash/api/v1/me/campaigns
    POST https://gateway.qoder.com.cn/sash/api/v1/me/campaigns/{id}/claim
    GET  https://openapi.qoder.com.cn/sash/api/v1/ai-conversations/credits-summary

用法:
    python agent_checkin.py run [--config CONFIG] [--dry-run]
    python agent_checkin.py status [--config CONFIG]
    python agent_checkin.py init-config [--output CONFIG]
    python agent_checkin.py login [--config CONFIG] [--name NAME] [--no-browser] [--timeout SECONDS]
"""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import logging
import os
import random
import re
import secrets
import socket
import string
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
import webbrowser
from datetime import datetime, timedelta
from pathlib import Path
from typing import Any

# ---- 客户端常量(与 Qoder CN 0.6.x 客户端保持一致) ----
CLIENT_TYPE = 10
APP_VERSION = "0.6.2"
MACHINE_OS = "x86_64_win32"
GATEWAY_BASE = "https://gateway.qoder.com.cn"
OPENAPI_BASE = "https://openapi.qoder.com.cn"
AUTH_BASE = "https://qoder.cn"
AUTH_CLIENT_ID = "732aef47-9cf2-46a2-95fe-4cebb5d0d1fa"
AUTH_BIZ_VARIANT = "qoder"

if getattr(sys, "frozen", False):
    PROJECT_ROOT = Path(sys.executable).resolve().parent
else:
    PROJECT_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_CONFIG = PROJECT_ROOT / "config.json"
DEFAULT_STATE = PROJECT_ROOT / "state.json"
LOG_DIR = PROJECT_ROOT / "logs"


def _resource_path(name: str) -> Path:
    base = Path(getattr(sys, "_MEIPASS", Path(__file__).resolve().parent.parent))
    return base / name

HTTP_TIMEOUT = 30
RETRY_TOTAL = 3          # 网络级错误最多重试次数
RETRY_BASE_DELAY = 2.0   # 指数退避基数(秒)
BUSINESS_BUSY_CODES = (503, 429)  # 服务端限流,可重试
DEVICE_POLL_INTERVAL = 1.0
DEVICE_LOGIN_TIMEOUT = 300
DEVICE_POLL_MAX_FAILURES = 5

log = logging.getLogger("agent-checkin")


# --------------------------------------------------------------------------
# 配置与状态
# --------------------------------------------------------------------------
def load_json(path: Path, default: Any) -> Any:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return default
    except json.JSONDecodeError as exc:
        raise SystemExit(f"[配置错误] {path} 不是合法 JSON: {exc}") from exc


def load_config(path: Path | None = None) -> dict:
    cfg = load_json(path or DEFAULT_CONFIG, None)
    if cfg is None:
        raise SystemExit(
            f"[配置缺失] 未找到 {path or DEFAULT_CONFIG}。\n"
            f"请复制 config.example.json 为 config.json 并填入账号凭证,"
            f"或在桌面端托盘程序中一键导入。"
        )
    if not isinstance(cfg.get("accounts"), list) or not cfg["accounts"]:
        raise SystemExit("[配置错误] config.json 需要至少一个 accounts[] 条目")
    return cfg


def load_state(path: Path | None = None) -> dict:
    return load_json(path or DEFAULT_STATE, {"accounts": {}, "runs": []})


def save_state(state: dict, path: Path | None = None) -> None:
    path = path or DEFAULT_STATE
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(state, ensure_ascii=False, indent=2), encoding="utf-8")
    tmp.replace(path)


def setup_logging(level: int = logging.INFO) -> None:
    LOG_DIR.mkdir(parents=True, exist_ok=True)
    logfile = LOG_DIR / f"checkin-{datetime.now():%Y%m}.log"
    fmt = logging.Formatter("%(asctime)s %(levelname)s %(message)s")
    handlers: list[logging.Handler] = [logging.StreamHandler(sys.stdout)]
    try:
        handlers.append(logging.FileHandler(logfile, encoding="utf-8"))
    except OSError:
        pass  # 只读文件系统等场景下退化为仅控制台输出
    root = logging.getLogger()
    root.setLevel(level)
    root.handlers = []
    for h in handlers:
        h.setFormatter(fmt)
        root.addHandler(h)
    _cleanup_old_logs()


def _cleanup_old_logs(keep_days: int = 90) -> None:
    cutoff = time.time() - keep_days * 86400
    for f in LOG_DIR.glob("checkin-*.log"):
        try:
            if f.stat().st_mtime < cutoff:
                f.unlink()
        except OSError:
            pass


# --------------------------------------------------------------------------
# HTTP
# --------------------------------------------------------------------------
def build_headers(account: dict) -> dict:
    token = account.get("token")
    if not token:
        raise SystemExit(f"[配置错误] 账号 {account.get('name', '?')} 缺少 token")
    version = str(account.get("clientVersion") or APP_VERSION)
    headers = {
        "Accept": "application/json",
        "Authorization": f"Bearer {token}",
        "Cosy-ClientType": str(CLIENT_TYPE),
        "User-Agent": "Qoder",
        "Cosy-Version": version,
        "Cosy-MachineOS": MACHINE_OS,
    }
    optional = {
        "Cosy-MachineHostname": "machineHostname",
        "Cosy-MachineId": "machineId",
        "Cosy-MachineToken": "machineToken",
        "Cosy-MachineCode": "machineCode",
        "Cosy-MachineType": "machineType",
    }
    for header, field in optional.items():
        value = account.get(field)
        if value:
            headers[header] = str(value)
    return headers


def _request(url: str, headers: dict, method: str = "GET", timeout: int = HTTP_TIMEOUT):
    if "Cosy-MachineHostname" not in headers:
        try:
            hostname = socket.gethostname().strip()
            if hostname and all(0x20 <= ord(c) <= 0x7E for c in hostname):
                headers["Cosy-MachineHostname"] = hostname
        except OSError:
            pass
    req = urllib.request.Request(url, headers=headers, method=method)
    return urllib.request.urlopen(req, timeout=timeout)


def http_get_json(url: str, headers: dict) -> tuple[int, Any]:
    """GET,网络错误指数退避重试;4xx/5xx 原样返回状态码。"""
    last_exc: Exception | None = None
    for attempt in range(RETRY_TOTAL):
        try:
            with _request(url, headers) as resp:
                body = resp.read().decode("utf-8", errors="replace")
                return resp.status, json.loads(body) if body else None
        except urllib.error.HTTPError as exc:
            try:
                payload = json.loads(exc.read().decode("utf-8", errors="replace"))
            except Exception:  # noqa: BLE001
                payload = None
            return exc.code, payload
        except Exception as exc:  # noqa: BLE001 - 网络层错误统一退避重试
            last_exc = exc
            if attempt < RETRY_TOTAL - 1:
                delay = RETRY_BASE_DELAY * (2**attempt) + random.uniform(0, 1)
                log.warning("GET %s 网络错误(%s),%.1fs 后重试", url, exc, delay)
                time.sleep(delay)
    raise ConnectionError(f"GET {url} 连续 {RETRY_TOTAL} 次失败: {last_exc}")


def http_post_json(url: str, headers: dict, timeout: int = HTTP_TIMEOUT) -> tuple[int, Any]:
    """领取用的 POST(空请求体,与客户端 iframe 行为一致),不做网络级重试。"""
    with _request(url, headers, method="POST", timeout=timeout) as resp:
        body = resp.read().decode("utf-8", errors="replace")
        return resp.status, json.loads(body) if body else None


# --------------------------------------------------------------------------
# 设备登录(device flow + PKCE,与客户端 0.6.x 登录流程一致)
# --------------------------------------------------------------------------
def _pkce_pair() -> tuple[str, str]:
    alphabet = string.ascii_letters + string.digits + "-._~"
    verifier = "".join(secrets.choice(alphabet) for _ in range(64))
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    return verifier, challenge


def build_login_url(nonce: str, challenge: str, machine_id: str) -> str:
    direct = f"{AUTH_BASE}/device/selectAccounts?" + urllib.parse.urlencode({
        "challenge": challenge,
        "challenge_method": "S256",
        "nonce": nonce,
        "machine_id": machine_id,
        "client_id": AUTH_CLIENT_ID,
        "sourceType": "Qoder",
    })
    return f"{AUTH_BASE}/users/sign-in?" + urllib.parse.urlencode({
        "biz_variant": AUTH_BIZ_VARIANT,
        "oauth_callback": direct,
    })


def _mask_token(token: str) -> str:
    return f"{token[:8]}...[{len(token)}字符]"


def _pick_str(data: dict, keys: tuple[str, ...]) -> str | None:
    for key in keys:
        value = data.get(key)
        if isinstance(value, str) and value.strip():
            return value.strip()
    return None


def _resolve_expiry(data: dict) -> str | None:
    exp = data.get("expires_at")
    if isinstance(exp, str) and exp.strip():
        return exp.strip()
    if isinstance(exp, (int, float)) and exp > 0:
        ts = exp / 1000 if exp > 1e11 else exp
        return datetime.fromtimestamp(ts).isoformat(timespec="seconds")
    inc = data.get("expires_in")
    if isinstance(inc, (int, float)) and inc > 0:
        return (datetime.now() + timedelta(seconds=inc)).isoformat(timespec="seconds")
    return None


def fetch_userinfo(token: str) -> dict:
    req = urllib.request.Request(
        f"{OPENAPI_BASE}/api/v1/userinfo",
        headers={"Accept": "application/json", "Authorization": f"Bearer {token}"},
    )
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            data = json.loads(resp.read().decode("utf-8", errors="replace") or "{}")
        if not isinstance(data, dict):
            return {}
        return {
            "id": _pick_str(data, ("id", "user_id", "uid")),
            "name": _pick_str(data, ("name", "username", "user_name")),
            "email": _pick_str(data, ("email",)),
            "phone": _pick_str(data, ("security_mobile",)),
        }
    except Exception as exc:  # noqa: BLE001 - 用户信息仅用于命名,失败不影响登录
        log.warning("读取账号信息失败: %s", exc)
        return {}


def poll_device_token(nonce: str, verifier: str, timeout: int = DEVICE_LOGIN_TIMEOUT) -> dict:
    url = f"{OPENAPI_BASE}/api/v1/deviceToken/poll?" + urllib.parse.urlencode({
        "nonce": nonce,
        "verifier": verifier,
        "challenge_method": "S256",
    })
    deadline = time.time() + max(1.0, float(timeout))
    failures = 0
    while time.time() < deadline:
        try:
            req = urllib.request.Request(url, headers={"Accept": "application/json"})
            with urllib.request.urlopen(req, timeout=15) as resp:
                data = json.loads(resp.read().decode("utf-8", errors="replace") or "{}")
            failures = 0
            token = data.get("token") or data.get("device_token")
            refresh = data.get("refresh_token")
            if isinstance(token, str) and token and isinstance(refresh, str) and refresh:
                return data
        except urllib.error.HTTPError as exc:
            if exc.code == 404:
                failures = 0
            else:
                try:
                    payload = json.loads(exc.read().decode("utf-8", errors="replace"))
                except Exception:  # noqa: BLE001
                    payload = None
                raise ConnectionError(
                    f"登录服务返回异常 HTTP {exc.code}: {_error_message(payload)}"
                ) from exc
        except Exception as exc:  # noqa: BLE001 - 网络抖动容忍,连续失败超限才退出
            failures += 1
            if failures >= DEVICE_POLL_MAX_FAILURES:
                raise ConnectionError(f"无法连接登录服务: {exc}") from exc
        remaining = deadline - time.time()
        if remaining <= 0:
            break
        time.sleep(min(DEVICE_POLL_INTERVAL, remaining))
    raise TimeoutError("等待登录确认超时,请重新发起")


def _save_config(cfg: dict, path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(cfg, ensure_ascii=False, indent=2), encoding="utf-8")
    tmp.replace(path)
    try:
        path.chmod(0o600)
    except OSError:
        pass


def login_and_save(
    config_path: Path,
    name: str | None = None,
    no_browser: bool = False,
    timeout: int = DEVICE_LOGIN_TIMEOUT,
) -> dict:
    cfg = load_json(config_path, None)
    if not isinstance(cfg, dict) or not isinstance(cfg.get("accounts"), list):
        cfg = {"accounts": [], "notify": {"enabled": False}}
    cfg.setdefault("notify", {"enabled": False})

    target = next((a for a in cfg["accounts"] if name and a.get("name") == name), None)
    known_machine = target or next((a for a in cfg["accounts"] if a.get("machineId")), {})
    machine_id = known_machine.get("machineId")
    if not isinstance(machine_id, str) or not re.fullmatch(
        r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}", machine_id.strip()
    ):
        machine_id = str(uuid.uuid4())
    else:
        machine_id = machine_id.strip()

    verifier, challenge = _pkce_pair()
    nonce = secrets.token_hex(16)
    login_url = build_login_url(nonce, challenge, machine_id)
    print("请在浏览器中打开以下链接完成 Qoder 登录(短信/扫码/账号登录均可):")
    print(login_url)
    print(f"正在等待登录确认(最长 {timeout} 秒)…", flush=True)
    if not no_browser:
        try:
            webbrowser.open(login_url)
        except Exception:  # noqa: BLE001 - 无桌面环境时降级为仅打印链接
            pass

    payload = poll_device_token(nonce, verifier, timeout=timeout)
    token = payload.get("token") or payload.get("device_token")
    refresh = payload.get("refresh_token")
    user = fetch_userinfo(token)
    display = name or user.get("name") or user.get("id") or f"账号{len(cfg['accounts']) + 1}"

    existing = target
    if existing is None and user.get("id"):
        existing = next((a for a in cfg["accounts"] if a.get("userId") == user.get("id")), None)
    if existing is None and not name:
        existing = next((a for a in cfg["accounts"] if a.get("name") == display), None)

    record = {
        "name": existing.get("name") if existing and not name else display,
        "enabled": existing.get("enabled", True) if existing else True,
        "token": token,
        "tokenType": "accessToken",
        "refreshToken": refresh,
        "clientVersion": APP_VERSION,
        "source": "login",
    }
    if user.get("id"):
        record["userId"] = user["id"]
    if user.get("email"):
        record["email"] = user["email"]
    expires_at = _resolve_expiry(payload)
    if expires_at:
        record["expiresAt"] = expires_at

    if existing:
        if not isinstance(existing.get("machineId"), str) or not re.fullmatch(
            r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}",
            existing["machineId"].strip(),
        ):
            record["machineId"] = machine_id
        existing.update(record)
        merged = existing
    else:
        record["machineId"] = machine_id
        cfg["accounts"].append(record)
        merged = record

    _save_config(cfg, config_path)
    print(f"登录成功: {merged.get('name')} | token {_mask_token(token)} | 已写入 {config_path}")
    return merged


# --------------------------------------------------------------------------
# 业务流程
# --------------------------------------------------------------------------
def fetch_credits(account: dict) -> float | None:
    url = f"{OPENAPI_BASE}/sash/api/v1/ai-conversations/credits-summary"
    try:
        status, data = http_get_json(url, build_headers(account))
        if status == 200 and isinstance(data, dict):
            value = data.get("totalCredits")
            return float(value) if isinstance(value, (int, float)) else None
        if status == 401:
            raise TokenExpired()
        log.debug("credits-summary HTTP %s,跳过余额展示", status)
    except TokenExpired:
        raise
    except Exception as exc:  # noqa: BLE001 - 余额仅用于展示,失败不影响签到
        log.debug("credits-summary 查询失败: %s", exc)
    return None


class TokenExpired(Exception):
    """token 已失效(服务端 401)。"""


def _campaign_title(item: dict) -> str:
    try:
        placement = next(p for p in item.get("placements", []) if p.get("type") == "POPUP")
        zh = placement["content"].get("zh") or {}
        return zh.get("title") or placement["content"].get("en", {}).get("title") or ""
    except (StopIteration, KeyError, TypeError):
        return item.get("campaignKey") or item.get("campaignId") or ""


def checkin_account(account: dict, dry_run: bool = False) -> dict:
    """对单个账号执行签到,返回结果摘要。状态机:
    claimed(+amount) / already / no_campaign / unauthorized / error。
    """
    name = account.get("name") or account.get("userId") or "?"
    result: dict[str, Any] = {"name": name, "status": "error", "rewards": [], "message": ""}
    if not account.get("enabled", True):
        result["status"] = "disabled"
        return result

    headers = build_headers(account)
    url = f"{GATEWAY_BASE}/sash/api/v1/me/campaigns"
    try:
        credits_before = fetch_credits(account)
    except TokenExpired:
        result["status"] = "unauthorized"
        result["message"] = "token 已失效,请更新凭证"
        return result

    status, data = http_get_json(url, headers)
    if status == 401:
        result["status"] = "unauthorized"
        result["message"] = "token 已失效,请更新凭证"
        return result
    if status != 200 or not isinstance(data, dict):
        result["message"] = f"campaigns 接口异常 HTTP {status}"
        return result

    items = [c for c in data.get("campaigns", []) if isinstance(c, dict)]
    claimable = [
        c for c in items
        if c.get("actionType") == "CLAIM_BENEFIT"
        and str(c.get("claimStatus", "")).upper() == "CLAIMABLE"
    ]
    if not claimable:
        claimed_titles = [
            f"{_campaign_title(c)}(领取状态:{c.get('claimStatus')})"
            for c in items if c.get("actionType") == "CLAIM_BENEFIT"
        ]
        result["status"] = "already" if claimed_titles else "no_campaign"
        result["message"] = "; ".join(claimed_titles) or "当前没有可领取的活动"
        result["creditsBefore"] = credits_before
        return result

    for item in claimable:
        cid = item.get("campaignId")
        title = _campaign_title(item) or cid
        if dry_run:
            result["rewards"].append({"campaign": title, "dryRun": True})
            continue
        claim_url = f"{GATEWAY_BASE}/sash/api/v1/me/campaigns/{cid}/claim"
        claim_status, claim_data = _claim_with_busy_retry(claim_url, headers)
        reward: dict[str, Any] = {"campaign": title}
        if claim_status == 200:
            benefit = item.get("benefit") or {}
            amount = benefit.get("amount")
            if claim_data and isinstance(claim_data, dict):
                data_benefit = claim_data.get("benefit") or benefit
                amount = data_benefit.get("amount", amount)
            reward["amount"] = amount
            reward["claimed"] = True
            result["rewards"].append(reward)
        elif claim_status in (409, 400) or _already_claimed(claim_data):
            reward["already"] = True
            result["rewards"].append(reward)
        else:
            reward["error"] = f"HTTP {claim_status}: {_error_message(claim_data)}"
            result["rewards"].append(reward)

    if any(r.get("claimed") for r in result["rewards"]):
        time.sleep(2)  # 等服务端入账后再查询余额
        credits_after = fetch_credits(account)
        result["creditsBefore"] = credits_before
        result["creditsAfter"] = credits_after
        result["status"] = "claimed"
        result["message"] = "; ".join(
            f"{r['campaign']} +{r.get('amount', '?')} Credits" for r in result["rewards"] if r.get("claimed")
        )
    elif result["rewards"] and all(r.get("already") for r in result["rewards"]):
        result["status"] = "already"
        result["message"] = "今日已在其他端领取"
    elif any(r.get("error") for r in result["rewards"]):
        result["status"] = "error"
        result["message"] = "; ".join(r["error"] for r in result["rewards"] if r.get("error"))
    else:
        result["status"] = "dry_run" if dry_run else "no_campaign"
    return result


def _claim_with_busy_retry(url: str, headers: dict, max_attempts: int = 3) -> tuple[int, Any]:
    status: int = 0
    data: Any = None
    for attempt in range(max_attempts):
        try:
            status, data = http_post_json(url, headers)
        except Exception as exc:  # noqa: BLE001 - 网络层失败视为结果未知
            log.warning("claim 网络异常(%s),复查活动状态", exc)
            return 0, None
        if status == 200 or status not in BUSINESS_BUSY_CODES:
            break
        if attempt < max_attempts - 1:
            delay = 5 * (attempt + 1) + random.uniform(0, 2)
            log.info("claim HTTP %s(限流/繁忙),%.1fs 后重试", status, delay)
            time.sleep(delay)
    return status, data


def _already_claimed(data: Any) -> bool:
    if isinstance(data, dict):
        code = str(data.get("errorCode") or data.get("code") or "")
        return "ALREADY" in code.upper() or str(data.get("claimStatus", "")).upper() == "CLAIMED"
    return False


def _error_message(data: Any) -> str:
    if isinstance(data, dict):
        return str(data.get("errorCode") or data.get("message") or data)[:200]
    return str(data)[:200]


# --------------------------------------------------------------------------
# 汇总、状态与通知
# --------------------------------------------------------------------------
def run_all(config: dict, dry_run: bool = False, state_path: Path | None = None) -> dict:
    state = load_state(state_path)
    results = []
    for account in config.get("accounts", []):
        if not account.get("enabled", True):
            results.append({"name": account.get("name", "?"), "status": "disabled"})
            continue
        log.info("== 账号[%s] 开始签到 ==", account.get("name", "?"))
        try:
            res = checkin_account(account, dry_run=dry_run)
        except SystemExit as exc:
            res = {"name": account.get("name", "?"), "status": "error", "message": str(exc)}
        except Exception as exc:  # noqa: BLE001 - 单账号失败不影响其他账号
            res = {"name": account.get("name", "?"), "status": "error", "message": f"{type(exc).__name__}: {exc}"}
        log.info("== 账号[%s] 结果: %s %s ==", res.get("name"), res.get("status"), res.get("message", ""))
        results.append(res)

    summary = {
        "time": datetime.now().isoformat(timespec="seconds"),
        "dryRun": dry_run,
        "results": results,
        "claimed": sum(1 for r in results if r.get("status") == "claimed"),
        "already": sum(1 for r in results if r.get("status") in ("already", "disabled", "no_campaign")),
        "failed": sum(1 for r in results if r.get("status") in ("error", "unauthorized")),
    }
    state["runs"] = (state.get("runs") or [])[-49:] + [summary]
    state["lastRun"] = summary
    for res in results:
        state.setdefault("accounts", {})[str(res.get("name"))] = {
            "status": res.get("status"),
            "message": res.get("message", ""),
            "creditsAfter": res.get("creditsAfter"),
            "time": summary["time"],
        }
    try:
        save_state(state, state_path)
    except OSError as exc:
        log.warning("状态文件写入失败(不影响签到结果): %s", exc)
    _notify(config.get("notify") or {}, summary)
    return summary


def _fmt_summary(summary: dict) -> tuple[str, str]:
    title = (
        f"Qoder 签到:{summary['claimed']} 成功"
        f"/{summary['already']} 跳过/{summary['failed']} 失败"
        + ("(试运行)" if summary.get("dryRun") else "")
    )
    lines = [f"[{r['status']}] {r['name']} {r.get('message', '')}".rstrip() for r in summary["results"]]
    return title, "\n".join(lines)


def _notify(notify_cfg: dict, summary: dict) -> None:
    if not notify_cfg or not notify_cfg.get("enabled"):
        return
    title, content = _fmt_summary(summary)
    kind = (notify_cfg.get("type") or "").lower()
    try:
        if kind == "serverchan":
            key = notify_cfg["sendKey"]
            url = f"https://sctapi.ftqq.com/{key}.send"
            data = urllib.parse.urlencode({"title": title, "desp": content}).encode()
            urllib.request.urlopen(
                urllib.request.Request(url, data=data, headers={"Content-Type": "application/x-www-form-urlencoded"}),
                timeout=15,
            )
        elif kind == "wecom":
            url = notify_cfg["webhook"]
            payload = json.dumps({"msgtype": "text", "text": {"content": f"{title}\n{content}"}}).encode()
            urllib.request.urlopen(
                urllib.request.Request(url, data=payload, headers={"Content-Type": "application/json"}),
                timeout=15,
            )
        elif kind == "telegram":
            token, chat_id = notify_cfg["botToken"], notify_cfg["chatId"]
            url = f"https://api.telegram.org/bot{token}/sendMessage"
            payload = json.dumps({"chat_id": chat_id, "text": f"{title}\n{content}"}).encode()
            urllib.request.urlopen(
                urllib.request.Request(url, data=payload, headers={"Content-Type": "application/json"}),
                timeout=15,
            )
        elif kind == "generic":
            payload = json.dumps({"title": title, "content": content, "summary": summary}, ensure_ascii=False).encode()
            urllib.request.urlopen(
                urllib.request.Request(
                    notify_cfg["webhook"], data=payload, headers={"Content-Type": "application/json"}
                ),
                timeout=15,
            )
        else:
            log.warning("未知通知类型: %s", kind)
            return
        log.info("通知已发送(%s)", kind)
    except Exception as exc:  # noqa: BLE001 - 通知失败不影响签到本身
        log.warning("通知发送失败(%s): %s", kind or "webhook", exc)


# --------------------------------------------------------------------------
# CLI
# --------------------------------------------------------------------------
def _print_status(config: dict, state_path: Path | None = None) -> None:
    state = load_state(state_path)
    print("最近一次运行:")
    last = state.get("lastRun")
    if not last:
        print("  (从未运行)")
    else:
        print(f"  时间: {last.get('time')}" + ("  [试运行]" if last.get("dryRun") else ""))
        for res in last.get("results", []):
            print(f"  [{res.get('status')}] {res.get('name')} {res.get('message', '')}")
    print("\n各账号最近状态:")
    for account in config.get("accounts", []):
        name = str(account.get("name", "?"))
        info = (state.get("accounts") or {}).get(name)
        suffix = " (未启用)" if not account.get("enabled", True) else ""
        if info:
            print(f"  {name}{suffix}: [{info.get('status')}] {info.get('message', '')} @ {info.get('time')}")
        else:
            print(f"  {name}{suffix}: (无记录)")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Qoder CN 每日签到")
    parser.add_argument("command", nargs="?", default="run", choices=["run", "status", "init-config", "login"])
    parser.add_argument("--config", default=str(DEFAULT_CONFIG), help="配置文件路径")
    parser.add_argument("--state", default=str(DEFAULT_STATE), help="状态文件路径")
    parser.add_argument("--dry-run", action="store_true", help="只检查活动状态,不实际领取")
    parser.add_argument("--quiet", action="store_true", help="仅输出错误")
    parser.add_argument("--name", help="login 命令:账号备注名(与已有账号同名则更新)")
    parser.add_argument("--no-browser", action="store_true", help="login 命令:不自动打开浏览器,仅打印登录链接")
    parser.add_argument("--timeout", type=int, default=DEVICE_LOGIN_TIMEOUT, help="login 命令:等待登录确认的秒数")
    args = parser.parse_args(argv)

    setup_logging(logging.WARNING if args.quiet else logging.INFO)

    if args.command == "login":
        try:
            login_and_save(Path(args.config), name=args.name, no_browser=args.no_browser, timeout=args.timeout)
        except KeyboardInterrupt:
            print("\n已取消登录")
            return 130
        except Exception as exc:  # noqa: BLE001
            print(f"[登录失败] {exc}", file=sys.stderr)
            return 1
        return 0

    if args.command == "init-config":
        example = _resource_path("config.example.json")
        target = Path(args.config)
        if not example.exists():
            raise SystemExit(f"[配置错误] 未找到配置模板: {example}")
        if target.exists():
            raise SystemExit(f"[跳过] {target} 已存在,不覆盖")
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(example.read_text(encoding="utf-8"), encoding="utf-8")
        print(f"已生成配置模板: {target}(请编辑填入 token)")
        return 0

    config = load_config(Path(args.config))
    if args.command == "status":
        _print_status(config, Path(args.state))
        return 0

    summary = run_all(config, dry_run=args.dry_run, state_path=Path(args.state))
    title, content = _fmt_summary(summary)
    print(f"\n{title}\n{content}")
    return 1 if summary["failed"] else 0


if __name__ == "__main__":
    raise SystemExit(main())
