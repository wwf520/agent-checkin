# agent-checkin — Qoder 自动签到

Qoder CN「每天领 100 Credits」签到自动化。已打包为**独立程序**:Windows 托盘软件 exe + Linux 静态二进制
(腾讯云 TencentOS / CentOS 可直接运行,无需安装 Python),支持多账号、定时/补签、Windows 系统通知。
桌面设置页采用 [Lucian UX/UI Prompt](https://github.com/Seokwoooo/lucian-uxui-prompt) 设计体系
(浅色/深色随系统主题切换)。

> **重要**:活动**每日 10:00(UTC+8)刷新**,定时任务务必设在 10:05 之后。

## 发布包

```
dist/
├─ windows/
│  ├─ AgentCheckin.exe          # Windows 托盘软件(双击运行,无控制台窗口)
│  └─ agent-checkin-cli.exe     # Windows 命令行工具(run / status / login / init-config)
└─ linux/
   ├─ agent-checkin-linux-amd64 # x86_64 服务器用(TencentOS / CentOS / NAS,静态 ELF 无依赖)
   └─ agent-checkin-linux-arm64 # ARM64 服务器用
```

`config.json`、`state.json`、`logs/` 都放在程序所在目录(首次运行自动创建日志目录)。

## 快速开始

### Windows 桌面端(托盘软件)

1. 把 `dist\windows\AgentCheckin.exe` 放到任意目录(建议单独一个文件夹),双击运行。
2. 首次使用:点击托盘图标(或右键 → **设置**)打开设置页 → 左侧账号栏可 **新增账号** /
   **导入本机凭证**;也可以直接把 `config.json` 放在 exe 同目录。
3. 设置页右上角有 **一键签到** 按钮,点击立即对全部已启用账号执行签到;账号详情里可查看/显示 Token、
   启用开关和设备指纹。之后每日 10:08 自动签到 + 弹系统通知;右键可查看 **签到记录**;
   勾选 **开机自启** 后重启电脑也会自动补签(当天未签到会启动补签)。

命令行版(Debug / 手动执行,不弹托盘):

```bat
dist\windows\agent-checkin-cli.exe login --name 账号A
dist\windows\agent-checkin-cli.exe run --dry-run
dist\windows\agent-checkin-cli.exe run
dist\windows\agent-checkin-cli.exe status
```

### 服务器端(TencentOS / 腾讯云 / 青龙 / NAS)

把 Linux 二进制上传到服务器后一键安装(详见 **[deploy/README-deploy.md](deploy/README-deploy.md)**):

```bash
scp -r agent-checkin root@<服务器IP>:/root/
ssh root@<服务器IP>
cd /root/agent-checkin
sudo bash deploy/install.sh
```

### 网页控制台(服务器部署后)

`install.sh` 会同时安装 `agent-checkin-web` 服务(默认监听 **0.0.0.0:80**,由服务内置定时调度接管,旧 timer 自动停用),
并生成管理员密码。浏览器打开 `http://<服务器IP>/` 登录后可以:

- 总览:账号状态、上次签到结果、下次自动签到时间、最近运行
- 账号管理:浏览器登录新账号(device flow,二维码/短信/账号登录)、手动添加、编辑/启用/删除、设备指纹
- 定时与通知:修改每日签到时间(立即生效)、配置 Server酱 / 企业微信 / Telegram / 通用 Webhook
- 运行记录:最近 20 次结果与服务器日志
- 管理员密码修改(立即生效并使旧会话失效)

> 控制台默认走 HTTP,如对公网暴露建议限制来源 IP 或使用 SSH 隧道转发:
> `ssh -L 8080:127.0.0.1:80 root@<服务器IP>`,然后本地访问 `http://127.0.0.1:8080`。

## 程序内登录(服务器也能用,无需本机客户端)

程序内置与 Qoder 客户端一致的 device flow(PKCE):程序打印登录链接,浏览器完成短信/扫码/账号登录,
程序自动轮询确认并把 token、refreshToken 写入 `config.json`(同名账号更新,新账号追加)。

```bat
rem Windows
dist\windows\agent-checkin-cli.exe login --name 账号A
```

```bash
# Linux 服务器(无桌面环境:复制链接到任意设备打开)
/opt/agent-checkin/agent-checkin login --no-browser --name 账号A
```

`--timeout` 可调等待秒数(默认 300),`--config` 可指定配置文件路径。

## 多账号

`config.json` 的 `accounts[]` 放多个账号即可,逐账号签到、逐账号汇报。
本机账号用托盘"导入本机凭证"或命令行 `login` 添加;其他账号用 `login` 命令或按
[deploy/README-deploy.md](deploy/README-deploy.md) 抓 token。

## WorkBuddy 每日领取积分

网页控制台把 **Qoder 签到** 与 **WorkBuddy 签到** 分成两个独立菜单(各自有总览 / 账号管理 /
定时 / 运行记录),互不影响,可以独立启用、独立定时、独立手动触发。

- 配置写在 `config.json` 的 `workbuddy` 段:`schedule.time`(默认 `09:05`)与 `accounts[]`
  (`name` / `enabled` / `accessToken` / `refreshToken`(可选) / `uid`(可选) / `domain`(可选))。
- 登录:在网页「WorkBuddy 签到 → 账号管理 → 浏览器登录新账号」生成登录链接,完成 WorkBuddy
  登录后自动保存凭证(`/v2/plugin/auth/state` + `/v2/plugin/auth/token`);也可以手动添加。
- 领取逻辑直接调用 WorkBuddy 后端签到接口:`checkin-activity-status` 查状态 → 已领跳过 →
  `daily-checkin` 领取 → 复查状态;accessToken 过期时用 refreshToken 自动续期并写回 `config.json`。
- 状态保存在同目录的 `workbuddy-state.json`,日志与 Qoder 共用 `logs/checkin-YYYYMM.log`,
  通知推送复用全局 `notify` 配置。
- 余额:总览页会显示每个账号的当前剩余 Credits(Qoder 走 `credits-summary`,WorkBuddy 走
  `get-user-resource` 且只统计 `CapacityUnit=credits` 的套餐),进入页面自动刷新,也可点「刷新余额」。
- CLI 版(桌面/命令行)仍只包含 Qoder;WorkBuddy 领取在网页控制台(Go 服务端 `serve`)中提供。

## 工作原理

- 凭证:本机导入时从 Qoder CN 客户端 `auth.v1.dat` 解密(AES-256-GCM,密钥经 DPAPI 封装在
  `Local State`);设备身份来自 `~/.qoder-cn/umid-cache.json`;也可直接走 device flow 登录
- 签到(逆向自客户端 0.6.x,均为非公开内部接口,请随客户端版本更新核对):
  - `GET https://gateway.qoder.com.cn/sash/api/v1/me/campaigns` — 活动列表与领取状态
  - `POST https://gateway.qoder.com.cn/sash/api/v1/me/campaigns/{campaignId}/claim` — 领取
  - `GET https://openapi.qoder.com.cn/sash/api/v1/ai-conversations/credits-summary` — 余额核对
  - 请求头模拟客户端:`Authorization: Bearer` + `Cosy-ClientType: 10` + `Cosy-Machine*` 设备头
- 幂等:以服务端 `claimStatus` 为准(claimed/claimable),当天已签自动跳过,本地/云端双跑不冲突

## 源码结构与构建

```
agent-checkin/
├─ core/agent_checkin.py     # Python 核心引擎(Python 版 CLI / 托盘端共用)
├─ desktop/
│  ├─ tray_app.py            # Windows 托盘常驻入口与定时调度
│  ├─ app_windows.py         # 新增设置页(账号/定时/通知/一键签到)与签到记录窗
│  ├─ ui_theme.py            # Lucian UX/UI Prompt 设计 token 与自绘 Tk 组件
│  ├─ local_creds.py         # 从本机 Qoder CN 客户端解密提取登录凭证
│  └─ toast.py               # Windows 系统通知(三级降级)
├─ server/                   # Go 核心引擎 + 网页控制台 API / 内嵌前端(纯标准库,静态二进制)
├─ deploy/                   # 服务器一键部署脚本、systemd 单元(含 agent-checkin-web)与部署指南
├─ build/                    # 打包脚本(Windows exe / Linux 二进制)
├─ dist/                     # 已构建好的发布包
├─ config.example.json       # 配置样例
└─ config.json               # 你的配置(含凭证,勿外传)
```

重新构建:

```powershell
pip install pyinstaller pystray Pillow cryptography
powershell -ExecutionPolicy Bypass -File build\build_windows.ps1
```

```bash
# 需要 Go 工具链
bash build/build_linux.sh
```

## 常见问题

**token 失效了怎么办?**
引擎会把账号标记为 `unauthorized` 并通知。重新登录:服务器执行
`/opt/agent-checkin/agent-checkin login --no-browser --name 账号A`(同名覆盖),
Windows 运行 `agent-checkin-cli.exe login --name 账号A`,或托盘设置里重新导入本机凭证。

**电脑关机会漏签吗?**
桌面端:开机后若当天 10:08 还没签会自动补签(关机期间当天则漏);
需要不漏签请部署到 7x24 的服务器(主力方案)。

**修改配置要重启吗?**
不用。程序每次运行都重新读 `config.json`;托盘的定时线程分钟级感知配置变化。

## 风险提示

非官方接口调用,理论上有风控/失效风险。引擎按客户端真实指纹低调运行
(每天 2 次 GET + 至多 1 次 POST,带随机延迟),接口变更时需跟随客户端版本更新。
