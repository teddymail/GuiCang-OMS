#!/usr/bin/env bash
# 一键启动体验模式：无需配置文件、无需云厂商密钥、无需手动设置 PATH。
set -euo pipefail
cd "$(dirname "$0")"

if command -v go >/dev/null 2>&1; then
  GO="go"
elif [ -x "$HOME/go/go1.24.1/bin/go" ]; then
  GO="$HOME/go/go1.24.1/bin/go"
elif [ -x /usr/local/go/bin/go ]; then
  GO="/usr/local/go/bin/go"
elif [ -x /opt/homebrew/bin/go ]; then
  GO="/opt/homebrew/bin/go"
else
  echo "未找到 Go 工具链，请先安装 Go 1.24+" >&2
  exit 1
fi

# 前端构建产物缺失时自动构建（首次）
if [ ! -f internal/api/webui/dist/index.html ]; then
  echo "== 构建前端 =="
  (cd web && npm install && npm run build)
fi

echo "== 启动 demo 服务（Ctrl+C 停止）=="
exec "$GO" run ./cmd/gateway -demo
