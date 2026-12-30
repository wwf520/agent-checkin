#!/usr/bin/env bash
# Qoder 自动签到 — Linux 一键部署(腾讯云 TencentOS / CentOS / 其他 systemd 发行版)
#
# 用法(在服务器上):
#   sudo bash install.sh [--config /path/to/config.json] [--binary /path/to/agent-checkin] [--no-test]
#
# 行为:
#   1. 安装静态二进制到 /opt/agent-checkin/agent-checkin(专用系统用户 agentcheckin,配置 600 权限)
#   2. 安装并启动网页控制台服务 agent-checkin-web(默认 0.0.0.0:80,内置每天定时签到调度)
#   3. 停止/禁用旧的 agent-checkin.timer(避免与网页控制台内置定时重复;service 仍可手动触发)
#   4. 首次部署自动生成网页控制台管理员密码(请妥善保存)
#   5. 有配置时立即手动触发一次作为冒烟测试;无配置时提示用内置 login 命令完成登录
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(dirname "$SCRIPT_DIR")"
DEST="/opt/agent-checkin"
SERVICE_USER="agentcheckin"

CONFIG_SRC=""
BINARY_SRC=""
RUN_TEST=1
while [[ $# -gt 0 ]]; do
  case "$1" in
    --config) CONFIG_SRC="$2"; shift 2 ;;
    --binary) BINARY_SRC="$2"; shift 2 ;;
    --no-test) RUN_TEST=0; shift ;;
    *) echo "未知参数: $1"; exit 2 ;;
  esac
done

if [[ "$(id -u)" -ne 0 ]]; then
  echo "请用 sudo 运行: sudo bash $0"; exit 1
fi

arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) BIN_ARCH="amd64" ;;
  aarch64|arm64) BIN_ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构: $arch(仅提供 amd64/arm64 二进制)"; exit 1 ;;
esac

if [[ -z "$BINARY_SRC" ]]; then
  for cand in "$PROJECT_DIR/dist/linux/agent-checkin-linux-$BIN_ARCH" "$SCRIPT_DIR/agent-checkin-linux-$BIN_ARCH"; do
    if [[ -f "$cand" ]]; then BINARY_SRC="$cand"; break; fi
  done
fi
if [[ -z "$BINARY_SRC" || ! -f "$BINARY_SRC" ]]; then
  echo "未找到 Linux $BIN_ARCH 二进制。请确认已上传 dist/linux/agent-checkin-linux-$BIN_ARCH,或用 --binary 指定路径。"
  exit 1
fi

if [[ -z "$CONFIG_SRC" && -f "$PROJECT_DIR/config.json" ]]; then
  CONFIG_SRC="$PROJECT_DIR/config.json"
fi
if [[ -n "$CONFIG_SRC" && ! -f "$CONFIG_SRC" ]]; then
  echo "未找到配置文件 $CONFIG_SRC"
  exit 1
fi
HAS_QODER_ACCOUNTS=1
if [[ -n "$CONFIG_SRC" ]] && command -v python3 >/dev/null 2>&1; then
  python3 - "$CONFIG_SRC" <<'PY' || { echo "config.json 校验失败"; exit 1; }
import json, sys
cfg = json.load(open(sys.argv[1], encoding="utf-8"))
qoder = cfg.get("accounts") or []
wb = (cfg.get("workbuddy") or {}).get("accounts") or []
assert qoder or wb, "accounts 与 workbuddy.accounts 不能都为空"
for a in qoder:
    assert a.get("token"), f"Qoder 账号 {a.get('name','?')} 缺少 token"
for a in wb:
    assert a.get("accessToken"), f"WorkBuddy 账号 {a.get('name','?')} 缺少 accessToken"
PY
  if python3 - "$CONFIG_SRC" <<'PY'
import json, sys
cfg = json.load(open(sys.argv[1], encoding="utf-8"))
sys.exit(0 if cfg.get("accounts") else 1)
PY
  then :; else HAS_QODER_ACCOUNTS=0; fi
fi

