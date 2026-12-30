"""本机 Qoder CN 客户端凭证提取(仅 Windows)。

解密链(逆向自 Qoder CN 0.6.x 客户端):
    Local State 的 os_crypt.encrypted_key ──DPAPI──> AES-256-GCM 密钥(32B)
    auth.v1.dat = "v10" + nonce(12B) + AESGCM密文 + tag(16B) ──> JSON 登录态

JSON 结构: {schemaVersion, token, tokenType: "accessToken"|"jobToken",
            refreshToken, expiresAt, user:{id,...}, ...}

依赖: cryptography(AES-GCM);DPAPI 通过 PowerShell 完成,无需 pywin32。
绝不打印完整 token,所有对外输出均需脱敏。
"""
from __future__ import annotations

import base64
import json
import os
import socket
import subprocess
from pathlib import Path
from typing import Any

from cryptography.hazmat.primitives.ciphers.aead import AESGCM

# ---- 客户端常量(与客户端行为保持一致,勿随意改动) ----
APP_VERSION = "0.6.2"
CLIENT_TYPE = 10                      # 桌面端 gl.clientType
OPENAPI_BASE = "https://openapi.qoder.com.cn"
MACHINE_OS = "x86_64_win32"           # arch_platform

ELECTRON_DATA_DIR = Path(os.environ.get("APPDATA", "")) / "com.qodercn.app.stable"
HOME_DATA_DIR = Path.home() / ".qoder-cn"

_PSH = os.path.join(
    os.environ.get("SystemRoot", r"C:\Windows"),
    r"System32\WindowsPowerShell\v1.0\powershell.exe",
)


class CredentialError(RuntimeError):
    """凭证提取失败。"""


def _dpapi_unprotect(blob: bytes) -> bytes:
    """用当前用户上下文的 DPAPI 解密 blob(通过 PowerShell,零第三方依赖)。"""
    if not blob:
        raise CredentialError("DPAPI 输入为空")
    script = (
        "$ErrorActionPreference='Stop';"
        "Add-Type -AssemblyName System.Security;"
        "$in=[Console]::In.ReadToEnd().Trim();"
        "$b=[Convert]::FromBase64String($in);"
        "[Console]::Out.Write([Convert]::ToBase64String("
        "[Security.Cryptography.ProtectedData]::Unprotect($b,$null,'CurrentUser')))"
    )
    proc = subprocess.run(
        [_PSH, "-NoProfile", "-NonInteractive", "-Command", script],
        input=base64.b64encode(blob).decode(),
        capture_output=True,
        text=True,
        timeout=20,
    )
    if proc.returncode != 0 or not proc.stdout.strip():
        raise CredentialError(f"DPAPI 解密失败: {proc.stderr.strip() or proc.returncode}")
    return base64.b64decode(proc.stdout.strip())


