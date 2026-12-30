agent-checkin — Qoder 自动签到 — 发布包说明

Windows:
  windows\AgentCheckin.exe        托盘软件(双击运行,无控制台)。在任意目录使用,config.json / state.json / logs 会生成在 exe 同目录。
                                  首次使用:右键托盘图标 -> 设置 -> 导入本机凭证(或填写 token) -> 保存。
  windows\agent-checkin-cli.exe   命令行 EXE: run / status / login / init-config。
                                  例: agent-checkin-cli.exe login --name 账号A

TencentOS / Linux 服务器:
  linux\agent-checkin-linux-amd64  x86_64 版静态二进制(无需 Python / glibc 依赖)
  linux\agent-checkin-linux-arm64  ARM64 版静态二进制
  使用 deploy/install.sh 一键安装到 /opt/agent-checkin(详见 deploy/README-deploy.md):
    sudo bash deploy/install.sh
  服务器内登录:
    su -s /bin/sh agentcheckin -c '/opt/agent-checkin/agent-checkin login --no-browser --name 账号A'
  手动签到 / 状态:
    /opt/agent-checkin/agent-checkin run
    /opt/agent-checkin/agent-checkin status

完整说明见 README.md 与 deploy/README-deploy.md。
