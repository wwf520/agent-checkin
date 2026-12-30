# agent-checkin — Qoder 自动签到部署指南(腾讯云 TencentOS / NAS / 青龙面板)

服务器端运行的是 **纯 Go 静态二进制** `dist/linux/agent-checkin-linux-{amd64,arm64}`,
不依赖 Python、glibc 或任何动态库,适用于 TencentOS Server、CentOS、其他 systemd 发行版及容器。

> ⚠️ 签到活动**每日 10:00(UTC+8)刷新**,所有定时都必须设在 10:05 之后。
> ⚠️ `config.json` 含登录凭证,等同账号密码,请勿外传、不要提交到 git 仓库。

---

## 一、准备 config.json(含多账号)

### 方式 A:直接用程序登录(推荐,无需本机客户端)

程序内置与客户端一致的 device flow(PKCE),打印登录链接后在浏览器里完成短信/扫码/账号登录:

```bash
# 服务器上(安装后,无桌面环境)
su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin login --no-browser --name 账号A'

# 或在 Windows 上先生成 config.json,再上传到服务器
dist\windows\agent-checkin-cli.exe login --config config.json --name 账号A
```

登录成功后 token、refreshToken 自动写入 `config.json`(同名账号更新,新账号追加),支持多账号重复执行。
`--timeout` 可调等待秒数(默认 300),`--config` 可指定配置文件路径。

### 方式 B:从本机 Qoder CN 客户端导入(Windows)

前提:这台电脑上装了 Qoder CN 客户端并已登录。用打包好的托盘软件:

1. 运行 `AgentCheckin.exe` → 右键托盘 → **设置** → **导入本机凭证** → **保存配置**
2. 生成的 `config.json` 在 exe 同目录,上传到服务器的 `/opt/agent-checkin/config.json` 即可

源码运行时等价命令:

```bat
pip install cryptography
python desktop\local_creds.py --update-config
```

多账号:客户端退出重登另一个账号,再次导入/执行(托盘导入会追加;`--update-config` 会替换本机条目)。
机器身份字段是设备维度,多账号可共用同一组设备字段。

### 方式 C:手动抓取 token(云上账号 / 无法操作客户端时)

1. 打开 Qoder 客户端 → 开发者工具(DevTools) → **Network(网络)** 标签,过滤 `campaign`
2. 点客户端左下角用量面板的礼物图标打开活动面板
3. 找到 `campaigns` 请求,复制请求头 `Authorization: Bearer dt-xxxx` 中的 `dt-xxxx`
4. 按下方格式填入 `config.json`(建议一起抓 `Cosy-Machine*` 头填上)

```json
{
  "accounts": [
    { "name": "账号A", "token": "dt-...", "clientVersion": "0.6.2" },
    { "name": "账号B", "token": "dt-...", "machineId": "...", "machineToken": "..." }
  ],
  "notify": { "enabled": false }
}
```

token 失效时引擎会把账号标记为 `unauthorized` 并在通知/日志中提醒,重新用方式 A 登录即可。

---

## 二、部署到腾讯云服务器(TencentOS, systemd,推荐)

### 1. 确认服务器架构并上传项目

```bash
uname -m    # x86_64 用 amd64 二进制,aarch64 用 arm64 二进制
```

在本机执行(建议先改掉服务器初始密码并配置 SSH 密钥登录):

```bash
scp -r agent-checkin root@<服务器IP>:/root/
```

只要上传 `deploy/` 和 `dist/linux/` 也够;若已有 `config.json` 放在项目根目录会一并安装。

### 2. 一键安装

```bash
ssh root@<服务器IP>
cd /root/agent-checkin
sudo bash deploy/install.sh
# 可选: sudo bash deploy/install.sh --config /path/to/config.json --binary /path/to/agent-checkin
```

脚本会:
- 按 CPU 架构选择 `dist/linux/agent-checkin-linux-{amd64,arm64}`,安装到 `/opt/agent-checkin/agent-checkin`
- 创建专用系统用户 `agentcheckin`,配置权限 600,目录 700
- 安装网页控制台 `agent-checkin-web.service`(**0.0.0.0:80**,内置每天定时签到调度,`Restart=always`)
- 停止并禁用旧的 `agent-checkin.timer`(避免与网页控制台内置定时重复;`agent-checkin.service` 仍保留供手动触发)
- 首次部署自动生成网页控制台管理员密码(`web-auth.json`,600 权限),**请保存输出中的密码**
- 有配置则立即触发一次冒烟测试;没有配置会提示先用 `login` 命令或网页控制台完成登录

