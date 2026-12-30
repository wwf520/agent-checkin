#!/usr/bin/env python3
"""Qoder 自动签到 — Windows 托盘常驻小程序。

- 托盘菜单:立即签到 / 签到记录 / 设置 / 开机自启 / 退出
- 点击或双击托盘图标打开设置;设置页内提供一键签到
- 每日定时自动签到(默认 10:08,活动每日 10:00 UTC+8 刷新)+ 启动补签
- 签到结果弹 Windows 系统通知
- 依赖:pystray、Pillow(cryptography 仅"从本机导入凭证"需要)

运行: python tray_app.py   (常驻建议用 pythonw.exe 运行,无控制台窗口)
"""
from __future__ import annotations

import logging
import os
import queue
import socket
import sys
import threading
import time
from datetime import datetime, timedelta
from pathlib import Path

import pystray
from PIL import Image, ImageDraw

if getattr(sys, "frozen", False):
    PROJECT_ROOT = Path(sys.executable).resolve().parent
else:
    PROJECT_ROOT = Path(__file__).resolve().parent.parent
    sys.path.insert(0, str(PROJECT_ROOT / "core"))
    sys.path.insert(0, str(PROJECT_ROOT / "desktop"))

import agent_checkin as core  # noqa: E402
import toast  # noqa: E402
from app_windows import (  # noqa: E402
    DEFAULT_SCHEDULE,
    RecordsWindow,
    SettingsWindow,
    load_config,
)

STATE_PATH = core.DEFAULT_STATE
LOG_DIR = core.LOG_DIR
RUN_KEY = r"Software\Microsoft\Windows\CurrentVersion\Run"
RUN_VALUE_NAME = "AgentCheckinTray"

log = logging.getLogger("agent-checkin.tray")


def schedule_time(cfg: dict) -> tuple[int, int]:
    raw = str(cfg.get("schedule", {}).get("time") or DEFAULT_SCHEDULE)
    try:
        hh, mm = raw.split(":")[:2]
        return max(0, min(23, int(hh))), max(0, min(59, int(mm)))
    except ValueError:
        return 10, 8


# ---------------------------------------------------------------------------
# 开机自启(注册表 HKCU Run)
# ---------------------------------------------------------------------------
def autostart_enabled() -> bool:
    try:
        import winreg

        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, RUN_KEY) as key:
            winreg.QueryValueEx(key, RUN_VALUE_NAME)
            return True
    except (OSError, ImportError):
        return False


def set_autostart(enable: bool) -> bool:
    try:
        import winreg

        if enable:
            if getattr(sys, "frozen", False):
                cmd = f'"{Path(sys.executable).resolve()}"'
            else:
                python = sys.executable.replace("python.exe", "pythonw.exe") or sys.executable
                cmd = f'"{python}" "{Path(__file__).resolve()}"'
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, RUN_KEY, 0, winreg.KEY_SET_VALUE) as key:
                winreg.SetValueEx(key, RUN_VALUE_NAME, 0, winreg.REG_SZ, cmd)
        else:
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, RUN_KEY, 0, winreg.KEY_SET_VALUE) as key:
                try:
                    winreg.DeleteValue(key, RUN_VALUE_NAME)
                except FileNotFoundError:
                    pass
        return True
    except OSError as exc:
        log.warning("开机自启设置失败: %s", exc)
        return False


# ---------------------------------------------------------------------------
# 托盘图标(Pillow 程序化绘制,无需资源文件)
# ---------------------------------------------------------------------------
def make_icon(color: str = "#6452E3", mark: str = "check") -> Image.Image:
    img = Image.new("RGBA", (64, 64), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)
    draw.rounded_rectangle((2, 6, 62, 58), radius=12, fill=color)
    draw.rounded_rectangle((2, 6, 62, 20), radius=12, fill=color)
    draw.rectangle((2, 14, 62, 20), fill=color)
    if mark == "check":
        draw.line([(18, 34), (29, 45), (47, 26)], fill="white", width=7, joint="curve")
    else:  # "!" 错误标记
        draw.line([(32, 28), (32, 44)], fill="white", width=7)
        draw.ellipse((28, 48, 36, 54), fill="white")
    return img


