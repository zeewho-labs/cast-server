SHELL := /bin/bash
LOOPBACK_DURATION ?= 5s
LOOPBACK_LEVEL ?= info

.PHONY: help vet test check dev build build-windows go-windows serve serve-windows loopback loopback-starve probe tidy clean

help:
	@echo "make check          # go vet + go test"
	@echo "make dev            # wails dev（热重载）"
	@echo "make build          # 构建当前平台桌面产物"
	@echo "make go-windows     # 只验证 Go 侧 windows/amd64 可编译"
	@echo "make build-windows  # 交叉构建 Windows .exe（macOS 上可用）"
	@echo "make serve          # 构建 headless 的 bin/zeeho-serve"
	@echo "make serve-windows  # 交叉构建 headless 的 Windows .exe（amd64 + arm64）"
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