### 3. 网页控制台

浏览器打开 `http://<服务器IP>/`,使用 `install.sh` 输出的管理员密码登录:

- 总览:账号状态、上次签到、下次自动签到、最近运行
- 账号管理:浏览器登录新账号(device flow)、手动添加/编辑/删除、启用开关、设备指纹
- 定时与通知:修改每日签到时间(立即生效)、配置 Server酱/企业微信/Telegram/通用 Webhook、修改管理员密码
- 运行记录:最近 20 次结果与服务器日志

重置控制台密码:

```bash
su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin web-passwd'
```

> 默认 HTTP 80 端口无 TLS。如不想暴露公网,可用 SSH 隧道本地转发:
> `ssh -L 8080:127.0.0.1:80 root@<服务器IP>`,再访问 `http://127.0.0.1:8080`。

### 3. 首次没有 config.json 时

```bash
su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin login --no-browser --name 账号A'
# 复制终端打印的链接到任意设备打开完成登录,等待提示「登录成功」后:
systemctl start agent-checkin.service
journalctl -u agent-checkin.service -n 50
```

### 4. 验证与常用命令

```bash
systemctl status agent-checkin-web.service           # 网页控制台服务(含内置定时调度)
systemctl start agent-checkin.service                # 手动触发一次签到
journalctl -u agent-checkin-web.service -n 50        # 控制台/定时调度日志
journalctl -u agent-checkin.service -n 50            # 手动签到日志
/opt/agent-checkin/agent-checkin status              # 查看最近运行和各账号状态
tail -f /opt/agent-checkin/logs/checkin-*.log        # 引擎自己的日志
```

看到 `[claimed] 账号名 +100 Credits` 或 `[already] ... CLAIMED` 即为成功。

### 5. 时区注意

脚本会检查时区,如果不是 UTC+8 会提醒。修正:`timedatectl set-timezone Asia/Shanghai`

### 6. 更新 token / 修改配置

```bash
# 服务器内重新登录(同名账号会覆盖更新 token)
su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin login --no-browser --name 账号A'
# 或编辑 /opt/agent-checkin/config.json,保持文件属主 agentcheckin、权限 600
```

每次运行都重新读取 `config.json`,修改后无需重启 timer。

---

## 三、部署到青龙面板

1. 把对应架构的二进制上传/复制到青龙脚本目录,例如 `/ql/data/scripts/agent-checkin`,并 `chmod +x`
2. 准备 `qoder_config.json`(可用方式 A 在本机或容器内登录生成,或手工填写)
3. 新建定时任务,命令填:

```bash
/ql/data/scripts/agent-checkin run --config /ql/data/scripts/qoder_config.json --state /ql/data/scripts/qoder_state.json
```

4. 定时:cron `5 10 * * *`(青龙服务器若为 UTC 时区则写 `5 2 * * *`)
5. 通知:引擎内置 `notify` 配置(Server酱/企业微信/Telegram/通用 webhook),日志写到二进制同目录 `logs/` 或任务目录环境

## 四、部署到 NAS / 群晖计划任务

把对应架构二进制放到 `/volume1/agent-checkin/agent-checkin`(加执行权限),准备同目录 `config.json`,
计划任务脚本:
`/volume1/agent-checkin/agent-checkin run --config /volume1/agent-checkin/config.json`
时间设每天 10:05(注意 NAS 时区)。

---

## 五、安全清单

- [ ] 服务器改掉初始密码:`passwd`,并改用 SSH 密钥登录(禁用密码登录)
- [ ] `config.json` 权限 600、属主 `agentcheckin`(`install.sh` 已处理),不要发给别人
- [ ] 这类程序是非官方接口调用,理论上有风控风险;引擎已模拟客户端指纹、
      单次顺序请求、每天最多几次 GET + 一次 POST,属低调使用