ICON_OK = None
ICON_ERR = None


# ---------------------------------------------------------------------------
# 后台任务
# ---------------------------------------------------------------------------
class CheckinApp:
    def __init__(self) -> None:
        self.ui_queue: queue.Queue = queue.Queue()
        self.busy = threading.Lock()
        self.stop_event = threading.Event()
        self.icon: pystray.Icon | None = None
        self.last_summary: dict | None = None
        self._settings_open = False

    # ---- 签到执行 ----
    def run_checkin(self, source: str = "手动") -> None:
        if not self.busy.acquire(blocking=False):
            toast.show_toast("Qoder 自动签到", "已有签到正在进行,请稍候…")
            return

        def worker() -> None:
            try:
                log.info("[%s] 开始签到", source)
                cfg = load_config()
                if not cfg["accounts"]:
                    toast.show_toast("Qoder 自动签到", "还没有配置账号，请点击托盘图标打开设置添加")
                    return
                summary = core.run_all(cfg)
                self.last_summary = summary
                self.notify_summary(summary)
            except SystemExit as exc:
                toast.show_toast("Qoder 自动签到", str(exc).splitlines()[0])
            except Exception as exc:  # noqa: BLE001
                log.exception("签到异常")
                toast.show_toast("Qoder 自动签到", f"签到异常: {exc}")
            finally:
                self.busy.release()
                self.update_menu()

        threading.Thread(target=worker, name="checkin-worker", daemon=True).start()

    def notify_summary(self, summary: dict) -> None:
        title, content = core._fmt_summary(summary)
        if summary["failed"]:
            title = "签到失败 · " + title
        elif summary["claimed"]:
            title = "签到成功 · " + title
        else:
            title = "签到完成 · " + title
        toast.show_toast(title, content)

    # ---- 定时调度 ----
    def _next_run_time(self, cfg: dict) -> datetime:
        hh, mm = schedule_time(cfg)
        now = datetime.now()
        candidate = now.replace(hour=hh, minute=mm, second=0, microsecond=0)
        if candidate <= now:
            candidate += timedelta(days=1)
        return candidate

    def _need_catchup(self, cfg: dict) -> bool:
        hh, mm = schedule_time(cfg)
        boundary = datetime.now().replace(hour=hh, minute=mm, second=0, microsecond=0)
        state = core.load_state(STATE_PATH)
        last = state.get("lastRun") or {}
        last_time = last.get("time")
        if not last_time:
            return datetime.now() >= boundary
        try:
            return datetime.fromisoformat(last_time) < boundary
        except ValueError:
            return True

    def scheduler_loop(self) -> None:
        # 启动补签:今天已过签到时间但今天还没跑过 → 立即补
        try:
            if self._need_catchup(load_config()):
                log.info("启动补签:今天尚未签到")
                self.run_checkin("启动补签")
        except Exception:  # noqa: BLE001
            log.exception("启动补签判断失败")

        while not self.stop_event.is_set():
            try:
                next_run = self._next_run_time(load_config())
            except Exception:  # noqa: BLE001
                next_run = datetime.now() + timedelta(minutes=30)
            wait = (next_run - datetime.now()).total_seconds()
            log.info("下次自动签到: %s", next_run.strftime("%Y-%m-%d %H:%M"))
            self.update_menu()
            # 分片睡眠,便于退出与配置变更即时生效
            deadline = time.time() + max(0.0, wait)
            while time.time() < deadline and not self.stop_event.is_set():
                time.sleep(min(5, deadline - time.time()) or 0.1)
            if self.stop_event.is_set():
                return
            if datetime.now() >= next_run - timedelta(seconds=2):
                self.run_checkin("定时")

    # ---- 菜单动态文案 ----
    def menu_status_text(self, *_args) -> str:
        if self.busy.locked():
            return "正在签到…"
        state = core.load_state(STATE_PATH)
        last = state.get("lastRun") or {}
        results = last.get("results") or []
        if results:
            head = results[0]
            return f"上次:{head.get('name')} [{head.get('status')}]"
        return "尚未签到"

    def update_menu(self) -> None:
        if self.icon:
            try:
                self.icon.update_menu()
            except Exception:  # noqa: BLE001
                pass

    # ---- 托盘 ----
    def build_icon(self) -> pystray.Icon:
        menu = pystray.Menu(
            pystray.MenuItem("立即签到", lambda *_: self.run_checkin("手动")),
            pystray.MenuItem(self.menu_status_text, None, enabled=False),
            pystray.Menu.SEPARATOR,
            pystray.MenuItem("签到记录…", lambda *_: self.ui_queue.put("records")),
            pystray.MenuItem("设置…", self._open_settings, default=True),
            pystray.MenuItem(
                "开机自启",
                self._toggle_autostart,
                checked=lambda _item: autostart_enabled(),
            ),
            pystray.Menu.SEPARATOR,
            pystray.MenuItem("退出", lambda *_: self.icon.stop()),
        )
        return pystray.Icon("agent-checkin", ICON_OK, "Qoder 自动签到", menu)

    def _open_settings(self, *_args) -> None:
        if self._settings_open:
            return
        self._settings_open = True
        self.ui_queue.put("settings")

    def _toggle_autostart(self, _icon, _item) -> None:
        enable = not autostart_enabled()
        ok = set_autostart(enable)
        toast.show_toast(
            "Qoder 自动签到",
            "已开启开机自启" if enable and ok else
            "已关闭开机自启" if not enable and ok else "设置开机自启失败,请查看日志",
        )

    # ---- UI 线程 ----
    def ui_loop(self) -> None:
        while True:
            kind = self.ui_queue.get()
            try:
                if kind == "records":
                    RecordsWindow()
                elif kind == "settings":
                    try:
                        SettingsWindow(
                            on_saved=self.update_menu,
                            on_checkin=lambda: self.run_checkin("设置页签到"),
                            is_busy=lambda: self.busy.locked(),
                        )
                    finally:
                        self._settings_open = False
            except Exception:  # noqa: BLE001
                log.exception("界面窗口异常")


