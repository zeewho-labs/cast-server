SHELL := /bin/bash
LOOPBACK_DURATION ?= 5s
LOOPBACK_LEVEL ?= info

.PHONY: help vet test check dev build build-windows go-windows serve serve-windows wasm web build-web loopback loopback-starve probe tidy clean

help:
	@echo "make check          # go vet + go test"
	@echo "make dev            # wails dev（热重载）"
	@echo "make build          # 构建当前平台桌面产物"
	@echo "make go-windows     # 只验证 Go 侧 windows/amd64 可编译"
	@echo "make build-windows  # 交叉构建 Windows .exe（macOS 上可用）"
	@echo "make serve          # 构建 headless 的 bin/zeeho-serve"
	@echo "make serve-windows  # 交叉构建 headless 的 Windows .exe（amd64 + arm64）"
	@echo "make wasm           # 编译 cast-core.wasm 并复制待机 H.264 码流到 frontend/public"
	@echo "make web            # 构建 headless Web Bridge 二进制 bin/zeeho-web"
	@echo "make build-web      # 全量构建 Wasm + Frontend 并内嵌打包为单文件 bin/zeeho-web"
	@echo "make loopback       # 跑 loopback 端到端自测"
	@echo "make loopback-starve# 故障注入：首帧空应答，验证会话报废判定"
	@echo "make probe          # 探默认网关的 10930..10939 找真实车机"

vet:
	go vet ./...

test:
	go test ./...

check: vet test

dev:
	wails dev

build:
	wails build -clean

go-windows:
	GOOS=windows GOARCH=amd64 go build ./...

build-windows: go-windows
	wails build -platform windows/amd64

serve:
	go build -o bin/zeeho-serve ./cmd/serve

# headless 端不碰 Wails，依赖图里只有 stdlib + internal + jackpal/gateway，
# 所以两个 Windows 架构都能直接交叉出来，不需要 Windows 机器。
serve-windows:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o bin/zeeho-serve.exe ./cmd/serve
	GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build -o bin/zeeho-serve-arm64.exe ./cmd/serve
	@ls -la bin/*.exe

wasm:
	mkdir -p frontend/public
	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -ldflags="-s -w" -o frontend/public/cast-core.wasm ./wasm/cmd/castwasm
	cp internal/media/assets/standby-1024x600.h264 frontend/public/standby-1024x600.h264

web:
	CGO_ENABLED=0 go build -o bin/zeeho-web ./cmd/web

web-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H=windowsgui" -o bin/zeeho-web-windows-amd64.exe ./cmd/web

build-web: wasm
	cd frontend && npm ci && npm run build
	find internal/web/dist -mindepth 1 ! -name '.gitkeep' -delete 2>/dev/null || true
	cp -R frontend/dist/. internal/web/dist/
	CGO_ENABLED=0 go build -o bin/zeeho-web ./cmd/web

loopback:
	go run ./cmd/loopback -duration $(LOOPBACK_DURATION) -level $(LOOPBACK_LEVEL)

loopback-starve:
	-go run ./cmd/loopback -duration 3s -level info -starve-first-pull

# 探不到车机时退出码是 1（当前网络里没有真车属于正常情况），所以用 - 忽略。
probe:
	-go run ./cmd/probe

tidy:
	go mod tidy

clean:
	rm -rf build/bin frontend/dist
	find internal/web/dist -mindepth 1 ! -name '.gitkeep' -delete 2>/dev/null || true
