# ZEEHO Cast Server — EasyConnection 投屏协议测试服务端

在**没有真实车机硬件**的情况下，用一个桌面工具去连接/验证手机侧投屏客户端（本仓库的
`EasyConnIPAClient`），并观察完整握手时序与 H.264 码流。

* 后端：Go（纯 Go 依赖，无 CGO）
* UI：Wails v2 + Svelte + TypeScript
* 平台：macOS / Windows

```
手机（真机 iOS 客户端 / CLI 手机模拟器）        本工具（车机模拟器）
  listen 10922 / 10921 / 10920      ←────      主动 connect
  connect 车机 10930 探针             ────→      listen 10930
```

---

## 1. 三种运行角色

| 角色 | 说明 | 用途 | 从哪里跑 |
|------|------|------|----------|
| **HU 模拟器** | listen 探针口并**从入站探针学到手机 IP**，再主动连手机的 PXC / Mirror Ctrl / Mirror Data | 对接真机手机客户端 | **GUI** / `zeeho-serve -role hu` |
| **手机模拟器** | listen 三口并按协议应答，用本地 `.h264` 回帧；启动时自动探网关找真车 | 等真车或另一台工具连进来 | `zeeho-serve -role phone` |
| **loopback 自测** | 同机同时跑上面两个角色 | 不接任何硬件验证协议实现 | `go run ./cmd/loopback` |

**GUI 只做车机（HU）接收端，顶栏没有角色选择器**，只有一个静态的「HU · 车机模拟器」
标识。出厂配置写在 `app.go` 的 `guiDefaultConfig()` 里：角色固定 `hu`、`phoneHost` 留空。

为什么砍掉 GUI 里的另外两个角色：这个窗口存在的唯一理由是**当接收端等真 iPhone 连进来**，
而另外两个角色都会让本机自己去 listen 手机的三个口 —— 一旦误选，本机的手机模拟器会把
iPhone 该走的探针连接接走（§8 记录过这个真 bug 怎么翻的车）。一个平时用不到、点错就
静默毁掉整场联调的开关，不该摆在启动按钮旁边。

**后端三个角色一个都没删**：`session.Mode` 的三个枚举、`internal/phone`、`cmd/loopback`、
`cmd/serve -role phone|loopback` 全部照旧，`internal/engine` 的集成测试正是靠它们跑的。
`session.DefaultConfig()` 本身也仍是 loopback —— `cmd/loopback` 与集成测试都按那个语义写的，
改它等于改自测的默认路径。这次只是**不再从 GUI 暴露**。

两条「不用手填地址」的机制：

* **车机模拟器 / 找手机**：从手机的入站探针连接学到手机 IP，见 §7.7。整套联调只需在
  iOS 客户端里填一个 Mac 的地址。GUI 走的是这条。
* **手机模拟器 / 找真车**：启动就自动探默认网关的 `10930..10939`，见 §7。扮演车机时整轮
  跳过（§7.3），所以 GUI 里只有手动「重探网关」会真的发探针。

端口变体可切换（都在 UI 顶栏）：

| 变体 | Ctrl | Data | 依据 |
|------|-----:|-----:|------|
| `mediaProject`（默认） | 10921 | 10920 | `docs/01easyconn_cast/03-线协议速查.md` §1 |
| `rv` | 10711 | 10710 | `docs/projection-protocol.md` §3.1 |

探针 10930 与 PXC 10922 两套变体共用。

---

## 2. 目录结构

```
zeeho-cast-server/
├── main.go                      # Wails 入口（窗口、绑定、生命周期钩子）
├── app.go                       # Wails 绑定层：引擎 ↔ 前端事件的桥接与节流
├── lifecycle.go                 # 退出收敛：关窗口/Cmd+Q/SIGINT/SIGTERM 共用一次收尾（§5.3）
├── wails.json / Makefile
├── scripts/build.sh             # macOS/Linux 构建与自测
├── scripts/build.ps1            # Windows 构建与自测
├── cmd/serve/main.go            # 无 UI 的**常驻**接收端（真机联调主用，见 §7.8）
├── cmd/loopback/main.go         # 无 UI 的端到端自测 CLI（CI 可用，退出码即结论）
├── cmd/probe/main.go            # 无 UI 的网关探针 CLI（验证「自动发现真车」这条路径）
├── internal/
│   ├── protocol/                # 纯协议编解码，零 IO，全量单测
│   │   ├── pxc.go               #   CmdBase 16B + 流式分帧
│   │   ├── ctrl.go              #   Mirror Ctrl 8B + trailer 策略
│   │   ├── data.go              #   Mirror Data 114/xorKey + 长度前缀分帧
│   │   ├── config.go            #   ReqConfigCapture 32B / RlyConfigCapture 8|9B
│   │   ├── screenevent.go       #   触控 SCREEN_EVENT 10|18B + 坐标归一化
│   │   ├── commands.go          #   命令字常量与可读名
│   │   ├── messages.go          #   ClientInfo / 探针 / configExtend 等 JSON 模型
│   │   ├── huid.go              #   encryptedHUID 的 RSA-1024 签发与公钥解密校验
│   │   └── ports.go             #   端口常量与变体
│   ├── obs/                     # 日志 / 时序步骤 / 阶段上报（不依赖 Wails）
│   │   └── console.go           #   给无 UI 入口共用的 stdout 输出器
│   ├── media/                   # Annex-B NAL 解析、码流统计、落盘、ffplay 预览、码流源
│   │   └── assets/standby-1024x600.h264   # 复制自 easyconn-pi，手机模拟器回帧用
│   ├── discovery/               # 发现层
│   │   ├── mdns.go              #   mDNS `_EasyConn._tcp` 广告 + 浏览 + 网卡枚举
│   │   ├── gateway.go           #   默认网关/网段推断的候选枚举 + 网络指纹
│   │   ├── local.go             #   「这个地址是不是本机自己」判定（含 loopback 例外）
│   │   ├── probe.go             #   探针握手探测器（可取消、并发、短超时）
│   │   ├── scan.go              #   一轮完整扫描的编排与「下一步做什么」提示
│   │   ├── ssid.go              #   当前 Wi-Fi SSID 识别（拿不到就优雅降级）
│   │   └── watch.go             #   网络变化观察器（轮询指纹，变了才发探针）
│   ├── session/                 # Config / Snapshot 等共享词汇表（避免包循环）
│   │   └── phoneaddr.go         #   手机地址来源策略与选址纯函数
│   ├── hu/                      # 车机模拟器：pxc.go / mirror.go / conn.go
│   │   ├── probe.go             #   探针口监听 + 从入站连接学习手机地址
│   │   └── source.go            #   探针来源地址归一（IPv4-mapped / IPv6 / 链路本地）
│   ├── phone/                   # 手机模拟器：pxc.go / mirror.go（启动时自己探网关找真车）
│   └── engine/                  # 角色编排门面 + app 级自动发现 + 端到端集成测试
│       ├── gateway.go           #   启动扫一轮 / 网络变化重扫 / 一键套用车机地址
│       └── phoneaddr.go         #   跨会话记住学到的手机地址与历史
└── frontend/                    # Wails 前端（深色工程化控制台，Svelte + TS）
    ├── src/App.svelte           #   布局编排（Grid 三列）
    ├── src/lib/                 #   api / store / format / fields 定义
    ├── src/components/          #   TopBar / Timeline / ConfigPanel / LogPanel
    │                            #   / StatsPanel / StreamPanel / DiscoveryPanel / TouchPanel
    └── src/components/ui/       #   Panel / Field / Toggle / Badge / Metric 等原子组件
```

各模块职责边界：`protocol` 只做字节；`obs` 只做上报；`hu`/`phone` 只做角色行为；
`engine` 只做编排；`app.go` 只做 Wails 桥接与节流。协议层与角色层都不 import Wails，
所以 `cmd/loopback` 能在纯 CLI 下复用同一套实现。

---

## 3. 协议实现的关键决策与依据

优先级：**Rust 实现（真机跑通过）> 03 速查 > projection-protocol.md > iOS 客户端源码**。

