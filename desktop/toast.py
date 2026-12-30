"""Windows 系统通知,三级降级:winotify → PowerShell WinRT Toast → 仅日志。

均不阻塞主线程逻辑;任何一级失败自动尝试下一级。
"""
from __future__ import annotations

import logging
import os
import subprocess

log = logging.getLogger("agent-checkin.toast")

_PSH = os.path.join(
    os.environ.get("SystemRoot", r"C:\Windows"),
    r"System32\WindowsPowerShell\v1.0\powershell.exe",
)
# 借用 PowerShell 的 AppUserModelID 弹原生 Toast(Win10/11 通用,零依赖)
_AUMID = r"{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe"


def _esc(text: str) -> str:
    return text.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


def _toast_via_winotify(title: str, message: str, duration: str = "short") -> bool:
    try:
        from winotify import Notification, audio  # type: ignore

        toast = Notification(app_id="Qoder 自动签到", title=title, msg=message, duration=duration)
        toast.set_audio(audio.Silent, loop=False)
        toast.show()
        return True
    except ImportError:
        return False
    except Exception as exc:  # noqa: BLE001
        log.debug("winotify 失败: %s", exc)
        return False


def _toast_via_powershell(title: str, message: str) -> bool:
    script = f"""
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml('<toast><visual><binding template="ToastText02"><text id="1">{_esc(title)}</text><text id="2">{_esc(message)}</text></binding></visual></toast>')
$toast = New-Object Windows.UI.Notifications.ToastNotification $xml
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{_AUMID}').Show($toast)
"""
    try:
        proc = subprocess.run(
            [_PSH, "-NoProfile", "-NonInteractive", "-Command", script],
            capture_output=True,
            text=True,
            timeout=15,
        )
        return proc.returncode == 0
    except Exception as exc:  # noqa: BLE001
        log.debug("PowerShell Toast 失败: %s", exc)
        return False


def show_toast(title: str, message: str) -> bool:
    """弹 Windows 通知;返回是否成功(失败时调用方应有日志兜底)。"""
    if _toast_via_winotify(title, message):
        return True
    if _toast_via_powershell(title, message):
        return True
    log.info("[通知降级为日志] %s | %s", title, message)
    return False


if __name__ == "__main__":
    ok = show_toast("Qoder 自动签到", "这是一条测试通知 ✅")
    print("toast:", ok)