echo "==> 检查时区"
TZ_NAME="$(timedatectl show -p Timezone --value 2>/dev/null || cat /etc/timezone 2>/dev/null || echo unknown)"
echo "当前时区: $TZ_NAME"
case "$TZ_NAME" in
  Asia/Shanghai|Asia/Chongqing|Asia/Urumqi|Asia/Hong_Kong|Asia/Macau|*UTC+8*) : ;;
  *) echo "⚠️  活动每日 10:00(UTC+8)刷新,建议执行: timedatectl set-timezone Asia/Shanghai" ;;
esac

echo "==> 部署到 $DEST"
mkdir -p "$DEST"
install -m 0755 -d "$DEST/logs"
install -m 0755 "$BINARY_SRC" "$DEST/agent-checkin"

id -u "$SERVICE_USER" >/dev/null 2>&1 || useradd -r -s /usr/sbin/nologin "$SERVICE_USER"
chown -R "$SERVICE_USER:$SERVICE_USER" "$DEST"
chmod 700 "$DEST" "$DEST/logs"

if [[ -n "$CONFIG_SRC" ]]; then
  install -m 0600 "$CONFIG_SRC" "$DEST/config.json"
  chown "$SERVICE_USER:$SERVICE_USER" "$DEST/config.json"
fi

echo "==> 网页控制台登录密码"
if [[ ! -f "$DEST/web-auth.json" ]]; then
  WEB_PASS_OUT="$(su -s /bin/sh "$SERVICE_USER" -c "$DEST/agent-checkin web-passwd --auth-file $DEST/web-auth.json" 2>&1)" || {
    echo "$WEB_PASS_OUT"
    echo "生成网页控制台密码失败"
    exit 1
  }
  echo "$WEB_PASS_OUT"
  echo "请立即保存上面的控制台登录密码(之后可在控制台「定时与通知」页修改)。"
else
  echo "已存在 $DEST/web-auth.json,保留现有登录密码。"
fi

echo "==> 注册 systemd 单元"
install -m 0644 "$SCRIPT_DIR/agent-checkin.service" /etc/systemd/system/agent-checkin.service
install -m 0644 "$SCRIPT_DIR/agent-checkin.timer" /etc/systemd/system/agent-checkin.timer
install -m 0644 "$SCRIPT_DIR/agent-checkin-web.service" /etc/systemd/system/agent-checkin-web.service
systemctl daemon-reload
# 定时任务由网页控制台服务内置调度接管,禁用旧的独立 timer 避免重复执行
systemctl disable --now agent-checkin.timer 2>/dev/null || true
systemctl enable --now agent-checkin-web.service

echo "==> 部署完成"
systemctl status agent-checkin-web.service --no-pager -l | head -n 12 || true

if [[ ! -f "$DEST/config.json" ]]; then
  echo
  echo "尚未配置账号。请在服务器上执行下面命令完成浏览器登录(把打印的链接复制到任意设备打开):"
  echo "  su -s /bin/sh $SERVICE_USER -c '$DEST/agent-checkin login --no-browser --name 账号A'"
  echo "也可以打开网页控制台后，在「账号管理」页用浏览器登录或手动添加账号。"
  echo "登录成功后触发一次签到最后测试:"
  echo "  systemctl start agent-checkin.service && journalctl -u agent-checkin.service -n 30"
  RUN_TEST=0
fi

if [[ "$RUN_TEST" -eq 1 && "$HAS_QODER_ACCOUNTS" -eq 1 ]]; then
  echo "==> 冒烟测试:立即触发一次(systemd-journald 可查日志)"
  systemctl start agent-checkin.service
  journalctl -u agent-checkin.service --no-pager -n 30 || true
elif [[ "$RUN_TEST" -eq 1 ]]; then
  echo "==> 当前只配置了 WorkBuddy 账号,跳过 Qoder 冒烟测试;可在网页控制台「WorkBuddy 签到」页手动领取一次验证。"
fi

cat <<'TIP'

常用命令:
  网页控制台        http://<服务器IP>/   (管理员密码见上方输出,可在控制台修改)
  查看控制台服务    systemctl status agent-checkin-web.service
  手动触发一次      systemctl start agent-checkin.service
  查看运行日志      journalctl -u agent-checkin.service -n 50
  服务器内登录      su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin login --no-browser --name 账号A'
  查看签到状态      /opt/agent-checkin/agent-checkin status
  重置控制台密码    su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin web-passwd'
  定时时间         在网页控制台「定时与通知」里修改,立即生效
TIP