| 决策 | 依据 |
|------|------|
| PXC/CmdBase 16B LE，`magic = type ^ length`，`length` 含头 | `03-线协议速查.md` §2；`easyconn-pi/src/protocol.rs` `PxcFrame::encode/decode` |
| 流式分帧：不足 16B 等待 → 读 `length` → 缓冲够才切帧 → 校验 magic | iOS `ECSocketManager processPlainBuffer:`（`docs/projection-protocol.md` §2.1）|
| 心跳 `0x70000000` **必须回 `0x70000001`**，禁止 echo | `03` §2；`easyconn.rs` `PXC_HEARTBEAT → PXC_HEARTBEAT_REPLY`；有单测 + loopback 日志双重证据 |
| `0x70000020` authPending 收到后**不回包** | `03` §2「勿回（车端 Auth -7）」 |
| ClientInfo 键名是 `package`，且 **`HUID` 必填** | `03` §2；iOS `VehicleClientInfo.init` 缺 `HUID` 直接 throw |
| clientInfo 之后**另开第二条**到手机 10922 的连接，首帧 `0x00020000`（P2C），并等它上面的 `authResult` 才连 Mirror Ctrl | iOS `EasyConnCoordinator.swift`：`registerPXCChannel` 只把首帧 `p2cConnect` 的那条连接登记成 `pxcChannels[p2cConnect]`，`sendAuthResultIfReady()` 只从这条连接发 `authResult`，而 `handleRVControl` 的第一道 guard `isAuthorizedPeer` 要求 `authResultSent`。实测（真机 iOS 17.0）：只建 C2P 时 10921 连上、`getVersion(48)` 发出后 20ms 内被手机 `cancel()` |
| clientInfo 之后仍要发 `0x10690`，等 `0x10691` | iOS `setFtpBandwidth` 分支会 `cancelP2CBootstrapTimeout()`；不发的话手机几秒后自毁 C2P。但它**替代不了** P2C 通道 —— 只是让手机别自毁，`authResult` 依然只走 `0x00020000` 那条 |
| P2C 上手机主动发的 `0x70000000` 心跳回**同一个** cmd，不是 `+1` | iOS `handlePXC` 的 `onP2CChannel` 分支把 P2C 上收到的 `0x70000000` 当成车机应答，只记会话活性、不再回包，所以不会无限往返 |
| P2C 上的 `appStatus`(`0x20020`/`0x20030`)、`screenLock`(`0x20040`/`0x20050`) 只记 debug 不回包 | iOS 侧是 `phoneAppStatusEmitter` / `phoneScreenLockEmitter` 的单向通知；手机进后台或锁屏时画面会停，这几条是排查「画面不动了」的第一手线索 |
| Mirror Ctrl 短头后 4 字节默认是 **token**：车→手机 `2015`，手机→车 `0` | `docs/projection-protocol.md` §2.2；`easyconn.rs` 应答恒 `token: 0`；iOS `RVControlFrame.requestToken/replyToken` |
| token 策略下**不校验** trailer | 源码接收路径未比较该值（§2.2 注） |
| `lenXorType` 变体做成可切换策略，默认关 | iOS `createPackage` 写 `len ^ type`，但那是 App↔ReplayKit 本机桥（10671）的形态，不是车机口 |
| Mirror Data 拉流请求 = `u32 114 + u32 xorKey`，与 8B 短头**同布局** | `03` §4；`easyconn.rs` `handle_data` 用 `read_rv_frame` 解 114 请求、xorKey 落在 token 位 |
| 手机→车 `u32 N + payload`，`N > 4` 时 payload 首 `u32 ^= xorKey`；变换自逆 | `03` §4；`02-实现方式.md` §3 |
| 默认 `xorKey = 0`（恒等） | `easyconn.rs` `data_packet` 与 iOS `RVDataPacket.encoded` 都不做 xor；置 0 才能与两者互通 |
| 一次 `114` 换一帧，收到帧立刻发下一个 `114`，**没有重试** | `docs/projection-protocol.md` §7.4 的真机日志：整场会话只出现 1 次 `114`，手机不应答就没有下一次 |
| 空应答（`N=0`）当致命：首帧为空直接判会话报废 | §7.4「首帧缺失 = 整场会话报废」、§7.5 第二类失败模式 |
| 手机模拟器**绝不回空包**，无新帧就重发 `lastAU` | `03` §4；`easyconn.rs` `next_frame` 无新帧时退回 IDR |
| `config(16)` 载荷 32B，字段偏移逐个对齐 | `docs/projection-protocol.md` §5.6 偏移表；有逐字段单测 |
| `config` 应答 8 或 9 字节（`encoder | w | h [+extend]`） | `easyconn.rs` `capture_reply`；§5.6 |
| 手机端应答宽高按 16 向下对齐 | §5.6「手机端先将输出宽高按 16 向下对齐后应答」→ 1024×600 出 1024×592 |
| `wantFps/wantEncoder/bitRate == 0` 时套 24 / 1 / 3 Mbps | §5.6 Android `CmdConfigCapture` 默认值；`capture_reply` 的 `encoder == 0 → 1` |
| 建链顺序 `config(±Extend) → start(112) → 再连 Data` | `03` §3；§7.4「112 之后车机才建数据连接」 |
| 等 Data 期间 Ctrl 必须继续应答 | `03` §3「手机等 Data 时必须继续答 Ctrl，否则死锁」。两侧都用「单读协程 + 按命令注册等待者」，请求等待与被动应答并行 |
| `encryptedHUID` = Base64(RSA-1024 PKCS#1 **私钥加密** HUID)，公钥解密校验 | §5.1.3。Go 侧用 `rsa.SignPKCS1v15(..., crypto.Hash(0), msg)` / `rsa.VerifyPKCS1v15(..., crypto.Hash(0), msg, sig)`：hash 为 0 时不加 DigestInfo 前缀，等价于 Java `RSA/ECB/PKCS1Padding` 的私钥加密 / 公钥解密。**已完整实现，不是跳过** |
| 探针只强制校验 `phoneType`：`Android`→2，`IOS`/`iOS`→6 | `03` §2 |
| 探针 ACK 后**车机主动关闭**该连接 | `03` §2「ACK 后车关 fd」 |
| 探针口 bind 失败 +1 重试，最多 10 次 | `03` §1 |
| mDNS 服务名固定 `EasyConn` | iOS `MDNSServiceCompatibility.normalizedEasyConnName`：只接受 `EasyConn` 或 `EasyConn (N)` |

---

## 4. 文档校正（不改 docs，只在这里记录）

按任务约束，发现文档与 Rust 实现/二进制证据矛盾时以后者为准，差异记录如下。

### 4.1 `03-线协议速查.md` §3 的「`0x120020` 车→手机 触控 26B」

文档把它列在 Mirror Ctrl 的 **cmd** 一列，但 Mirror Ctrl 的 `cmdType` 只有 `u16`，
`0x120020` 装不进去。按 8 字节短头拆开就自洽了：

```
0x00120020 (u32 LE)
  低 16 位 = 0x0020 = 32  = REQ_SCREEN_EVENT
  高 16 位 = 0x0012 = 18  = payloadLen
  8 + 18 = 26  ← 正好等于文档写的 26B
```

18 = 10B `ReqScreenEvent`（`eventType|x|y|slot|keyValue`）+ 8B timespan，与
`easyconn-pi/src/easyconn.rs` 的 `ScreenEvent::decode` 只接受 **10 或 18 字节**完全吻合。

**结论**：`0x120020` 不是独立命令，而是「带 18 字节负载的 SCREEN_EVENT 帧头 dword」。
本实现按 `CtrlScreenEvent = 32` + 18B 载荷发送，并用
`TestScreenEventHeaderWordMatchesDocumented26ByteFrame` 把这个解读锁在单测里。

### 4.2 `03-线协议速查.md` §3 的「config ACK payload ≥12B：reserved + w/h + supportExtend」

与 `easyconn-pi` 的 `capture_reply`（8 或 9 字节，首 `u32` 是 **encoder** 而不是 reserved）
以及 `docs/projection-protocol.md` §5.6（明确写 8 或 9 字节）冲突。

**处理**：按 Rust 实现的 8/9 字节解析，首 `u32` 当 encoder；同时容忍更长载荷（多出字节忽略），
以便兼容真机可能出现的 12B 变体。见 `TestRlyConfigCaptureToleratesLongerPayload`。

### 4.3 Mirror Data 请求头后 4 字节不是校验位

`docs/projection-protocol.md` §2.2 提到 iOS `createPackage` 会写 `len ^ type`。如果把这条
规则也套到 Mirror Data 口，`114 + xorKey` 就会被判成坏帧（`xorKey=0` 时 `0 ≠ 0^114`）。

**处理**：Data 口永不校验 trailer，那 4 字节一律按 xorKey 解释。这个结论是
`TestLoopbackWithLenXorTypeTrailer` 集成测试跑出来的真实失败，已固化为
`TestDataPullTrailerIsNotAChecksum`。

### 4.4 `docs/projection-protocol.md` §13 提到的 `tools/pxc_rv_poc.py` 不存在

当前仓库 `tools/` 下只有 `package_easyconn_ipa.sh`。字节序/校验位没法与它对照，
改为直接对齐 `easyconn-pi/src/protocol.rs` 的 Rust 单测语义（`pxc_roundtrip` /
`rv_roundtrip` / `data_has_length_prefix`），并在 Go 侧写了等价断言。

### 4.5 `easyconn-pi` 的角色

任务描述把 `easyconn-pi` 称作「车机端实现」，但它 `listen 10922/10921/10920` 并向对端
**推送** H.264，即协议里的**手机侧**（一台假装成手机、给真车投屏的树莓派）。所以它是
本工具 `internal/phone` 的直接行为参考，而 `internal/hu` 是它的对端。这一点不影响
任何字节级结论，但影响读代码时的方向感。

---

## 5. 运行方式

### 5.1 开发（热重载）

```bash
cd zeeho-cast-server
wails dev
```

### 5.2 构建

macOS（当前平台产物 `build/bin/zeeho-cast-server.app`）：

```bash
./scripts/build.sh          # vet + test + wails build
# 或
make check && make build
```

Windows —— **在 macOS 上交叉构建就能出 `.exe`**（Wails v2.11 起用纯 Go 的
WebView2Loader，不再需要 Windows 侧工具链）：

```bash
wails build -platform windows/amd64      # → build/bin/zeeho-cast-server.exe
# 或
make build-windows
```

在 Windows 机器上原生构建（同时能出 NSIS 安装包）：

```powershell
cd zeeho-cast-server
.\scripts\build.ps1                 # vet + test + wails build -platform windows/amd64
.\scripts\build.ps1 -Task nsis      # 额外产出安装包（需先装 NSIS）
```

首次准备环境：

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
wails doctor        # 检查 Node / WebView2 / Xcode CLT
```

### 5.3 关窗口 = 退出：退出路径与端口释放

**关掉窗口必须把端口放掉，这不是洁癖。** 探针口 bind 失败会 +1 顺延最多 10 次（协议里
车端就这么做，§3）。一个没退干净的旧进程占着 10930，下一次启动就会跑到 10931，而手机
那边仍按 10930 探 —— 现象是「明明起来了却连不上」，最难排查的一类。

四条退出路径都走同一次收尾（`lifecycle.go`），且只收尾一次：

| 路径 | 平台入口 | 收尾在哪触发 |
|------|----------|--------------|
| 点窗口红叉 | `WindowDelegate.windowShouldClose` → `processMessage("Q")` | `OnBeforeClose` |
| Cmd+Q / 菜单退出 | `AppDelegate.applicationShouldTerminate` → 同一个 `"Q"` | `OnBeforeClose` |
| `SIGINT` / `SIGTERM`（`kill`、终端 Ctrl+C） | 自己 `signal.Notify`；Wails 自己也会转成 `frontend.Quit` | 信号协程 + `OnBeforeClose` |
| Windows 关窗口 | `mainWindow.OnClose` → `frontend.Quit` | `OnBeforeClose` |

收尾内容：停 app 级网关探测 → 停引擎（关掉全部 listener 与连接、码流文件 flush + close）。

三个设计点，都是踩过的：

* **必须放在 `OnBeforeClose`，不能只用 `OnShutdown`。** `OnShutdown` 排在平台主循环退出
  **之后**（Wails `app_production.go`：`RunMainLoop` → `WindowClose` → `shutdownCallback`），
  而 macOS 上关窗口最终是 `[NSApp stop:]`，Cocoa 只在**处理完下一个事件之后**才检查那个
  停止标志。窗口没了、app 又在后台时可能一个事件都不来，主循环就迟迟不返回、`OnShutdown`
  迟迟不跑，端口全程被占。`OnBeforeClose` 跑在主循环退出之前，端口在窗口消失前就已经放掉。
* **收尾有硬超时（5s）。** `hu.Stop()` 要等会话协程收工、`phone.Stop()` 要 `wg.Wait()`，
  一条读阻塞就能让进程永远退不掉。超时就打一行日志并强制退出：宁可粗暴退出，也不能赖着
  10930。收尾干净但主循环 3s 内没返回时也会自己退，不留没有窗口的空壳进程。
* **`HideWindowOnClose` 永远是 false。** macOS 上它默认就是 false，`main.go` 里显式写出来
  是因为这是本工具的正确性前提：一旦打开，关窗口就变成「藏起来」，listener 全留着，
  而用户以为已经退了。

`SIGINT`/`SIGTERM` 与 `cmd/serve` 的 Ctrl+C 是同一个语义（§7.8），两个前端行为一致。

### 5.4 码流预览需要 ffplay（可选依赖）

「码流文件」面板的 **▶ 用 ffplay 预览** 直接 exec 系统里的 `ffplay`（`brew install ffmpeg`
或 `winget install ffmpeg`），本体不带任何解码器。没装也不影响协议联调，只是不能一键回放。

查找顺序是 `ZEEHO_FFPLAY` 环境变量 → `PATH` → 各平台常见安装目录
（macOS/Linux：`/opt/homebrew/bin`、`/usr/local/bin`、`/opt/local/bin`、`/usr/bin`、`/snap/bin`、
`~/bin`、`~/.local/bin`；Windows：`%ProgramFiles%\ffmpeg\bin`、winget 的 `WinGet\Links`、
Chocolatey 的 `bin`、Scoop 的 `shims`）。`ffmpeg` 同理，环境变量是 `ZEEHO_FFMPEG`。

**为什么要探这些目录**：macOS 上从 Finder 双击（或 `open xxx.app`）启动的 GUI 进程继承的是
launchd 的最小 `PATH`（大致 `/usr/bin:/bin:/usr/sbin:/sbin`），不含 Homebrew 的
`/opt/homebrew/bin`。只靠 `exec.LookPath` 会出现「终端里跑同一个二进制好好的、双击就说没装
ffmpeg」。

查找在**每次点预览时**重做一次，不是启动时探一次就定死：开着本工具去装 ffmpeg，装完直接再点
一次预览即可，**不用重启**。真找不到时，报错和面板里会列出实际查过的位置；装在冷门路径就用
`ZEEHO_FFPLAY=/path/to/ffplay` 指过去。

---

## 6. loopback 自测（不接任何硬件）

**只有 CLI 一种方式**：GUI 不跑这个角色（§1），所以自测不再有「顶栏选一下」的入口。
这也顺带解决了以前的一个混淆 —— loopback 在 UI 里跑起来时时序面板全绿、码流一直在涨，
看起来跟真机联调成功一模一样，实际上从头到尾没有真机参与。

### 6.1 CLI 方式（可进 CI，退出码即结论）

```bash
go run ./cmd/loopback -duration 5s -level info
go run ./cmd/loopback -variant rv                  # 切 10711/10710
go run ./cmd/loopback -xor-key 0xdeadbeef          # 强制走 xor 分支
go run ./cmd/loopback -trailer lenXorType          # 走 iOS len^type 变体
go run ./cmd/loopback -base-port 21930             # 换到不冲突的端口段
go run ./cmd/loopback -starve-first-pull           # 故障注入：复现真机首帧缺失
```

`-base-port N` 会把探针/PXC/Ctrl/Data 依次改到 `N..N+3`，用于本机已有真机会话占用
10920–10930 的情况。

自测会打印两条时序轨道、码流统计和 5 项判定；全 PASS 才退出 0。

---

## 7. 网关探针：打开 app 就自动发现真车

这是发现真实车机的**主路径**，mDNS 退为补充手段。

### 7.1 为什么探网关，而且用握手判定

| 依据 | 出处 |
|------|------|
| 手机连上 `ZEEHO-*` 热点后，车机就是 DHCP 网关 | `docs/projection-protocol.md` §7.4 真机日志里车机是 `192.168.0.1` |
| 车机对外**只开探针口** | `docs/01easyconn_cast/03-线协议速查.md` §1：「扫 HU『只有 10930 OPEN』正常——业务口在手机侧」 |
| 探针握手是**正向指纹** | 发 `0x70000010` 收到 `0x70000011` 即可判定这是一台 EasyConn 车机；比 mDNS TXT 更硬 |
| 必须探 10 个端口 | 同 §1：车机 bind 探针口失败会 +1 重试、最多 10 次 → `10930..10939` |
| mDNS 不能当唯一手段 | §3.3 明确要求入网后清理发现状态再重新浏览；刚切热点时有缓存与多网卡串扰 |

**判定标准是握手成功，不是端口开放。** 只看 TCP 连得上，会把路由器管理端口、代理、
随便一个监听服务都误判成车机。所以命中的条件是：收到命令字 `0x70000011`、
且 16 字节头的 `magic = type ^ length` 校验通过的 PXC 帧。三种「端口开着但不是车机」
的情形都有单测覆盖：回错命令字、收下不回、回非 PXC 字节。

### 7.2 候选地址从哪来

三个来源合并去重，顺序即探测优先级：

| 来源 | 怎么得到 | 说明 |
|------|----------|------|
| `手动填写` | 配置里的 `phoneProbeHost` / `phoneHost` | 用户明确指定时不该被自动推断盖过 |
| `默认路由` | `github.com/jackpal/gateway` 的 `DiscoverGateways()` | **枚举全部**默认路由，不只看一条：同时插网线又连车机 Wi-Fi 时，默认路由未必指向车机 |
| `网段推断` | 每张 up 且非 loopback 网卡所在网段的 `.1` | 只处理 `/16../30`；本机自己就是 `.1` 时跳过（说明热点是自己开的） |
| `已知值` | `192.168.0.1` | 文档 §7.4 的真机地址，前两者都不命中时的兜底 |

**不会扫整个 /24 网段**——只探这几个候选网关。单个候选内部的 10 个端口是并发探的
（否则一个不可达候选要等 `10 × 超时`，「打开就发现」体验不成立）；同一台主机上 10 个
SYN 与端口扫描不是一个量级。任一端口命中即取消该候选剩余探测。

### 7.3 触发时机

| 时机 | 实现 | 备注 |
|------|------|------|
| app 启动 | `App.startup` → `engine.StartAutoDiscovery()` | 可在配置里关掉（`autoProbeGateway`，默认开）；**车机角色下整轮跳过**，见下 —— GUI 固定车机角色，所以在 GUI 里这一轮永远不发探针 |
| 网络变化 | `discovery.Watcher` 轮询「网卡地址 + 默认网关」指纹，**变了才**发探针 | 默认 4s 一次，只读本地网卡表；稳态下不打网络。观察器照常跑，但同样被角色判断挡住；手机角色只出现在 `zeeho-serve -role phone` 里 |
| 手动 | UI「重探网关」按钮 → `ProbeGateways()` | **不看角色**：明确的用户意图，任何角色下都照做 |
| 手机模拟器启动 | `phone.Simulator.Start` → `discoverVehicle` | 角色归属：手机侧才该主动探车机（03 速查 §5）。loopback 下跳过，那里用固定 host 保证确定性 |

跨平台监听网络变化事件需要对接 `SCNetworkReachability` / `NotifyIpInterfaceChange`
（还要引 CGO 或写 syscall 绑定），代价与收益不成比例，所以这里就是**轮询指纹**。

**扮演车机时不做这个探测**——它自己就是被探的那一端，只负责 listen 探针口等别人来探
（`internal/hu/probe.go`）。判定用 `session.Mode.PlaysVehicle()`，`hu` 与 `loopback`
两个角色都算，`engine.autoScanSkipReason` 在自动触发那两处统一挡掉并写日志说明原因。

这不只是语义洁癖。**app 级那一轮以前没遵守这条，真的伤过人**：这台 Mac 上 VPN 让
`utun4=100.64.0.9`、`utun5=198.18.0.1` 都成了默认路由，启动自探于是连上**本进程自己的
探针口**，车机把这条入站连接的源地址当成手机学了下来，之后自己连自己 —— 日志、时序、
码流统计全绿（`~/zeeho-cast-server/streams/` 里的 `.h264` 一直在涨），真 iPhone 却永远
等不到回连。两道防线各修一半：这里不再自己探自己，`internal/hu` 那边也不再学本机地址
（§7.7）。

开关顺序：`autoProbeGateway=false` 排在角色判断前面，用户自己关掉时看到的应该是
「你关掉了」而不是角色解释。

### 7.4 UI

「连接与发现」面板顶部的「网关探针 · 主路径」区块：候选列表（来源标签 / IP / 命中端口 /
RTT）、命中行高亮并给出 ACK 原文（`status`、`reserved`、body）、未命中给出归类后的原因
（如 `超时×10`、`端口关闭×10`）、自动探测开关、手动重探按钮。

GUI 固定是车机角色（§1），所以这个区块在这里的作用是**诊断**：确认「这个网络里到底有没有
一台真车在应答 10930」，而不是准备去连它。两处相应的降级：

* 「自动」勾选框对应 `autoProbeGateway`，但扮演车机时启动与网络变化那两轮本来就整轮跳过
  （§7.3），所以在 GUI 里它只影响日志措辞；真正发探针的是「重探网关」按钮。勾选框的
  tooltip 与「网关探针」配置分组的说明都把这句话写明了 —— 它留在面板上是因为这是
  `autoProbeGateway` 唯一能在**运行中**改的入口（配置面板运行时是锁的）。
* 命中行**没有任何按钮**。原来那个「用该 IP」调的是 `UseDiscoveredVehicle()`，它会把角色
  改成手机模拟器，而 GUI 里已经没有开关能切回来 —— 一个单向陷阱。HU-only 的窗口里
  「发现了另一台车机」本来就只是诊断结论，没有可执行动作，所以按钮整个删掉，
  `app.go` 也不再把那个入口绑给前端。引擎侧的 `engine.UseDiscoveredVehicle()` 原样保留，
  CLI 与集成测试照旧使用。要拿本机扮演手机去连探到的车，跑
  `zeeho-serve -role phone -gateway-scan`（命中提示语里也这么写）。

**命中本机自己的行单独标「本机自己」**，中性色，并注明是哪张网卡
（`ProbeResult.self / selfIface`）。这类行不计进 `hits`（计进 `selfHits`），
`GatewayScan.FirstHit()` 也会跳过它们 —— 否则提示语就成了「发现车机」而其实是自己。
全都探到自己时提示语直接说破：「命中全都是本机自己的地址……不是发现了车机」。

探不到时 UI 显示可操作提示而不是静默失败，提示会按 SSID 状态分岔：

* 已在 `ZEEHO-*` 热点却探不到 → 「车机可能没进投屏页面，或 EasyConnect 服务未起」
* 在别的 Wi-Fi 上 → 「请连接 ZEEHO-* 热点后重探」
* 读不到 SSID → 「请确认已连接 ZEEHO-* 热点（本机读不到 SSID，无法进一步判断）」

### 7.5 SSID 识别（辅助项，会降级）

macOS 走 `networksetup -listallhardwareports` 找 Wi-Fi 设备再 `-getairportnetwork`；
Windows 解析 `netsh wlan show interfaces`；Linux 用 `iwgetid` / `nmcli`。
SSID 以 `ZEEHO` 开头时 UI 高亮「已在车机热点」。

**这是辅助判断，不是必需项。** macOS 从 Sonoma 起读 SSID 需要定位权限，未授权时只会拿到
空串或提示文案 —— 此时返回 `unavailable` 并继续探测，绝不把它变成错误去阻塞流程。
本机实测就是 `unavailable`（见 §8 的真实输出）。

### 7.6 CLI

```bash
go run ./cmd/probe                        # 默认参数扫一轮，命中退出 0，未命中退出 1
go run ./cmd/probe -timeout 800ms         # 慢网络放宽超时
go run ./cmd/probe -host 192.168.0.1      # 追加手填候选
go run ./cmd/probe -manual-only -host 127.0.0.1   # 只探指定地址
go run ./cmd/probe -port-from 10930 -port-count 10
```

---

## 7.8 把它当接收端挂起来等 iPhone 连（headless 常驻）

GUI 要手点才开始，没法脚本化也没法长期挂着。`cmd/serve` 是同一个 engine 的无 UI 前端，
适合当接收端常驻。

### 一、查本机 IP（iPhone 侧要填这个）

```bash
ipconfig getifaddr en0        # Wi-Fi；机器不同可能是 en1
# 或者直接让 serve 告诉你：它启动时会列出所有网卡上的可用地址
```

### 二、挂起车机模拟器

```bash
cd zeeho-cast-server
go build -o bin/zeeho-serve ./cmd/serve
./bin/zeeho-serve -role hu                    # 监听 10930，等手机来探
```

启动后会打印监听地址、iPhone 侧该填的 `IP:10930`，以及确认命令。常用参数：

```bash
./bin/zeeho-serve -role hu -level debug                  # 看逐帧日志
./bin/zeeho-serve -role hu -probe-port 20930             # 换探针口（10930 被占时）
./bin/zeeho-serve -role hu -variant rv                   # Ctrl/Data 换 10711/10710
./bin/zeeho-serve -role hu -phone-host 192.168.1.20 \
                  -phone-policy manualFirst              # 指定手机、不靠学习
./bin/zeeho-serve -role hu -pull-interval 33ms           # 拉流配速（默认 33ms ≈ 30fps）
./bin/zeeho-serve -role phone -gateway-scan              # 反过来：本机当手机，去找真车
./bin/zeeho-serve -h                                     # 全部参数
```

`Ctrl+C` 优雅退出：停会话、关端口、刷码流、打印本次会话统计。

### 三、确认真的在监听

```bash
lsof -nP -iTCP:10930 -sTCP:LISTEN
# COMMAND     PID  USER   FD   TYPE  DEVICE  SIZE/OFF NODE NAME
# zeeho-ser 86986 you     6u  IPv6  0x...        0t0  TCP *:10930 (LISTEN)
```

没有输出就是没起来 —— 别只看进程在不在。

### 四、iPhone 侧

在 iOS 客户端里**手动填这台 Mac 的 IP + 端口 10930**，让它去探。之后：

* 车机侧日志出现 `已学习手机地址 <iPhone IP>`；
* 车机自动去连该地址的 10922/10921/10920，继续 ClientInfo → config → start → `114` 拉流。

如果看到的是 `探针来源 <本机 IP> 是本机网卡 xxx 上的地址，只回 ACK 不学习`，那说明探进来的
是本机自己（多半是另一个进程或 app 级网关探测），不是 iPhone —— iPhone 侧填的地址填错了，
或者填成了本机在其它网卡上的地址。

整套流程只需要输入**一个** IP（Mac 的地址），车机侧不用填 iPhone 地址。

### 五、macOS 首次监听会弹防火墙授权

macOS 会问「是否允许 zeeho-serve 接受传入网络连接」，**必须点允许**，否则 iPhone 连不进来。
如果误点了拒绝：系统设置 → 网络 → 防火墙 → 选项里删掉该条目再重启进程。
Windows 上对应的是「允许专用网络」。

### 六、端口被占用怎么排查

`serve` 在 bind 失败时会直接给出可照做的命令：

```bash
lsof -nP -iTCP:10930 -sTCP:LISTEN     # 看是谁占着
pgrep -fl zeeho                        # 常见原因：GUI 或另一个 serve 已在跑
```

常见冲突：

| 现象 | 原因 | 处理 |
|------|------|------|
| 探针口顺延到 10931 | 已有进程占 10930（最常见是上一个没退干净的进程） | 正常行为（车端也这么做），但 iPhone 要填顺延后的端口 —— `serve` 启动时会专门打一段「要填 10931，不是 10930」，GUI 顶栏也会亮告警徽标 |
| 10922/10921/10920 被占 | 本机同时跑了手机模拟器或真机客户端 | 两者不能同时开；或用 `-pxc-port` 等换一组口 |

探针口 bind 失败会自动 +1 顺延最多 10 次。**顺延过就不再只写日志**：`serve` 会在「已在监听」
下面单独提示手机侧该填哪个端口，「iPhone 侧要填的地址」这一段印的也是顺延后的端口
（以前印的是配置值，等于把人送进「起来了却连不上」）。

---

## 8. 与真机联调（对应 `docs/projection-protocol.md` §11 Phase 1~5）

前置：手机和本机在**同一个二层网络**（车机热点或同一路由器）。

| Phase | 操作 | 观察点 |
|-------|------|--------|
| **1 发现** | 勾选 `advertiseMdns`，服务名保持 `EasyConn`；点「浏览 mDNS」确认自己被看见（角色不用选，GUI 固定是 HU 模拟器）| 手机端日志出现 `Found service` / `mDNS reply accepted`。注意 iOS 客户端只接受服务名 `EasyConn` 或 `EasyConn (N)` |
| **2 控制面** | 勾选「等探针上报来源 IP」或直接填手机 IP，点启动 | 时序里 `探针` → `connect 手机 PXC` → `ConnectType` 变绿；日志出现 `phoneType=iOS → transportType=6` |
| **3 鉴权** | 观察 `ClientInfo` 与 `encryptedHUID RSA 公钥校验` 两步 | 校验通过说明手机确实持有 pubkey 对应私钥、明文等于本机 `HUID`。若手机回 `0x70000020` authPending，需要**在手机上确认本车机**（本工具按协议不回该帧）|
| **4 RV** | 观察 `config 16→17`、`configExtend 96→97`、`start 112→113`、`64↔65` | `config` 应答的 capture 宽高会按 16 向下对齐；`0x7F03` 表示手机拒绝鉴权，`0x7F02` 表示不支持该短命令 |
| **5 媒体** | 观察 `114 拉流 → 首个 Access Unit` 与帧统计 | 关注 `SPS/PPS/IDR 已见到` 三灯、首帧延迟、`空应答/超时` 计数。码流落盘后用 `ffplay -f h264 <path>` 复现 |

**平台差异与注意事项**

* **端口占用**：探针口 bind 失败会自动 +1（最多 10 次）。顶栏「生效端口」的 `probe` 一律显示**实际 bind 到的**端口，被顺延过还会亮一个琥珀色徽标「探针口顺延 10930 → 10931」并在 tooltip 里写清手机侧要改填哪个 —— 静默顺延是最难查的一类故障：手机对着没人听的端口探，界面上却写着配置值。「监听端口」面板同样是真实地址，此时 mDNS 广告的也是实际端口。业务三口（10922/10921/10920）在手机侧监听，本工具不 bind 它们，所以本机跑真机客户端与本工具的手机模拟器会互相抢口 —— 两者不要同时开。
* **防火墙**：Windows 首次启动会弹网络授权，**必须允许「专用网络」**，否则手机连不进探针口。macOS 首次会弹「允许接受传入连接」。
* **网卡枚举**：mDNS 广告会把所有 up 且非 loopback 的 IPv4 都写进 A 记录（Windows 上 Hyper-V/WSL 虚拟网卡很常见，手机可能命中不可达地址）。UI 的「本机网卡」面板列出全部地址，联调时按车机热点那张网卡的 IP 核对。
* **mDNS 端口 5353**：macOS 上 `mDNSResponder` 常驻占用；`hashicorp/mdns` 用多播 socket 与之共存，但仍可能失败。广告失败只告警不影响会话 —— 手动填手机 IP 即可完全绕过 mDNS。
* **loopback 与 5353**：`cmd/loopback` 默认关闭 mDNS 广告，避免污染局域网。

---

## 7.7 车机从探针连接自动学习手机地址

### 为什么必须这么做

`docs/01easyconn_cast/03-线协议速查.md` §5 的时序是**手机先探车机**：

```
手机 listen 10922/21/20
  → 探针 HU:10930（0x70000010 → 11，关）
  → 车连 10922：ClientInfo + 心跳
```

车机**没有别的途径**能知道手机 IP —— 它就是从这条入站探针连接的源地址学到的，然后才反过来
连手机的 10922/10921/10920。真车必然如此，所以模拟器照做。

实践收益：整套联调**只需要输入一个 IP**。在 iOS 客户端里填 Mac 的地址，Mac 这边完全不用填。

### 优先级策略

配置项 `phoneAddrPolicy`（「连接与端口」分组）：

| 策略 | 行为 | 适用 |
|------|------|------|
| `learnFirst`（默认） | 学到的地址压过手填；没学到用手填；两者都没有就阻塞等探针 | 常规联调 |
| `manualFirst` | 手填优先；没填才用学到的 | 手上有多台设备、只想连指定那台 |
| `learnOnly` | 只认学到的，忽略手填 | 真机联调最干净 |
| `manualOnly` | 只认手填，不等探针 | 定点调试；没填地址会在 `Normalize` 阶段直接报错 |

默认让学到的地址压过手填，是因为手填值很容易是上一台设备的旧地址，而探针源地址一定是
**此刻真的连得上的那台**。

**生效地址在会话开始时定一次，之后不再变**。这就是防抖机制：后续探针只更新「学习记录」
供下一次会话使用，不会把正在跑的会话切到另一台设备上。

### 连不上手机时回到「等探针」，而不是收摊

「生效地址只定一次」有个直接后果：会话一结束就再没人回连后来才探进来的手机。所以
**拨不通手机这类失败不结束整个角色**，`internal/hu` 会：

0. 先在原地重试几次 —— 只对瞬时可恢复的错误（`no route to host` / 连接被拒 / 超时），
   默认 3 次、间隔 400ms，每次都写日志说清「第几次、什么错、还剩几次」。这一步专治
   iPhone 从 Wi-Fi 省电态醒来时的秒失败（§9 表格里有实测依据）；

1. 把这个地址记成「本次运行内暂时不可用」（`unreachableError` → `markUnreachable`），
   避免拿同一个连不上的地址空转；
2. 回到 `awaitProbe`，保留上一次的失败原因给 UI（`resetForRetry(keepError=true)`）；
3. 手机（重新）探进来时清掉这个记号 —— 探针到达就证明它此刻在线 —— 然后重新按策略选址
   并重连。重试节奏因此由手机的探针频率兜底，不会空转。

握手中途失败（协议错、超时）不走这条路，仍按 `autoReconnect` 的既有语义处理：那是协议
问题，不是「手机不在这个地址上」。

这条修复直指 GUI 出厂值组合造成的死局：`phoneHost=127.0.0.1` + `autoReconnect=false`
一点启动就去连本机的 10922，连不上就整个会话结束，之后 iPhone 再探也没人理。现在同样的
配置下，iPhone 探一次就能接上（`TestHUConnectsPhoneThatShowsUpAfterFirstFailure`）。

顺带一个实现约束：**探针口只有后台 acceptor 一个协程 Accept**。会话侧等地址时等的是
`learnCh` 上的唤醒信号，不再自己 `Accept` —— 两个协程抢同一个 listener 会互相截胡，
等地址的那个可能永远等不到自己要的那次探针。

### UI 呈现

「连接与发现」面板顶部新增「手机地址」区块，明确显示：

* 生效地址 + 来源徽标（`自动学习` / `手动填写` / `等待探针`）与当前策略；
* 一句话说明为什么是这个值（例如「取自探针入站连接的源地址（iOS）；已覆盖手填的 192.168.1.99」）；
* 学习历史：每个来源的 IP、`phoneType`、`packageName`、`transport`、实际探针端口、累计探针次数、最近时间。最近那条标「最近」，生效的那条高亮；
* 「忘记」按钮清空学习记录，换设备联调时避免连到上一台。

学到**新的**地址时写 info 日志并推事件给 UI；同一地址重复探针降到 debug，避免刷屏。

### 边界处理

| 情形 | 处理 |
|------|------|
| IPv4-mapped IPv6（`::ffff:192.168.1.5`） | 用 `netip.Addr.Unmap()` 归一成 `192.168.1.5`。双栈 socket accept IPv4 连接时给的就是这种形式，不还原会拼成 `[::ffff:192.168.1.5]:10922`，部分平台连不上 |
| 全局 IPv6（`2001:db8::1`） | **支持**，原样保留；回连时由 `net.JoinHostPort` 加方括号 |
| 链路本地 IPv6（`fe80::1%en0`） | **明确不支持**，报错并提示手填。回连要把 zone 一路带到 dial，跨平台行为不一致，宁可报错也不要连到错的接口 |
| loopback（`127.0.0.1` / `::1`） | **正常学习**。loopback 自测、README §8 的同机双进程（`-role hu` + `-role phone`）都靠它互连；那确实是两个对端 |
| 本机**非 loopback** 网卡上的地址 | **不学习，只回 ACK**（探针语义不变），并写一条 warn 说明「这是本机自己探到了自家探针口，常见于 VPN 隧道 / app 级网关探测」。判定在 `discovery.SelfInterface`，会顺带报出是哪张网卡。被拒后 acceptor 继续等下一个探针，不影响真手机 |
| 多个来源同时探 | 生效地址取最近一次成功探针；历史保留最近 5 个不同来源（同 IP 只累加计数），UI 能看清「有几台在探」 |
| 握手被拒（`phoneType` 不认识） | **不学习**。学习动作放在 ACK 成功之后，没握完手的连接不算一台可回连的手机 |
| 会话重启 | 学习记录存在引擎里而不是角色里，停止再启动直接沿用，不必让手机重新探 |

### 探针监听是否可关

**不可关，也没做开关**：探针口是车机学到手机地址的唯一入口，`hu.Simulator.Start` 在该角色下
无条件监听，bind 失败会 +1 顺延最多 10 次，全失败则整个会话启动失败并把原因报给 UI。

### 联调步骤（Mac 车机模拟器 ↔ 同一 Wi-Fi 下的 iPhone）

1. Mac 上打开 GUI（顶栏固定显示 **HU · 车机模拟器**，没有别的角色可选），`phoneHost` 留空，
   策略保持 `learnFirst`，点启动。「手机地址」显示 `等待探针`，日志提示在等手机来探。
2. 查「本机网卡」面板拿到 Mac 在这个 Wi-Fi 下的 IP。
3. **iPhone 客户端里填这个 Mac 地址**（唯一需要手输的 IP），让它去探。
4. Mac 侧「手机地址」立刻变成 `自动学习 + iPhone 的 IP`，时序第 2 步显示「学到手机 x.x.x.x」，
   随后车机自动去连该地址的 10922/10921/10920，继续走 ClientInfo → config → start → `114` 拉流。

### 7.9 Clash TUN 等隧道环境：手动钉死手机 IP 与本地绑定

TUN 模式代理（Clash / Surge / VPN）会插一张 `utun*` 网卡，并往路由表里再塞一条默认路由。
`netstat -rn -f inet` 上看得很清楚 —— 真实那条走 `en1`，隧道那条走 `utun4`：

```
default            192.168.1.1        UGScg                 en1
default            link#23            UCSIg               utun4
```

它会从三个地方伤到接收端：

| 环节 | 干扰 |
|------|------|
| 回连手机（`internal/hu` dial 10922/21/20） | 内核按路由表挑源地址，挑到隧道那一侧的包有去无回，表现为 `no route to host` / 超时 |
| 网关探针的候选枚举 | 「默认路由」拿到的是隧道网关、「本网段 .1」推的是 `198.18.0.1` 这类隧道地址，整轮探测白等超时 |
| 「iPhone 侧要填哪个地址」 | 网卡列表里混着 `100.64.x.x` / `198.18.x.x`，照着填手机根本连不上 |

后两条已经在代码里挡住了：`discovery.IsVirtualIface` 认出隧道卡，网段推断整卡跳过、落在隧道网段里
的默认网关不进候选，CLI 与 UI 的网卡列表给这些卡打「隧道」标记。第一条**必须显式指定**，因为
「哪张才是真实局域网卡」只有用户知道。

三个开关，优先级是 **命令行显式参数 > 环境变量 > 配置面板/出厂默认**：

| 配置项 | 环境变量 | CLI 参数 | 作用 |
|--------|----------|----------|------|
| `phoneHost` | `ZEEHO_CAST_PHONE_HOST` | `-phone-host` | 手动点名手机 IP，不等探针学习 |
| `phoneAddrPolicy` | `ZEEHO_CAST_PHONE_POLICY` | `-phone-policy` | 手填与自动学习的优先级 |
| `probeBindHost` | `ZEEHO_CAST_PROBE_BIND` | `-probe-bind` | 探针口监听地址，可填 IP 或**网卡名** |
| `dialBindHost` | `ZEEHO_CAST_DIAL_BIND` | `-dial-bind` | 回连手机时绑定的本地源地址，可填 IP 或**网卡名** |

典型用法（Mac 当接收端，手机是 `192.168.1.20`，真实网卡 `en0`）：

```bash
# GUI：双击启动没有命令行，所以覆盖只能走环境变量
ZEEHO_CAST_PHONE_HOST=192.168.1.20 ZEEHO_CAST_DIAL_BIND=en0 open -n ./build/bin/zeeho-cast-server.app

# headless 常驻
ZEEHO_CAST_DIAL_BIND=en0 ./bin/zeeho-serve -role hu -phone-host 192.168.1.20
./bin/zeeho-serve -role hu -phone-host 192.168.1.20 -dial-bind en0 -probe-bind en0
```

几条刻意的行为：

* **只给 `-phone-host` / `ZEEHO_CAST_PHONE_HOST` 而不给策略时，自动切到 `manualFirst`。**
  默认的 `learnFirst` 下探针学到的地址会把手填值盖掉，那就等于白指定；要完全不理探针就显式设
  `manualOnly`。生效值与来源照旧打在日志和「手机地址」面板上。
* **手填地址连不上时会退到另一个来源**（`PhoneAddrState.Alternate`）。否则 `manualFirst` + 手机换了
  网段就把会话锁死：生效值永远是那个连不上的地址，后来真探进来的手机反而没人去连。`manualOnly` /
  `learnOnly` 是排他策略，没有退路 —— 那正是选它们的理由。
* **绑定地址支持写网卡名**（`en0`）。用户记得住的是网卡名，而不是这一次 DHCP 分到的地址。
  解析在 `hu.Simulator.Start` 里完成，填错（本机没有这个地址 / 没有这张卡）当场失败并把可用地址列出来 ——
  拖到第一次 dial 才失败，等于把配置错误伪装成「手机连不上」。
* **源地址填 `0.0.0.0` 等于没填**，不会让日志看起来像做了什么。地址族与目标不一致时也不绑（绑了内核直接报错）。

启动时一定会有这两行，排查「包走错网卡」先看它们：

```
info  hu  SYS   本地绑定：探针监听 0.0.0.0（所有网卡）；回连手机源地址 192.168.1.5（网卡 en0，来自 "en0"）
info  hu  PROBE 本次会话回连手机 192.168.1.20（手动填写）；…；本地源地址 192.168.1.5（网卡 en0，来自 "en0"）
```

没钉源地址、而本机又有隧道卡时会主动 warn 一句，并把 `ZEEHO_CAST_DIAL_BIND` 摆出来。

**Clash 侧也建议一起改**（这边是绕开，那边才是根治）：把局域网网段加进直连/绕过规则，
例如 `IP-CIDR,192.168.0.0/16,DIRECT`、`IP-CIDR,10.0.0.0/8,DIRECT`、`IP-CIDR,172.16.0.0/12,DIRECT`；
TUN 配置里确认开着 `strict-route: false` 或把 `en0` 加进 `exclude-interface`，别让隧道劫持局域网直连流量。

---

## 8. 验证记录

以下都是本机（darwin/arm64, go1.26.0, wails v2.11.0）真实执行结果。

```
$ go vet ./...
（无输出）

$ gofmt -l ./internal ./cmd *.go
（无输出）

$ CGO_ENABLED=0 go vet ./...    # 模拟 CI 的执行方式
（无输出）

$ go test ./...                 # 161 个测试函数
ok  	zeeho-cast-server/internal/discovery	9.436s
ok  	zeeho-cast-server/internal/engine	4.462s
ok  	zeeho-cast-server/internal/hu	0.013s
ok  	zeeho-cast-server/internal/media	0.016s
ok  	zeeho-cast-server/internal/obs	0.010s
ok  	zeeho-cast-server/internal/protocol	0.044s
ok  	zeeho-cast-server/internal/session	0.011s
（internal/phone 无独立测试文件，由 engine 的集成测试覆盖）

$ go test -race ./...        # 双角色 + 并发探测 + 地址学习路径无数据竞争
ok  	zeeho-cast-server/internal/discovery	10.488s
ok  	zeeho-cast-server/internal/engine	5.747s
ok  	zeeho-cast-server/internal/hu	1.027s
（其余同上）

$ GOOS=windows GOARCH=amd64 go build ./...   # 含 Wails main 包
$ GOOS=windows GOARCH=arm64 go build ./...
$ GOOS=linux   GOARCH=amd64 go build ./internal/... ./cmd/...
（均通过；jackpal/gateway 在 windows 上走 GetIpForwardTable，纯 Go 无 CGO）
```

**跨进程**跑通完整时序（两个独立 OS 进程，比同进程 loopback 更接近真机形态）：

```
$ ./bin/zeeho-serve -role phone -probe-port 20930 -pxc-port 20922 -ctrl-port 20921 \
      -data-port 20920 -phone-listen 127.0.0.1 -gateway-scan &     # 进程 A，pid 95427
$ ./bin/zeeho-serve -role hu -probe-port 20930 -pxc-port 20922 -ctrl-port 20921 \
      -data-port 20920 -probe-bind 127.0.0.1 -pull-interval 33ms & # 进程 B，pid 92771

$ lsof -nP -iTCP -sTCP:LISTEN | grep -E '20930|20922|20921|20920'
zeeho-ser 92399 ...  TCP 127.0.0.1:20922 (LISTEN)      # 进程 A：手机三口
zeeho-ser 92399 ...  TCP 127.0.0.1:20921 (LISTEN)
zeeho-ser 92399 ...  TCP 127.0.0.1:20920 (LISTEN)
zeeho-ser 92946 ...  TCP 127.0.0.1:20930 (LISTEN)      # 进程 B：车机探针口
```

车机进程日志（手机进程从另一个 pid 探进来，车机学到地址后回连）：

```
17:22:49.499 hu PROBE  探针连接来自 127.0.0.1:61440
17:22:49.500 hu PROBE  phoneType=Android packageName=com.cfmoto → transportType=2
17:22:49.500 hu PROBE  已学习手机地址 127.0.0.1（来自探针入站连接的源地址）；后续回连 20922/20921/20920
17:22:49.500 hu SYS    PXC 已连接 127.0.0.1:20922
17:22:49.501 hu PXC  < ← connectTypeAck(0x10001) 0B
17:22:49.510 hu PXC  < ← clientInfoAck(0x10011) 692B
17:22:49.510 hu PXC    encryptedHUID 校验通过：明文等于 HUID=HU-ZEEHO-SIM-0001
17:22:49.510 hu PXC  < ← extraBandwidthAck(0x10691) 0B
17:22:49.516 hu PXC  < ← heartbeatAck(0x70000001) 0B   心跳应答符合「必须回 ACK type」
17:22:49.519 hu CTRL < ← getVersionAck(49) 8B
17:22:49.519 hu CTRL < ← configAck(17) 9B   手机确认 encoder=2 capture=1024x592 extend=1
17:22:49.520 hu CTRL < ← configExtendAck(97) 30B
17:22:49.520 hu CTRL < ← startAck(113) 0B
17:22:49.520 hu SYS    Mirror Data 已连接 127.0.0.1:20920
17:22:49.520 hu MEDIA  首个 Access Unit 3024B IDR=true NAL=7(SPS)+8(PPS)+6(SEI)+5(IDR)

（Ctrl+C 后）本次会话：114 拉流 1112 次，收到 1112 帧 / 3362688 字节，
              SPS/PPS/IDR=true/true/true，异常 空0 超时0
```

落盘码流用 `ffprobe` 反查，帧数与统计**逐帧对齐**：

```
$ ffprobe -f h264 -count_frames ... zeeho-cast-20260812-172207.h264
codec_name=h264  width=1024  height=600  nb_read_frames=1112
```

**「本机自己探到自家探针口」的实测**（这台 Mac 上 en1=192.168.1.10，故意从本机地址去探
本机的车机模拟器，复现真机联调翻车的那一幕）：

```
$ ./bin/zeeho-serve -role hu -probe-port 23930 -pxc-port 23922 &
$ go run ./cmd/probe -manual-only -host 192.168.1.10 -port-from 23930 -port-count 1 -phone-type iOS
  [本机] 192.168.1.10    192.168.1.10:23930  RTT=0ms  应答者是本机网卡 en1 上的进程，不是车机
耗时 46ms，命中 0/1
提示：1 个命中全都是本机自己的地址（本进程在扮演车机，探到了自家探针口 23930..23930），
      不是发现了车机。真车不会出现在本机网卡上，请连上 ZEEHO-* 热点后重探。
（退出码 1 —— 只探到自己不算发现车机）

车机侧日志：
19:42:26.370 info hu PROBE   探针连接来自 192.168.1.10:53134
19:42:26.370 info hu PROBE   phoneType=iOS packageName=com.cfmoto → transportType=6
19:42:26.370 info hu PROBE > → probeAck(0x70000011) {"status":"true"}，随后按协议关闭该连接
19:42:26.370 warn hu PROBE   探针来源 192.168.1.10 是本机网卡 en1 上的地址，只回 ACK 不学习：
                             这是本机自己探到了自家探针口 23930，常见于 VPN 隧道被系统列成
                             默认路由后 app 级网关探测扫到自己
```

ACK 照发（探针语义不变）、地址不进学习记录、车机继续等真手机 —— 三点都在日志里。

手机地址自动学习（loopback 里的真实日志，说明学习动作确实发生且不影响会话）：

```
0.007s info hu PROBE  探针监听 [::]:23230（bind 失败会 +1 重试，最多 10 次）
0.007s info hu PROBE  本次会话回连手机 127.0.0.1（手动填写）；还没探到手机，先用手填地址
0.008s info hu PROBE  探针连接来自 127.0.0.1:54205
0.008s info hu PROBE  已学习手机地址 127.0.0.1（来自探针入站连接的源地址，phoneType=Android）；
                      后续回连 23231/23232/23233 用它
时序第 2 步：[OK] 探针 10930 ← 0x70000010 / → 0x70000011    学到手机 127.0.0.1
```

回环上手填与学到的地址都是 `127.0.0.1`，所以先用手填、后学到不会改变行为 —— 这就是
loopback 无回归的原因。

**「手机比车机晚上线」的回归用例**（`TestHUConnectsPhoneThatShowsUpAfterFirstFailure`）：
车机用 GUI 出厂值组合（`phoneHost=127.0.0.1` + `autoReconnect=false`）启动 → 连不上 →
回到 `awaitProbe` 且保留失败原因 → 手机这时才上线并探一次 → 车机学到地址、重连、拉到帧。
修复前这里是死局：会话直接结束，后来的探针没人处理。

loopback 自测（`go run ./cmd/loopback -duration 3s -base-port 23330`）：

```
--- 车机(HU)模拟器时序（phase=streaming）---
   1. [SKIP]          mDNS 广告 _EasyConn._tcp                    未启用 mDNS 广告
   2. [OK  ]          探针 10930 ← 0x70000010 / → 0x70000011      学到手机 127.0.0.1
   3. [OK  ]          connect 手机 PXC                            127.0.0.1:21931
   4. [OK  ]          ConnectType 0x10000 → 0x10001               C2P 通道已登记
   5. [OK  ]          ClientInfo 0x10010 → 0x10011                Android phone-simulator / token=0
   6. [OK  ]          encryptedHUID RSA 公钥校验                    RSA-1024 公钥解密后与 HUID 一致
   7. [OK  ]          Extra/FTP 0x10690 → 0x10691                 手机已确认握手完成
   8. [OK  ]          PXC 心跳 0x70000000 → 0x70000001             收到 0x70000001 ACK（未 echo）
   9. [OK  ]          connect Mirror Ctrl                         127.0.0.1:21932
  10. [OK  ]          config 16 → 17                              encoder=2 capture=1024x592 extend=1
  11. [OK  ]          configExtend 96 → 97                        {"viewAreaConfig":{"state":0}}
  12. [OK  ]          start 112 → 113                             手机已 initCodec + startMirror
  13. [OK  ]          connect Mirror Data                         127.0.0.1:21933
  14. [OK  ]          114 拉流 → 首个 H.264 Access Unit             3024B 首帧延迟 0ms

--- 码流统计 ---
  114 拉流次数     136
  收到 Access Unit 136 帧 / 411264 字节
  首帧延迟         0 ms
  瞬时/平均码率    1100.3 / 1097.2 kbps
  SPS/PPS/IDR      true / true / true （计数 136/136/136）
  异常             空应答 0 / 超时 0 / 非 Annex-B 0
  NAL 分布         5:IDR×136  6:SEI×136  7:SPS×136  8:PPS×136

--- 判定 ---
  [PASS] 探针 → ClientInfo → 心跳 → config → start 全部完成
  [PASS] 至少收到 1 个 Access Unit
  [PASS] 码流是 Annex-B 且含 SPS/PPS/IDR
  [PASS] 没有空应答
  [PASS] 没有拉流超时
```

落盘码流用 `ffprobe` 反向验证（证明拉回来的字节是真的可解码 H.264，不只是「长度对得上」）：

```
$ ffprobe -f h264 -count_frames -show_entries stream=codec_name,width,height,nb_read_frames \
    ~/zeeho-cast-server/streams/zeeho-cast-20260812-151347.h264
codec_name=h264
width=1024
height=600
nb_read_frames=115        # 与统计里的「收到 Access Unit 115 帧」完全一致
```

按 30fps 节奏拉流（`-pull-interval 33ms`）实测 `fps=29.0`、`平均码率 695.5 kbps`，
说明「收到一帧立刻发下一个 114」的请求-应答循环节奏可控。

故障注入（`-starve-first-pull`）会让第 14 步变 `FAIL 首帧为空应答，会话按协议已报废`，
退出码 1 —— 这正是 `docs/projection-protocol.md` §7.5 记录的第二类真机失败模式。

网关探针实测（当前网络里**没有真车**，这正是要验证的「探不到也要说清楚」路径）：

```
$ go run ./cmd/probe
=== ZEEHO Cast Server 网关探针 ===
端口区间 10930..10939，单次超时 600ms，并发 16

--- 候选枚举 ---
  1. 192.168.1.1     来源=默认路由         网卡=-
  2. 198.18.0.1      来源=默认路由         网卡=-
  3. 100.64.0.9      来源=默认路由         网卡=-
  4. 127.0.0.1       来源=默认路由         网卡=-
  5. 192.168.0.1     来源=已知值          网卡=-

--- 本机网卡 ---
  lo0          up    [127.0.0.1]
  en1          up    [192.168.1.10]
  utun4        up    [100.64.0.9]
  utun5        up    [198.18.0.1]

--- SSID 判定 ---
  读不到 SSID（macOS 新版本需要定位权限；已优雅降级，不影响探测）

--- 探测结果 ---
  [未命中] 192.168.1.1     来源=默认路由       试了 10 个端口：超时×10
  [未命中] 198.18.0.1      来源=默认路由       试了 10 个端口：超时×10
  [未命中] 100.64.0.9      来源=默认路由       试了 10 个端口：端口关闭×10
  [未命中] 127.0.0.1       来源=默认路由       试了 10 个端口：端口关闭×10
  [未命中] 192.168.0.1     来源=已知值        试了 10 个端口：超时×10

耗时 1.244s，命中 0/5
提示：未发现车机：请确认已连接 ZEEHO-* 热点（本机读不到 SSID，无法进一步判断）。已探 5 个候选地址的 10930..10939 端口。
```

这台机器同时挂着家用路由（`192.168.1.1`）和一条隧道（`utun4/utun5`），系统给出了
**4 条默认路由** —— 正是「默认路由未必指向车机」的真实例子，所以候选必须全探而不是只看一条。
5 个候选 × 10 个端口在 1.24s 内跑完，说明并发与超时控制生效。

正向路径同样实测过：先让车机模拟器在 10930 上跑起来，再探同一台机器：

```
$ go run ./cmd/loopback -duration 12s -quiet &   # HU 模拟器 listen 0.0.0.0:10930
$ go run ./cmd/probe
  [未命中] 192.168.1.1     来源=默认路由       试了 10 个端口：超时×10
  [未命中] 198.18.0.1      来源=默认路由       试了 10 个端口：超时×10
  [命中] 100.64.0.9      100.64.0.9:10930  RTT=1ms  status="true" reserved=0x00000000 ack={"status":"true"}
  [命中] 127.0.0.1       127.0.0.1:10930  RTT=0ms  status="true" reserved=0x00000000 ack={"status":"true"}
  [未命中] 192.168.0.1     来源=已知值        试了 10 个端口：超时×10

耗时 1.246s，命中 2/5
提示：已发现车机 100.64.0.9:10930（默认路由，RTT 1ms）。要拿本机扮演手机连它：zeeho-serve -role phone -gateway-scan。
```

两条都命中是因为模拟器 bind 在 `0.0.0.0`，两个本机地址都通；真车只会在热点网段上应答。
ACK 里的 `{"status":"true"}` 是完整探针握手的证据，不是「端口开着」。

前端类型检查与构建：

```
$ npx svelte-check --threshold error
svelte-check found 0 errors, 0 warnings, and 1 hint

$ npm run build
✓ 50 modules transformed.
dist/assets/index.e7d0d28e.css   39.25 KiB / gzip: 7.47 KiB
dist/assets/index.356b5d41.js   168.73 KiB / gzip: 52.08 KiB
```

桌面产物构建：

```
$ wails build -clean                       # darwin/arm64
  • Generating bindings: Done.
  • Installing frontend dependencies: Done.
  • Compiling frontend: Done.
  • Compiling application: Done.
  • Packaging application: Done.
Built '.../build/bin/zeeho-cast-server.app/Contents/MacOS/zeeho-cast-server' in 14.025s.

$ wails build -platform windows/amd64      # 在 macOS 上交叉构建，成功
  • Compiling application: Done.
 INFO  Wails is now using the new Go WebView2Loader.
Built '.../build/bin/zeeho-cast-server.exe' in 5.0s.

$ file build/bin/zeeho-cast-server.exe
build/bin/zeeho-cast-server.exe: PE32+ executable (GUI) x86-64, for MS Windows
```

Windows 交叉构建**可用**：Wails v2.11 的 WebView2Loader 是纯 Go 实现，加上本项目没有
任何 CGO 依赖，所以 macOS 上直接 `-platform windows/amd64` 就能出 `.exe`（12.8 MB）。
需要 NSIS 安装包时仍建议在 Windows 上跑 `.\scripts\build.ps1 -Task nsis`。

GUI 冒烟测试（`open build/bin/zeeho-cast-server.app`，用 AppleScript 驱动）。
**这份记录跑在出厂角色还是 loopback 的版本上**，所以能看到「启动自探」和一次点启动就
LISTEN 四个口；现在出厂角色是 HU，启动不再自探（§7.3），点启动只 LISTEN 探针口：

```
窗口标题     ZEEHO Cast Server — EasyConnection 投屏协议测试台（1440x960）
前端渲染     AXWebArea 下枚举到 50 个 AXButton、20+ AXTextField、AXPopUpButton、
             AXCheckBox、AXTable —— 不是白屏，首屏 GetConfig/GetSnapshot 成功
启动自探     GUI 启动即探网关，被另一进程的 zeeho-serve 收到：
               探针连接来自 127.0.0.1:63429 / phoneType=Android → transportType=2
点「▶ 启动」  4 个端口立刻进入 LISTEN（同一 GUI pid）：
               TCP *:10922 / *:10921 / *:10920 / *:10930 (LISTEN)
点「■ 停止」  4 个端口全部释放
全程          无 crash log，退出干净
```

**退出路径实测（§5.3 那套收尾）。** 用一个临时改过出厂端口的 GUI 构建（挪到 23930 段，
避开真机联调用的 10920–10939，并在 startup 里自动点一次启动）跑的，测完即把临时改动撤掉：

```
--- 修改前（只有 OnShutdown）---
$ lsof -nP -iTCP -sTCP:LISTEN | grep 239
zeeho-cas 93235  TCP *:23922 / *:23921 / *:23920 / *:23930 (LISTEN)   # 4 个口，同一 pid

（触发退出，与点红叉走的是同一条 WindowDelegate → processMessage("Q") → frontend.Quit）
[EXP] 19:56:25.387 shutdown 进入          ← OnShutdown，排在主循环退出之后
[EXP] 19:56:25.388 engine.Stop 返回
t+1s alive=0 listeners=0

$ kill -TERM <gui pid>                    # 信号路径：Wails 自己转成 frontend.Quit
Ctrl+C detected. Shutting down...
[EXP] 19:58:42.951 engine.Stop 返回       # 这台机器上也走通了

--- 修改后（OnBeforeClose + 自己的信号处理 + 超时兜底）---
$ lsof … | grep 239   →  23920/23921/23922/23930 四个口 LISTEN（pid 50168）
20:12:23 触发退出
[zeeho-cast-server] 准备退出：正在停止会话并释放监听端口…   ← OnBeforeClose，主循环退出之前
[EXP] 20:12:23.411 teardown 进入 / 20:12:23.411 teardown 返回   # <1ms
=== 退出后 t+1s ===（无监听端口） / 进程已退出

$ kill -INT <gui pid>
Ctrl+C detected. Shutting down...                    ← Wails 的 handler
[zeeho-cast-server] 准备退出：正在停止会话并释放监听端口…   ← 它转到 OnBeforeClose
[zeeho-cast-server] 收到信号 interrupt，正在停止会话并释放监听端口…  ← 本进程自己的 handler
[EXP] teardown 进入 / teardown 返回                  # 只有一次，once 生效
t+1s: 0 个监听端口，进程已退出
```

码流确实是**正常收尾**而不是被截断的（退出后立刻 ffprobe 落盘文件）：

```
$ ffprobe -f h264 -count_frames … zeeho-cast-20260812-201204.h264
codec_name=h264  width=1024  height=600  nb_read_frames=545
```

**结论**：在这台 Mac 上，修改前的关窗口/`SIGTERM` 也能退干净（毫秒级），所以「关了窗口端口
还占着、过一会儿才没」不是每次必现的；能确定的是修改前**没有任何机制保证**它必现 ——
收尾排在 Cocoa 主循环返回之后，而 `[NSApp stop:]` 什么时候生效取决于有没有下一个事件，
且收尾没有超时保护。修改后收尾发生在主循环之前、四条路径共用、5s 超时后强制退出，
「关窗口是否释放端口」不再取决于运气。**「顺延到 10931 时进程是活的、只是没在配置口上」
这一半单独修：现在 UI 与 `serve` 都会明说。**

顺延告警的实测（两个 `serve` 抢同一个探针口，同样挪到 23930）：

```
$ ./zeeho-serve -role hu -probe-port 23930 -probe-bind 127.0.0.1 &     # A：拿到 23930
$ ./zeeho-serve -role hu -probe-port 23930 -probe-bind 127.0.0.1       # B：只能顺延
20:13:36 warn hu PROBE  探针口 23930 被占用，已顺延到 23931
已在监听：
  探针 (probe)       127.0.0.1:23931
注意：探针口 23930 被占用，已顺延到 23931 —— 手机侧要填 23931，不是 23930。
  lsof -nP -iTCP:23930 -sTCP:LISTEN     # 看是谁占着（常见是上一个没退干净的进程）
iPhone 侧要填的地址（本机在各网卡上的 IPv4）：
  en1              → 192.168.1.10:23931        ← 以前这里印的是配置值 23930
车机只能从探针入站连接得知手机 IP，所以先等手机来探 23931。

$ lsof -nP -iTCP -sTCP:LISTEN | grep -E ':239(30|31)'
zeeho-ser 53994  TCP 127.0.0.1:23930 (LISTEN)
zeeho-ser 55837  TCP 127.0.0.1:23931 (LISTEN)
```

GUI 侧同一件事由 `session.PortsInfo.probeActual/probeShifted` 驱动，顶栏 `probe` 芯片直接
显示实际端口并变琥珀色，旁边多一枚「探针口顺延 10930 → 10931」徽标。单测：
`TestSnapshotReportsShiftedProbePort`（顺延后快照要说实话）、
`TestSnapshotProbePortFallsBackToConfigAfterStop`（停掉之后不该再报顺延）、
`session.TestProbePortStatus`（纯函数的边界）。

生命周期本身不好在单测里跑（要有真的 Cocoa 主循环），所以拆出可测的那部分放在
`lifecycle_test.go`：`TestShutdownRunsTeardownOnceAcrossPaths`（8 个协程并发 + 串行再调，
收尾只跑一次 —— 收尾里有 `close(chan)`，跑两遍就是 panic）、
`TestShutdownForceExitsWhenTeardownHangs`（收尾卡住必须超时强退并留下说明）、
`TestExitAfterQuitsWhenMainLoopStays`（主循环不返回也得退）。**只能手工验的部分**就是上面
那段 `lsof`/`ffprobe` 记录：真窗口、真 Cocoa 循环、真信号。

**这次发现并修掉的真 bug**：GUI 用默认配置点启动后，30 秒不到就往磁盘写了 GB 级码流
（实测 1 分钟 3.3 GB）。根因是 `pullIntervalMs` 默认 0 = 不配速，回环上「收到一帧立刻发下
一个 114」会跑到近 2 万 fps。修复两处：

1. 默认 `pullIntervalMs = 33`（≈30fps），对齐真车按显示刷新拉流的节奏，0 保留给压测；
2. `media.Recorder` 加硬上限 `maxStreamMb`（默认 512 MB），写满即停止录制并告警一次。

修复后同样的操作 30 秒只写 2.67 MB（≈29.4 fps），比修复前小三个数量级。

**真机联调时发现并修掉的第二个真 bug：车机自己给自己投屏。** 现象是 iPhone 探针握手成功
（`0x70000011 status=true`，RTT 16ms）却一直停在 `Awaiting vehicle PXC`，Mac 从来不回连
iPhone 的 10922；`lsof` 显示 `TCP 100.64.0.9:10922 → 100.64.0.9:57871 (ESTABLISHED)`
两端同一个 pid，码流文件还在涨。三层原因叠在一起：

| 层 | 问题 | 修法 |
|----|------|------|
| 角色 | GUI 顶栏默认停在 loopback，同时起了本机手机模拟器，把探针连接接走了 | GUI 出厂角色改成 HU 模拟器、`phoneHost` 留空；后来进一步把角色选择器整个从 UI 拿掉，让这个误操作不可能再发生（`session.DefaultConfig()` 不动，见 §1）|
| 发现 | app 级网关探针在车机角色下照样跑，VPN 隧道地址被列成默认路由 → 探到自家探针口 | 车机角色（`hu`/`loopback`）跳过自动探测，§7.3 |
| 学习 | 车机把这条本机来源的连接学成「手机地址」，会话开始时定死，真机永远等不到回连 | 本机非 loopback 地址不学习、只回 ACK；连不上手机则回到等探针，§7.7 |

三处都补了针对性单测：`TestProbeFromOwnAddressIsAckedButNotLearned`（ACK 照发但不学习、
`127.0.0.1` 仍能学）、`TestAutoDiscoverySkippedWhilePlayingVehicle`（含手动重探不受影响）、
`TestHUConnectsPhoneThatShowsUpAfterFirstFailure`（手机晚上线也能接上）。

---

## 9. 已知缺口与下一步

需要真机才能钉死的部分：

| 缺口 | 现状 | 怎么补 |
|------|------|--------|
| iOS `sendMirrorControl` (`0x00020590`) 的 `control` 数值枚举 | 常量与 JSON 模型已就位，但本工具**不主动发**该帧（枚举未钉死时乱发会干扰会话）| 真机 hook `sendMirrorControl:`（仓库 dylib 已有 `[MirrorProbe]`），把 `control` 与「连接/出画/断开」时间线对上，再决定 HU 侧是否需要下发 |
| `0x00020430` 的平台分叉（iOS mirrorState vs Android functionState） | 只解析并打日志，不据此改状态机 | 双端抓包对比 |
| 触控回注是否被真机手机接受 | 协议层完整（26B 帧 + 0..10000 归一化 + UI 点击板），loopback 里手机模拟器能正确还原像素坐标；**真机接受度未验证** | 连真机点一下，看手机端是否有事件注入；`slot` 语义（多点触控）也需要抓包 |
| `config(16)` 尾串 `encryptedHUID` 的正确内容 | 有 `configCarriesHuid` 开关，但车机没有手机私钥，目前只能带明文 HUID 占位 | 抓一次官方会话，看车机到底往尾串里塞什么 |
| `RlyConfigCapture` 是否存在 12B 变体 | 解析已容忍，但没见过真样本 | 真机抓包 |
| PXC `reserved` 是否被车/手机强制校验 | 请求侧固定 0，应答侧透传入站 reserved | 抓包对比原厂的全局递增计数器行为 |
| 链路本地 IPv6 的手机 | 探针来源是 `fe80::...` 时明确拒绝学习并提示手填 | 回连要把 zone 带到 dial，跨平台不一致。真机在普通 Wi-Fi 或车机热点上都会有 IPv4，暂无实际影响 |
| ~~只开一条 PXC 连接~~ **已实现两条** | 车机现在按真车行为向手机 10922 建**两条**连接：C2P（首帧 `0x10000`）+ P2C（首帧 `0x00020000`，`internal/hu/p2c.go`）。P2C 紧跟 clientInfo 建立，车机在它上面收 `authResult` 并据此放行 Mirror Ctrl；手机主动发来的 P2C bootstrap 也照旧应答 | 已由真机（iOS 17.0）实测驱动：只建 C2P 时手机会在 10921 第一帧后 20ms 内关掉 socket。剩下的未知项是 `authResult` 之外 P2C 上那些命令（音频、HUD、A2R 触控）车机侧要不要主动用 |
| PSK-TLS 通道 | 未实现，只有明文 TCP | iOS 侧有 `EasyConnPSKTransport`；若真机固件强制 TLS 需要补 |
| `xorKey != 0` 的真机行为 | 双向变换已实现且有集成测试，但 `easyconn-pi` 与 iOS 客户端都不做 xor，默认 0 | 抓到非 0 token 的真机会话再校准 |

网关探针本身的限制（不需要真机也已知）：

| 限制 | 现状 | 说明 |
|------|------|------|
| 「这是本机自己」只按**网卡地址表**判定 | `discovery.SelfInterface` 比对本机所有非 loopback 网卡上的地址 | 判不出「同一台机器上的另一个进程从别的网段 NAT 过来」这种极端情形，也判不出局域网里另一台机器上跑的本工具（那本来就该当成对端）。地址表现算不缓存，网卡热插拔后立刻生效 |
| 同机双进程联调仍依赖 loopback | 规则是「拒绝本机非 loopback 地址」，`127.0.0.1` / `::1` 照常学习 | 如果哪天想让同机两个进程走网卡地址互连（没有实际需求），会被这条规则挡住，届时要加显式开关而不是放宽规则 |
| 手机不可达的重试：先自己重试几次，再交给探针 | 单次 dial 遇到**瞬时**错误（`EHOSTUNREACH` / `ENETUNREACH` / `ECONNREFUSED` / 超时）会原地重试，默认共 3 次、间隔 400ms（`dialAttempts` / `dialRetryDelayMs`）；仍不通才把地址标记为暂不可用、退回等探针 | 瞬时重试是为 iPhone 的 Wi-Fi 省电准备的：设备空闲一阵后第一次连接会**秒失败**在 `no route to host`（ARP 无应答，macOS 解不出 MAC 就直接返回，连 TCP 重传都没进），而第一个 ARP 请求本身会触发解析，紧接着再试一次就通 —— 本机实测：出错前后 ping 全通、`arp -n` 有 MAC、连续 21 秒每秒 `nc -z` 20/20 成功。判定用 `errors.Is(err, syscall.EHOSTUNREACH)` 这类类型化比对，不匹配错误串；Windows 上按 Winsock 编号另列一份（`dial_errno_windows.go`）。重试耗尽后日志会给一句可照做的建议（把 App 切回前台、屏幕保持点亮再探一次）。手机侧如果只在启动时探一次、之后业务口才起来，车机仍要等它下一次探针 |
| 网络变化是**轮询**而非事件 | `discovery.Watcher` 默认 4s 读一次「网卡地址 + 默认网关」指纹，变了才发探针 | 切热点后最长 4s 才会自动重探；等不及就点「重探网关」。做成事件驱动要对接 `SCNetworkReachability` / `NotifyIpInterfaceChange`，需要 CGO 或 syscall 绑定，代价与收益不成比例 |
| macOS 读不到 SSID | 本机实测 `unavailable`（见 §8） | Sonoma 起 `networksetup -getairportnetwork` 需要定位权限。已优雅降级：不报错、不阻塞，只是 UI 少一条「已在车机热点」提示 |
| 车机真的响应 `10930..10939` 里哪个口 | 只在自家模拟器上验证过顺延区间 | 真车 bind 冲突很少见；连一次真车抓一下就能确认 |
| 命中只代表「是 EasyConn 车机」 | 探针 ACK 不保证车机已进投屏页面 | 后续 `config/start` 若被拒（`0x7F03`）要看车机侧状态，探针命中不能替代鉴权 |
| 探到的车机地址与 mDNS 端口的关系 | `UseDiscoveredVehicle` 把命中端口写进 `probePort` | 文档 §3.1 说车机 PXC 对外口取 mDNS `ServiceInfo.port`；探针口与它是否总一致还没实证 |
| 多默认路由下的取舍 | 全部探，命中就用第一个 | 若同网段里有多台车机（罕见），当前取第一个命中，没有让用户选的 UI |

退出与端口占用这一块的已知限制（§5.3）：

| 限制 | 现状 | 说明 |
|------|------|------|
| 收尾卡住时只能强制退出 | 超过 5s 就 `os.Exit`，打一行日志说明 | 这时可能有连接没走完正常关闭流程。取舍很明确：端口比优雅更重要 —— 赖着 10930 会让下一次启动静默顺延，那才是真正难查的故障 |
| 没有 `SingleInstanceLock` | 允许同时开两个 GUI；第二个会顺延到 10931 并亮告警徽标 | Wails 支持单实例锁（第二次启动把焦点还给第一个窗口），能把「悄悄开了第二份」直接消灭。没做是因为它引入新的失败模式（锁文件/命名对象残留时连第一个都起不来），而 Windows 那条路径这里没法实测。现在的折中是「允许，但一定说出来」 |
| macOS 上不能自动化点红叉 | 实测用的是 AppleScript `quit`（`applicationShouldTerminate`） | 两者在 Wails 里落到**同一个** `processMessage("Q")`（`WindowDelegate.m` 与 `AppDelegate.m`），所以路径等价；真要点按钮需要给终端开辅助功能权限，本机没开 |
| Windows 上 `OnBeforeClose` 跑在窗口消息线程 | 收尾卡住时窗口会短暂无响应，最长 5s | macOS 上 Wails 把它放在单独协程里，没有这个问题。所以收尾时限不能定得更宽 |

下一步建议（按优先级）：

1. 连上真车热点跑一次 `go run ./cmd/probe`，确认能命中 `192.168.0.1:10930` 并核对 ACK body 里是否带额外信息。
2. 拿这个工具连一次真机 iOS 客户端，把 Phase 1~5 走完，重点看第 6 步 HUID 校验和第 14 步首帧。
3. 用 UI 的十六进制帧预览逐帧对照 `docs/projection-protocol.md`，把上表「未见过真样本」的几项补上。
4. 触控回注做真机验证，然后把 `slot` 多点语义补进 `ScreenEvent`。
5. 如果要长时间压测，把 `pullIntervalMs` 调到 33（≈30fps）并观察 `瞬时码率` 与 `超时` 计数。
