#!/usr/bin/env bash
# 构建 Linux 服务器静态二进制(需要 Go 工具链,纯标准库,CGO_DISABLED)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
command -v go >/dev/null 2>&1 || { echo "未找到 go 工具链，请先安装 Go"; exit 1; }

mkdir -p "$ROOT/dist/linux"
cd "$ROOT/server"
for arch in amd64 arm64; do
  echo "==> building linux/$arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w" \
    -o "$ROOT/dist/linux/agent-checkin-linux-$arch" .
done
ls -lh "$ROOT/dist/linux"
