# ZEEHO Cast Server

[![CI](https://github.com/zeewho-labs/cast-server/actions/workflows/ci.yml/badge.svg)](https://github.com/zeewho-labs/cast-server/actions/workflows/ci.yml)
[![Deploy GitHub Pages](https://github.com/zeewho-labs/cast-server/actions/workflows/pages.yml/badge.svg)](https://github.com/zeewho-labs/cast-server/actions/workflows/pages.yml)

**EasyConnection / ZEEHO 投屏协议浏览器 Wasm 渲染服务端** — 将车机（Head Unit）协议栈与高性能浏览器渲染解耦：宿主机运行零 CGO、零 Wails 的 Go 无头网桥（`cmd/web`），浏览器端在独立 Web Worker 内完成零分配 Go `wasip1/wasm` 码流解析、WebCodecs 硬件解码与 WebGL2 零拷贝呈像。

- **在线体验（GitHub Pages）**：<https://zeewho-labs.github.io/cast-server/>

---

## 核心特性

- **Go `wasip1/wasm` 零分配核心**：基于 Go 原生 `-buildmode=c-shared` + `//go:wasmexport` 构建，全部热路径缓冲固定在静态线性内存（`.bss`），`0 B/op`、`0 allocs/op`，支持 Annex-B 3B/4B 起始码解析、Baseline/Main/High SPS Exp-Golomb 裁切宽高提取、`avcC` 动态重建、IDR 门控与 96B 实时遥测。
- **WebCodecs + WebGL2 零拷贝渲染**：独立 Web Worker 独占 WebSocket、Wasm、`VideoDecoder` 与 `OffscreenCanvas`（WebGL2 `texImage2D` 直传 `VideoFrame`，自动回退 Canvas2D），**无 `SharedArrayBuffer` / COOP-COEP 依赖**，可直接托管于 GitHub Pages。
- **极简自解释座舱 UI**：4 个轻量 Svelte 组件构成满屏 OBD/座舱黑镜视口、动态宽高比阳极氧化边框、2 Hz 氛围背光采样、自动淡出底部悬浮 HUD 胶囊，界面零提示文案、零悬浮 tooltip。
- **兼容官版 ZEEHO 3.0.5 扫码直连**：待机画面内置纯离线 ISO/IEC 18004 高对比度二维码，使用官方 ZEEHO App「扫一扫」即可自动入网并发现投屏服务。
- **多路径发现与反向触控**：支持局域网 mDNS 自动广播（`EasyConn._EasyConn._tcp`）+ TCP 探针学习、同机 iOS Simulator `AllowSelfProbe`、以及前端一键指定目标 `Client IP`；支持画布直触反向回注（`down`/`move`/`up` -> EasyConn `REQ_SCREEN_EVENT(32)`）与 GPU 涟漪反馈。
- **锁屏高可用韧性**：单槽 `pendingFrame` 杜绝 `VideoFrame` 泄漏，背压丢帧直达关键帧（`wasm_arm_idr_gate`），支持 `FlagStreamReset` 会话重建、动态 SPS/PPS 变更无缝重配与 `VideoDecoder` 异常自愈。

---

## 快速开始

### 方式一：纯浏览器离线 Demo（零后端）

直接访问 **<https://zeewho-labs.github.io/cast-server/>**：

- 未检测到本地网桥时自动静默切换到 **`Demo`** 模式，不弹报错横幅。
- 点击 **`Start`** 即可在浏览器内运行完整 `cast-core.wasm` → WebCodecs → WebGL2 流水线（内置 `standby-1024x600.h264` 30fps 循环渲染），也支持将本地 `.h264` 文件直接拖入屏幕区域播放。

### 方式二：本地无头 Go 网桥（真机 / 模拟器投屏）

**一键下载并启动预编译单文件**（无需本地安装 Go / Node，自动从 [GitHub Releases](https://github.com/zeewho-labs/cast-server/releases/latest) 拉取对应架构并启动）：

```sh
# macOS / Linux（默认安装到 ~/.local/bin/zeeho-web 并直接启动，加 --no-run 仅安装）
curl -fsSL https://zeewho-labs.github.io/cast-server/install.sh | sh
```

```powershell
# Windows PowerShell（默认安装到 %LOCALAPPDATA%\zeeho-cast-server\zeeho-web.exe 并启动）
irm https://zeewho-labs.github.io/cast-server/install.ps1 | iex
```

或从源码自行构建（依赖 Go 1.25+、Node.js 22+）：

```bash
# 全量构建 cast-core.wasm + 前端静态资源并打包单文件二进制 bin/zeeho-web
make build-web

# 启动网桥（默认自动开启 HU 接收端、mDNS 广播与 TCP 10930 探针）
./bin/zeeho-web -http :8080 -ssid "<当前Wi-Fi名称>"
```

随后可任选以下两种入口打开浏览器页面：

1. **本地内置页面**：打开 `http://127.0.0.1:8080/`（自动连接同源 `ws://127.0.0.1:8080/ws`）。
2. **GitHub Pages 直连本地网桥**：打开 `https://zeewho-labs.github.io/cast-server/`（默认连接 `ws://127.0.0.1:8080/ws`，也可通过 `?bridge=127.0.0.1:9090` 或右上/底部齿轮内 `Bridge` 覆盖）。

> **浏览器与系统说明**
> - **Chrome Local Network Access**：从 HTTPS（GitHub Pages）访问本地 `ws://127.0.0.1:8080/ws` 时，Chrome 142+ 会弹出一次本地网络访问授权提示，点击「允许」即可。
> - **macOS Sonoma+ Wi-Fi SSID 隐私限制**：无定位权限时系统会隐藏或返回 `<redacted>`，网桥会自动过滤该占位值；此时通过 `-ssid "<Wi-Fi名>"` 启动或在待机卡片 **`SSID`** 输入框键入当前 Wi-Fi 名即可立即生成官方兼容二维码（自动记忆于浏览器 `localStorage`）。

### 方式三：前后端热重载开发

```bash
# 终端 1：构建 Wasm 并启动 Go 网桥
make wasm
go run ./cmd/web -http :8080 -ssid "<Wi-Fi名称>"

# 终端 2：启动 Vite 开发服务器（已配置 /ws 与 /api 代理到 127.0.0.1:8080）
cd frontend && npm ci && npm run dev
```

---

## 三种连接方式

### 1. 官方 App 扫码投屏（待机页 QR）

待机界面在 `HU` 模式下自动呈现兼容 **官方 ZEEHO 3.0.5**（`CFMotoplayInternalLib`）、`EasyConnIPAClient` 与 `ZeewhoApp` 的标准链接二维码（纯离线前端生成，无任何外部 CDN 请求）：

```text
https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=ZEEHO-CAST&action=9&ssid=<SSID>&pwd=<PWD>&auth=wpa2-psk&mac=<MAC>&name=<SSID>
```

- **严格 RFC 3986 编码**：所有参数值按 `%20` / `%2B` / `%23` / `%3A` 百分号编码，保留密码中的 `+`、`#` 与 UTF-8 中文字符原样不变。
- **同 Wi-Fi 免填密码兼容**：官方 ZEEHO 3.0.5 的 `isCurrentWifiSSIDValid:` 强制校验 `ssid` 与 `pwd` 均非空；当手机已连在同一 Wi-Fi 且未填写密码时，默认写入 8 位占位 `pwd=00000000`，扫码后 App 识别「已在目标 Wi-Fi」即直接进入 mDNS 发现并起投。如需手机自动加入热点，可在设置浮层 `Pass` 或 `-wifi-pass` 填入真实密码。
- **凭据安全隔离**：`Pass` 仅存于内存（不写入 `localStorage`）；`/api/health`、`/api/metrics` 与 `window.__ZEEHO_TELEMETRY__` 均**不暴露** `qrPayload` 或 `wifiPassword`。

### 2. 局域网自动发现（mDNS + TCP 探针）

- 网桥默认开启 mDNS 广告 **`EasyConn._EasyConn._tcp.local.`** 并监听 TCP 探针口 **`10930..10939`**（被占用自动 `+1` 顺延并在界面标黄提示）。
- 手机/App 扫描到服务后向探针口发送 `0x70000010`，网桥回 `{"status":"true"}` 并学习来源 IP，主动回连手机的 `10922`（PXC C2P/P2C）、`10921`（Mirror Ctrl）与 `10920`（Mirror Data）。
- **同机 iOS Simulator 联调**：`cmd/web` 默认启用 `-allow-self-probe=true`（允许学习本机物理局域网卡如 `en0`/`en1` 入站探针，同时继续拦截 `utun*` 隧道网卡），让同一台 Mac 上的 iOS Simulator App 通过 mDNS 开箱即连。

### 3. 指定目标客户端 IP 直连

- 在待机页 **`Client IP`** 输入框或设置浮层填入手机/模拟器 IP（如 `192.168.1.20` 或 `127.0.0.1`）后点 **`Connect`**（或启动时传 `-phone-host`）。
- 后端将选址策略切换为 `manualFirst` 并立即主动回连该客户端三口，同时保持 `10930` 探针监听；清空为 `Auto` 即恢复 `learnFirst` 自动学习模式。

---

## 系统架构与目录结构

```text
手机 / iOS Simulator (EasyConn 客户端)
  │  UDP 5353 mDNS (_EasyConn._tcp) + TCP 10930 探针
  │  TCP 10922 PXC(C2P/P2C) · 10921 Ctrl(触控回注) · 10920 Data(114 拉流 H.264)
  ▼
Go Headless Bridge (cmd/web + internal/web + internal/engine)
  │  非阻塞扇出 Hub (cap=8 丢帧保低延迟 + SPS/PPS/IDR 秒开缓存 + sessionEpoch)
  │  Binary WebSocket /ws (magic 0x5A) + JSON 控制信令
  ▼
Browser Dedicated Web Worker (frontend/src/worker/cast.worker.ts)
  ├─ cast-core.wasm (Go wasip1/wasm: Annex-B → AVCC, SPS/avcC, 遥测, 触控编码)
  ├─ WebCodecs VideoDecoder (硬件优先 → 软件兜底, 单槽零泄漏, 异常自愈)
  └─ OffscreenCanvas WebGL2 (texImage2D 零拷贝渲染 + 2Hz 氛围背光)
  │  <=5 Hz 节流快照 (postMessage)
  ▼
Main Thread (Svelte 3 极简座舱 UI: CastStage · HudCapsule · SettingsPopover)
```

```text
zeeho-cast-server/
├── cmd/
│   ├── web/main.go               # 无头 HTTP + Binary WebSocket 网桥入口（主产物 bin/zeeho-web）
│   ├── serve/main.go             # 纯 CLI 常驻车机/手机模拟器（无 Web UI）
│   ├── loopback/main.go          # 端到端协议自测 CLI（含首帧空应答故障注入）
│   └── probe/main.go             # 局域网网关 10930..10939 探针 CLI
├── wasm/
│   ├── core/                     # 纯 Go 零分配核心（annexb/sps/metrics/touch/engine + 全量单测）
│   ├── cmd/castwasm/main.go      # GOOS=wasip1 GOARCH=wasm //go:wasmexport 导出入口
│   └── scripts/verify-wasm.mjs   # Node 22 真实 .wasm 校验与微基准脚本
├── internal/
│   ├── web/                      # HTTP/WS 桥接、0x5A 线协议、非阻塞 Hub、官方 QR 构建、embed
│   ├── engine/                   # HU / Phone / Loopback 会话编排与热录流控制
│   ├── hu/                       # 车机模拟器（探针、PXC C2P/P2C、Mirror Ctrl/Data 114 拉流）
│   ├── phone/                    # 手机模拟器（Loopback 与离线验证用）
│   ├── protocol/                 # EasyConn PXC 16B / Ctrl 8B / Data / ScreenEvent / RSA HUID
│   ├── media/                    # Annex-B 解析、统计、落盘录制、内置 standby-1024x600.h264
│   ├── discovery/                # 纯 Go mDNS 广播/浏览、网关探测、SSID 与网卡绑定解析
│   ├── session/                  # 配置归一化、环境变量覆盖、手机地址选址策略
│   └── obs/                      # 结构化日志与控制台输出
├── frontend/
│   ├── vite.config.ts            # base: './'、ES Worker 打包与开发代理
│   └── src/
│       ├── lib/                  # wasi.ts · protocol.ts · qrcode.ts · renderer.ts · castClient.ts
│       ├── worker/cast.worker.ts # 全链路解码与渲染 Web Worker
│       ├── components/           # CastStage.svelte · HudCapsule.svelte · SettingsPopover.svelte
│       ├── styles/theme.css      # 暗黑座舱视觉 Token
│       └── App.svelte            # 根视图、快捷键（Space/R/F/Esc）与条件单行错误胶囊
├── .github/workflows/
│   ├── ci.yml                    # gofmt / go vet / go test -race / wasip1 编译 / 多平台交叉 / 前端构建
│   ├── pages.yml                 # 自动编译 Wasm + SPA 并发布至 GitHub Pages
│   └── release.yml               # 桌面与多平台发布流水线
└── Makefile                      # wasm / web / build-web / check / loopback / serve / probe
```

---

## 参数、协议与构建命令

### `zeeho-web` 常用参数与环境变量

优先级：命令行参数 > 环境变量 > 默认值。

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-http` | `:8080` | HTTP 与 WebSocket 监听地址 |
| `-static` | `""` | 指定外部静态目录（留空则使用内嵌 `frontend/dist`） |
| `-allow-origins` | `""` | 额外放行的 CORS / WS Origin（逗号分隔；默认已放行同源、`localhost`/`127.0.0.1`/`::1`、`https://*.github.io`） |
| `-autostart` | `true` | 启动进程时自动开启 EasyConn 引擎 |
| `-mode` | `hu` | 运行角色：`hu` \| `loopback` |
| `-variant` | `mediaProject` | 端口变体：`mediaProject`（10921/10920）\| `rv`（10711/10710） |
| `-probe-port` | `10930` | 探针端口（冲突自动顺延最多 10 次） |
| `-pxc-port` / `-ctrl-port` / `-data-port` | 按变体 | 覆盖手机侧三口（默认 `10922`/`10921`/`10920`） |
| `-probe-bind` / `-dial-bind` | `0.0.0.0` / `""` | 探针监听或回连源地址（支持 IP 或网卡名如 `en0`，可绕开 TUN 代理） |
| `-phone-host` | `""` | 手动指定目标手机/模拟器 IP（留空则靠探针学习） |
| `-mdns` | `true` | 是否广播 mDNS `EasyConn._EasyConn._tcp` |
| `-allow-self-probe` | `true` | 允许学习本机非虚拟局域网卡入站探针（同机 Simulator 用；`utun*` 始终拒绝） |
| `-auto-reconnect` / `-reconnect-delay` | `true` / `500ms` | 断链或锁屏拆链后自动重连间隔 |
| `-pull-interval` | `4ms`（`loopback` 默认 `16ms`） | Mirror Data `114` 拉流截止时间步进间隔 |
| `-record` / `-out` / `-max-stream-mb` | `false` / 系统默认 / `512` | 是否落盘录制 `.h264`、目录与单文件上限（MB） |
| `-ssid` / `-wifi-pass` / `-wifi-auth` | `""` / `""` / `wpa2-psk` | 官方扫码二维码 Wi-Fi SSID、密码与认证方式 |
| `-level` | `info` | 日志级别：`debug` \| `info` \| `warn` \| `error` |

环境变量：`ZEEHO_CAST_WIFI_SSID`、`ZEEHO_CAST_WIFI_PASS`、`ZEEHO_CAST_PHONE_HOST`、`ZEEHO_CAST_PHONE_POLICY`（`learnFirst`/`manualFirst`/`learnOnly`/`manualOnly`）、`ZEEHO_CAST_PROBE_BIND`、`ZEEHO_CAST_DIAL_BIND`。

### HTTP 接口与 WebSocket 线协议（`/ws`）

- **HTTP 接口**（均附带 CORS 与 `Access-Control-Allow-Private-Network: true`）：
  - `GET /api/health` — 服务存活、模式、mDNS 状态与当前端点数
  - `GET /api/metrics` — 服务端采集/码流统计、`sessionEpoch`、`wifiSsid`/`qrReady`（不含密码与 `qrPayload`）
  - `GET /api/standby.h264` — 内置 `1024×600` 待机 Annex-B 码流
- **Binary WebSocket 帧（Little-Endian，Magic `0x5A`）**：
  - `0x01`（Server → Browser，`16B + N`）：H.264 Annex-B Access Unit（含 `FlagIDR=0x01`、`FlagStreamReset=0x02`、`FlagLoopback=0x04`、`seq`、`tsUs`）
  - `0x02`（Server → Browser，`48B`）：≤5 Hz 服务端紧凑遥测帧（状态、分辨率、端口、FPS×10、码率、录制字节等）
  - `0x10`（Browser → Server，`22B`）：Wasm 编码的 EasyConn `ScreenEvent`（`0..10000` 归一化触控 `Up=1/Down=2/Move=3/Key=4`）
  - `0x11` / `0x12`（双向，`12B`）：1 Hz RTT 探针 Ping / Pong 回显
- **JSON 控制指令（TextMessage）**：`start`、`stop`、`reset`、`mode`（`hu`/`loopback`）、`connect`（指定/清空 `phoneHost`）、`record`（运行中热开关录流）、`config`（`probePort`/`phoneHost`/`maxStreamMb`/`wifiSsid`/`wifiPassword`）、`key`。

### Makefile 与 CI 工作流

```bash
make wasm         # 编译 frontend/public/cast-core.wasm 并同步 standby-1024x600.h264
make web          # 仅编译无头网桥 bin/zeeho-web（CGO_ENABLED=0）
make build-web    # 全量编译 Wasm + 前端 SPA 并内嵌打包单文件 bin/zeeho-web
make check        # go vet ./... + go test ./...
make loopback     # 跑无 UI 端到端协议自测（支持 LOOPBACK_DURATION=5s）
make probe        # 探测局域网网关 10930..10939 查找真实车机
make serve        # 构建纯 CLI 接收端 bin/zeeho-serve（make serve-windows 交叉 Windows）
```

- **`.github/workflows/ci.yml`**：在 `ubuntu-latest` 上执行 `gofmt`、`CGO_ENABLED=0 go vet ./...`、`go test -race ./internal/... ./cmd/... ./wasm/core/...`、`GOOS=wasip1 GOARCH=wasm` 编译校验、`darwin/{arm64,amd64}` 交叉检查、`windows/amd64` Wails 构建冒烟及前端独立构建。
- **`.github/workflows/pages.yml`**：推送 `main` 时自动编译 `cast-core.wasm` + 前端相对路径 SPA（`base: './'`）并发布至 GitHub Pages。

---

## 实测性能与锁屏高可用数据

全部数据来自本仓库实际自动化压测与真机级 iOS Simulator 联调（macOS arm64、Chrome 157 CDP、ZeewhoApp iOS Simulator）：

| 测试维度 | 指标 | 实测结果 |
|---|---|---|
| **Wasm Core 原生基准** (`go test -bench`) | `IngestStandby` / `StepStream` / `ReadTelemetry` / `EncodeTouch` | **717 ns** / **767 ns** / **91 ns** / **4.1 ns** — 全部 **`0 B/op, 0 allocs/op`** |
| **Wasm Core Node 22 实测** (`verify-wasm.mjs`) | `wasm_ingest_annexb` (3,024B) / `wasm_encode_touch` (22B) | **2.84 µs/call** / **116.9 ns/call**；30,000 次热调用线性内存增长 **`0 B`** |
| **本地网桥 Loopback 实测** (`bin/zeeho-web`) | 截止时间步进拉流 → Wasm → WebCodecs → WebGL2 | **62.6 fps**（`62.0–64.3`）、**2.32 ms** 解码、**0.40 ms** RTT、**0** `VideoFrame` 泄漏 |
| **GitHub Pages 离线 Demo** (`?bridge=offline`) | 无后端静默切换 Demo + 漂移补偿 30fps | **29.99 fps**、**2.40 ms** 解码、**0** 泄漏、**0** 控制台报错 |
| **真机级 iOS Simulator 锁屏压测**（3×22s） | 前台 GPU HUD ↔ 息屏后台纯 CPU HUD ↔ 解锁恢复 | **100.0% 可用率**、**212–539 ms** 解锁恢复首帧、**0** 卡顿（`stallCount=0`）、**0** 解码报错、**0** `VideoFrame` 泄漏 |
| **官方 QR 光学识别验收** | Apple Vision `VNDetectBarcodesRequest` & Chrome `BarcodeDetector` | 中英文/特殊字符密码 100% 字节级命中（`confidence: 1.0`），起投后自动淡出归零 |
