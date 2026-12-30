# agent-checkin

Qoder 与 WorkBuddy 每日签到 / 积分领取工具，支持多账号、定时自动签到与补签。

## 功能

- **Qoder**：每日 Credits 自动领取，支持浏览器登录或导入本机凭证
- **WorkBuddy**：每日积分自动领取，支持浏览器登录与 token 自动续期（在网页控制台中使用）
- 多账号管理、定时签到、一键签到、启动补签
- 网页控制台：账号管理、定时设置、运行记录、余额查看
- 系统通知：Server酱 / 企业微信 / Telegram / Webhook

> 每日活动 10:00（UTC+8）刷新，定时任务请设在 10:05 之后。

## 安装

推荐使用 AI Agent 辅助安装，把下面的提示词直接发给 Agent 即可：

> 请帮我安装并配置 https://github.com/wwf520/agent-checkin，完成：
> 1. 根据当前系统选用对应的 Windows 可执行文件或 Linux 二进制，服务器可运行 deploy/install.sh 一键安装
> 2. 引导我登录 Qoder 与 WorkBuddy 账号，并配置每日自动签到时间（10:05 之后）
> 3. 启动服务并验证网页控制台可访问、签到状态正常
> 4. 妥善保管 config.json（含登录凭证），不要提交到 Git 或分享给他人

## 注意

- `config.json` 含账号凭证，请勿外传或提交到仓库。
- 调用非官方接口，存在失效风险，需要随客户端版本更新。
