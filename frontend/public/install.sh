#!/usr/bin/env sh
set -eu

REPO="zeewho-labs/cast-server"
INSTALL_DIR="${ZEEHO_INSTALL_DIR:-$HOME/.local/bin}"
BIN_PATH="$INSTALL_DIR/zeeho-web"
NO_RUN=0

for arg in "$@"; do
  if [ "$arg" = "--no-run" ]; then
    NO_RUN=1
  fi
done

UNAME_S="$(uname -s)"
case "$UNAME_S" in
  Darwin) OS="darwin" ;;
  Linux)  OS="linux" ;;
  *)
    echo "Unsupported OS: $UNAME_S" >&2
    exit 1
    ;;
esac

UNAME_M="$(uname -m)"
case "$UNAME_M" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64)  ARCH="amd64" ;;
  *)
    echo "Unsupported architecture: $UNAME_M" >&2
    exit 1
    ;;
esac

ASSET="zeeho-web-${OS}-${ARCH}"
URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"

mkdir -p "$INSTALL_DIR"
TMP_BIN="${BIN_PATH}.tmp.$$"
trap 'rm -f "$TMP_BIN"' EXIT

echo "Downloading ${ASSET} -> ${BIN_PATH}..."
curl -fL --progress-bar "$URL" -o "$TMP_BIN"
chmod +x "$TMP_BIN"
mv -f "$TMP_BIN" "$BIN_PATH"
trap - EXIT

if [ "$OS" = "darwin" ]; then
  xattr -d com.apple.quarantine "$BIN_PATH" 2>/dev/null || true
fi

echo "Installed ${BIN_PATH}"
if [ "$NO_RUN" -eq 1 ]; then
  echo "Run: ${BIN_PATH} -http :8080"
  exit 0
fi

if [ "$OS" = "darwin" ]; then
  echo "Starting ${BIN_PATH} in menu bar..."
  nohup "$BIN_PATH" -http :8080 >/dev/null 2>&1 &
  echo "Running in menu bar (http://127.0.0.1:8080)"
  exit 0
fi

echo "Starting ${BIN_PATH} -http :8080 (Ctrl+C to stop)..."
exec "$BIN_PATH" -http :8080