# ---------------------------------------------------------------------------
# 入口
# ---------------------------------------------------------------------------
def setup_logging() -> None:
    LOG_DIR.mkdir(parents=True, exist_ok=True)
    logfile = LOG_DIR / f"tray-{datetime.now():%Y%m}.log"
    fmt = logging.Formatter("%(asctime)s %(levelname)s %(message)s")
    handlers: list[logging.Handler] = [logging.FileHandler(logfile, encoding="utf-8")]
    if sys.stdout is not None and not sys.executable.endswith("pythonw.exe"):
        handlers.append(logging.StreamHandler(sys.stdout))
    root = logging.getLogger()
    root.setLevel(logging.INFO)
    for h in handlers:
        h.setFormatter(fmt)
        root.addHandler(h)


def main() -> int:
    if "--help" in sys.argv:
        print(__doc__)
        return 0
    # 单实例保护
    try:
        guard_port = int(os.environ.get("AGENTCHECKIN_PORT", "41975"))
    except ValueError:
        guard_port = 41975
    guard = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    try:
        guard.bind(("127.0.0.1", guard_port))
    except OSError:
        print("托盘程序已在运行(如未看到图标请检查任务栏或任务管理器)")
        return 1

    setup_logging()
    global ICON_OK, ICON_ERR
    ICON_OK = make_icon("#6452E3")
    ICON_ERR = make_icon("#C3344C", mark="bang")

    app = CheckinApp()
    app.icon = app.build_icon()
    threading.Thread(target=app.scheduler_loop, name="scheduler", daemon=True).start()
    threading.Thread(target=app.ui_loop, name="ui", daemon=True).start()
    log.info("托盘程序启动")
    try:
        app.icon.run()
    except KeyboardInterrupt:
        pass
    finally:
        app.stop_event.set()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