def _load_os_crypt_key(electron_dir: Path) -> bytes:
    """从 Local State 提取并 DPAPI 解出 32 字节 AES 密钥。"""
    state_path = electron_dir / "Local State"
    try:
        state = json.loads(state_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise CredentialError(f"读取 Local State 失败: {exc}") from exc
    enc_key_b64 = state.get("os_crypt", {}).get("encrypted_key")
    if not enc_key_b64:
        raise CredentialError("Local State 中没有 os_crypt.encrypted_key")
    enc_key = base64.b64decode(enc_key_b64)
    if enc_key[:5] != b"DPAPI":
        raise CredentialError("encrypted_key 缺少 DPAPI 前缀")
    key = _dpapi_unprotect(enc_key[5:])
    if len(key) != 32:
        raise CredentialError(f"解出的 AES 密钥长度异常: {len(key)}")
    return key


def _decrypt_v10_dat(key: bytes, path: Path) -> dict[str, Any]:
    """解密 "v10" + nonce(12) + ciphertext + tag(16) 格式的 .dat 文件。"""
    raw = path.read_bytes()
    if len(raw) < 3 + 12 + 16:
        raise CredentialError(f"{path.name} 长度异常: {len(raw)}")
    candidates = []
    if raw[:3] == b"v10":
        candidates.append(3)
    if raw[:4] == b"v105":
        candidates.append(4)
    if not candidates:
        raise CredentialError(f"{path.name} 缺少 v10 魔数: {raw[:8]!r}")
    last_err: Exception | None = None
    for prefix in candidates:
        nonce = raw[prefix : prefix + 12]
        body = raw[prefix + 12 :]
        try:
            plain = AESGCM(key).decrypt(nonce, body, None)
            return json.loads(plain.decode("utf-8"))
        except Exception as exc:  # noqa: BLE001 - 尝试多种前缀后统一报错
            last_err = exc
    raise CredentialError(f"{path.name} AES-GCM 解密失败: {last_err}")


def read_machine_identity() -> dict[str, str]:
    """读取设备身份(machineToken/machineCode/machineType/machineId),全部来自本机明文缓存。"""
    ident: dict[str, str] = {}
    try:  # Cosy-MachineHostname:仅保留可打印 ASCII,与客户端清洗逻辑一致
        hostname = socket.gethostname().strip()
        if hostname and all(0x20 <= ord(ch) <= 0x7E for ch in hostname):
            ident["machineHostname"] = hostname
    except OSError:
        pass
    umid = HOME_DATA_DIR / "umid-cache.json"
    if umid.exists():
        try:
            data = json.loads(umid.read_text(encoding="utf-8"))
            info = data.get("info") if isinstance(data, dict) else None
            info = info if isinstance(info, dict) else data
            for field in ("machineToken", "machineCode", "machineType"):
                value = info.get(field)
                if isinstance(value, str) and value:
                    ident[field] = value
        except (OSError, json.JSONDecodeError):
            pass
    for candidate in (HOME_DATA_DIR / ".auth" / "machine_id", ELECTRON_DATA_DIR / "auth.machine-id"):
        if candidate.exists() and "machineId" not in ident:
            try:
                value = candidate.read_text(encoding="utf-8").strip()
                if value:
                    ident["machineId"] = value
            except OSError:
                pass
    return ident


def read_account_status() -> dict[str, Any]:
    """读取登录状态摘要(logged_in/name/userId/product/version)。"""
    status_path = HOME_DATA_DIR / ".qoder-app-status.json"
    try:
        return json.loads(status_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return {}


def collect_local_account() -> dict[str, Any]:
    """提取本机已登录 Qoder CN 账号的完整凭证(用于托盘端与导入云端配置)。"""
    auth_path = ELECTRON_DATA_DIR / "auth.v1.dat"
    if not auth_path.exists():
        raise CredentialError(f"未找到登录态文件: {auth_path}")
    key = _load_os_crypt_key(ELECTRON_DATA_DIR)
    auth = _decrypt_v10_dat(key, auth_path)

    token = auth.get("token")
    if not isinstance(token, str) or not token:
        raise CredentialError("登录态中没有 token 字段")
    user = auth.get("user") or {}
    ident = read_machine_identity()
    status = read_account_status()

    return {
        "name": status.get("name") or user.get("name") or user.get("id", "本机账号"),
        "userId": user.get("id") or status.get("userId"),
        "token": token,
        "tokenType": auth.get("tokenType") or "accessToken",
        "refreshToken": auth.get("refreshToken"),
        "expiresAt": auth.get("expiresAt"),
        **ident,
        "clientVersion": status.get("version") or APP_VERSION,
        "source": "local",
    }


def mask(value: str | None, keep: int = 8) -> str:
    """脱敏展示凭证。"""
    if not value:
        return "<空>"
    return value[:keep] + f"...[{len(value)}字符]"


def update_config_with_local(config_path: str | Path) -> dict:
    """把本机客户端凭证写入/更新到 config.json(替换 source=local 的条目)。

    用途:桌面端不开托盘、或准备拷贝到服务器的配置文件。
    """
    config_path = Path(config_path)
    try:
        cfg = json.loads(config_path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        cfg = {}
    except json.JSONDecodeError as exc:
        raise CredentialError(f"{config_path} 不是合法 JSON: {exc}") from exc

    accounts = [a for a in cfg.get("accounts", []) if a.get("source") != "local"]
    accounts.insert(0, collect_local_account())
    cfg["accounts"] = accounts
    cfg.setdefault("notify", {"enabled": False})
    config_path.parent.mkdir(parents=True, exist_ok=True)
    config_path.write_text(json.dumps(cfg, ensure_ascii=False, indent=2), encoding="utf-8")
    try:
        config_path.chmod(0o600)
    except OSError:
        pass
    return cfg


if __name__ == "__main__":
    import sys

    if "--update-config" in sys.argv:
        idx = sys.argv.index("--update-config")
        default_target = Path(__file__).resolve().parent.parent / "config.json"
        target = sys.argv[idx + 1] if len(sys.argv) > idx + 1 else default_target
        cfg = update_config_with_local(target)
        names = [a.get("name") for a in cfg.get("accounts", [])]
        print(f"已写入 {Path(target).resolve()},当前账号: {names}")
    else:
        # 自检:解密并打印脱敏摘要,绝不输出完整凭证
        acct = collect_local_account()
        safe = {k: (mask(v) if k in ("token", "refreshToken") else v) for k, v in acct.items()}
        print(json.dumps(safe, ensure_ascii=False, indent=2, default=str))
