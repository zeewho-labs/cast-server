#!/usr/bin/env bash
# macOS / Linux 构建脚本。
#
#   ./scripts/build.sh            # 校验 + 构建当前平台 app
#   ./scripts/build.sh check      # 只跑 vet + test
#   ./scripts/build.sh loopback   # 跑 loopback 自测
#   ./scripts/build.sh probe      # 探默认网关找真实车机
#   ./scripts/build.sh windows    # 交叉构建 Windows .exe
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT="$(pwd)"

have() { command -v "$1" >/dev/null 2>&1; }

check() {
  echo "==> go vet ./..."
  go vet ./...
  echo "==> go test ./..."
  go test ./...
}

build_native() {
  if ! have wails; then
    echo "未找到 wails CLI，请先执行：go install github.com/wailsapp/wails/v2/cmd/wails@latest" >&2
    exit 1
  fi
  echo "==> wails build"
  wails build -clean
  echo "产物目录：$ROOT/build/bin"
  ls -la "$ROOT/build/bin"
}

build_windows() {
  echo "==> GOOS=windows GOARCH=amd64 go build ./...（先确认 Go 侧可编译）"
  GOOS=windows GOARCH=amd64 go build ./...
  # Wails v2.11 的 WebView2Loader 是纯 Go 的，本项目也无 CGO，所以能直接交叉构建。
  echo "==> wails build -platform windows/amd64"
  if wails build -platform windows/amd64; then
    ls -la "$ROOT/build/bin"
  else
    cat >&2 <<'EOF'

交叉构建失败。上面的 GOOS=windows go build 已证明 Go 侧跨平台可编译，
可改在 Windows 机器上执行 scripts/build.ps1（也是产出 NSIS 安装包的唯一途径）。
EOF
    exit 1
  fi
}

loopback() {
  echo "==> loopback 自测"
  go run ./cmd/loopback -duration "${LOOPBACK_DURATION:-5s}" -level "${LOOPBACK_LEVEL:-info}"
}

probe() {
  echo "==> 网关探针（探不到车机时退出码为 1，属正常情况）"
  go run ./cmd/probe || true
}

case "${1:-all}" in
  check) check ;;
  loopback) loopback ;;
  probe) probe ;;
  windows) build_windows ;;
  native) build_native ;;
  all) check && build_native ;;
  *) echo "用法: $0 [all|check|native|windows|loopback|probe]" >&2; exit 2 ;;
esac
