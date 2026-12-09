package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// 前端订阅的事件名。
const (
	EventLog      = "cast:log"   // payload: []obs.Record（批量）
	EventState    = "cast:state" // payload: session.Snapshot
	logFlushEvery = 120 * time.Millisecond
	logBatchMax   = 400
	// 日志缓冲上限：拉流日志频率很高，缓冲满了丢最老的，避免把前端刷爆。
	logBufferMax    = 4000
	stateFlushEvery = 200 * time.Millisecond
)

// App 是 Wails 绑定对象，只做「引擎 ↔ 前端事件」的桥接与节流。
type App struct {
	ctx      context.Context
	engine   *engine.Engine
	reporter *obs.Reporter
	// life 保证「关窗口 / Cmd+Q / SIGINT / SIGTERM」四条路径只收尾一次且有时限。
	life *lifecycle

	mu           sync.Mutex
	pendingLogs  []obs.Record
	dropped      uint64
	pendingState *session.Snapshot
	history      []obs.Record
	ticker       *time.Ticker
	stop         chan struct{}
}

// NewApp 创建应用。
func NewApp() *App {
	app := &App{stop: make(chan struct{})}
	reporter := obs.New("sys")
	reporter.OnLog = app.queueLog
	reporter.OnSteps = func(string, []obs.Step) { app.queueState() }
	reporter.OnPhase = func(string, string, string) { app.queueState() }
	app.reporter = reporter
	app.engine = engine.New(reporter)
	if _, err := app.engine.SetConfig(app.startupConfig()); err != nil {
		// 出厂配置写死在代码里，走到这里说明改坏了，早点让人看见。
		reporter.Logf(obs.Error, obs.TagSys, "启动配置非法: %v", err)
	}
	app.engine.OnSnapshot = app.queueSnapshot
	app.life = newLifecycle(app.teardown, gracefulStopTimeout, os.Exit, app.shutdownLogf)
	return app
}

// shutdownLogf 把收尾期间的话同时写进 UI 日志缓冲和 stderr。
//
// 这时候窗口可能已经在消失的路上，事件推过去也没人渲染；`wails dev` 或直接在终端里
// 跑产物时 stderr 是唯一还看得到的地方，而「为什么退不掉」恰恰只能靠这几行判断。
func (a *App) shutdownLogf(format string, args ...any) { a.warnf(format, args...) }

// warnf 把一句 warn 同时送到 UI 日志与 stderr。
//
// 两个出口都得走：双击 .app 启动时根本没有终端，只有窗口里看得到；而窗口正在消失
// （收尾）或者还没建起来（启动早期）时，反过来只有 stderr 靠得住。
func (a *App) warnf(format string, args ...any) {
	a.reporter.Logf(obs.Warn, obs.TagSys, format, args...)
	fmt.Fprintf(os.Stderr, "[zeeho-cast-server] "+format+"\n", args...)
}

// guiDefaultConfig 是 GUI 的出厂配置。
//
// 与 session.DefaultConfig() 的差别只在角色：这个窗口的用途是**当接收端**，
// 打开就该在等真机手机来探，而不是自己跟自己跑 loopback —— 顶栏默认停在
// loopback 时，用户会以为「已经在接收了」，其实探针口等到的连接会被自家
// 手机模拟器接走。loopback 自测仍然一键可切，也有 cmd/loopback。
//
// session.DefaultConfig() 本身保持 loopback 不动：cmd/loopback 与 engine
// 的集成测试都按那个语义写的，改它等于改自测的默认路径。
func guiDefaultConfig() session.Config {
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	// 手填地址留空 = 完全靠探针学习。留着 127.0.0.1 的话一点启动就去连本机，
	// 而本机并没有手机在 10922 上听（真机联调时手机在另一台设备上）。
	cfg.PhoneHost = ""
	return cfg
}

// startupConfig 是出厂配置叠加环境变量之后的启动配置。
//
// 窗口一打开就自动 Start（见 startup），所以覆盖必须在这里落地：等 UI 起来再改配置，
// 启动那一轮已经按错的地址跑完了。哪几条生效必须打出来 —— 一个改了环境变量就忘掉的
// 人，看到的会是「配置面板里明明是空的，它却去连了某个 IP」。
func (a *App) startupConfig() session.Config {
	cfg := guiDefaultConfig()
	overrides, err := cfg.ApplyEnv(os.LookupEnv)
	for _, override := range overrides {
		a.reporter.Logf(obs.Info, obs.TagSys, "环境变量生效：%s", override)
	}
	if err != nil {
		// 覆盖没生效不该拦住启动：窗口还得开着让人在配置面板里改。
		a.warnf("环境变量有问题，这一条没生效：%v", err)
	}
	return cfg
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go a.flushLoop()
	runtime.LogInfo(ctx, "zeeho-cast-server 已启动")
	a.queueState()
	// 打开 app 就自动探一轮网关（真车通常就是网关），并持续盯网络变化。
	a.engine.StartAutoDiscovery()
	// 打开窗口就开始听：手机那头是用户按一下就探，探不到就报错退出，没有重试队列
	// 等着我们慢慢按「启动」。失败必须走 warnf —— 端口被占是这里唯一可能的失败，
	// 而双击 .app 启动时 stderr 没人看得到。
	if err := a.engine.Start(); err != nil {
		a.warnf("自动启动失败: %v", err)
	}
}

// beforeClose 在窗口真正关闭之前就把引擎停掉，是「关窗口必须释放端口」的唯一保证。
//
// 为什么不能只靠 OnShutdown：OnShutdown 排在平台主循环退出**之后**跑
// （wails/internal/app/app_production.go 的 Run：RunMainLoop → WindowClose → shutdownCallback）。
// 而 macOS 上关窗口走的是 [NSApp stop:]，Cocoa 只在处理完下一个事件之后才检查那个停止
// 标志：窗口没了、app 又不在前台时可能一个事件都不来，主循环就迟迟不返回，OnShutdown
// 也就迟迟不跑，探针口与手机三口全程被占着 —— 与「关了窗口端口还在、过一会儿才消失」
// 这个反馈吻合。放在 OnBeforeClose 里，端口在窗口消失之前就已经放掉了，与主循环什么
// 时候返回无关。
//
// 返回 false = 不阻止关闭。
func (a *App) beforeClose(context.Context) bool {
	// 不写「窗口关闭」：Wails 收到 SIGINT 时也会走到这里（frontend.Quit），
	// 那种情况下说成关窗口会误导人。
	a.shutdownLogf("准备退出：正在停止会话并释放监听端口…")
	a.life.shutdown()
	// 端口已经放了，剩下的只是 Wails 退出主循环。它万一卡住，别让一个没有窗口的空壳
	// 进程留在后台 —— 排查「是不是还有残留进程」时那东西最容易骗人。
	a.life.exitAfter(exitGrace)
	return false
}

// shutdown 是正常退出路径的兜底：beforeClose 已经收过尾时这里什么都不会再做。
func (a *App) shutdown(context.Context) { a.life.shutdown() }

// teardown 是唯一的收尾实现，由 lifecycle 保证只执行一次。
//
// 先停事件刷新协程再停引擎：收尾这会儿 webview 随时可能被平台层释放，往一个正在
// 消失的窗口 EventsEmit 没有意义还多一份风险。收尾期间要说的话走 shutdownLogf 到
// stderr，那是唯一还靠得住的出口。
//
// 然后停 app 级网关探测（会话之外唯一还在打网络的东西），最后停引擎 —— 引擎那一步
// 才是关掉全部 listener 与连接、把码流文件正常收尾落盘的地方。
func (a *App) teardown() {
	close(a.stop)
	a.engine.StopAutoDiscovery()
	if err := a.engine.Stop(); err != nil {
		a.shutdownLogf("停止引擎时出错: %v", err)
	}
}

// flushLoop 批量刷日志与状态，避免高频 EventsEmit 把前端拖死。
func (a *App) flushLoop() {
	logTicker := time.NewTicker(logFlushEvery)
	stateTicker := time.NewTicker(stateFlushEvery)
	defer logTicker.Stop()
	defer stateTicker.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-logTicker.C:
			a.flushLogs()
		case <-stateTicker.C:
			a.flushState()
		}
	}
}

func (a *App) queueLog(record obs.Record) {
	a.mu.Lock()
	a.pendingLogs = append(a.pendingLogs, record)
	a.history = append(a.history, record)
	if len(a.history) > logBufferMax {
		a.history = a.history[len(a.history)-logBufferMax:]
	}
	if len(a.pendingLogs) > logBufferMax {
		a.dropped += uint64(len(a.pendingLogs) - logBufferMax)
		a.pendingLogs = a.pendingLogs[len(a.pendingLogs)-logBufferMax:]
	}
	a.mu.Unlock()
}

func (a *App) flushLogs() {
	a.mu.Lock()
	if len(a.pendingLogs) == 0 && a.dropped == 0 {
		a.mu.Unlock()
		return
	}
	batch := a.pendingLogs
	if len(batch) > logBatchMax {
		batch = batch[:logBatchMax]
		a.pendingLogs = a.pendingLogs[logBatchMax:]
	} else {
		a.pendingLogs = nil
	}
	// 丢弃必须让人看见：静默丢日志会让联调时误判「协议没发这一帧」。
	if a.dropped > 0 {
		batch = append(batch, obs.Record{
			At:    time.Now().UnixMilli(),
			Level: obs.Warn,
			Role:  "sys",
			Tag:   obs.TagSys,
			Msg:   fmt.Sprintf("日志缓冲溢出，已丢弃 %d 条（把日志级别调到 info 可减少刷屏）", a.dropped),
		})
		a.dropped = 0
	}
	a.mu.Unlock()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, EventLog, batch)
	}
}

func (a *App) queueState() { a.queueSnapshot(a.engine.Snapshot()) }

func (a *App) queueSnapshot(snapshot session.Snapshot) {
	a.mu.Lock()
	a.pendingState = &snapshot
	a.mu.Unlock()
}

func (a *App) flushState() {
	a.mu.Lock()
	snapshot := a.pendingState
	a.pendingState = nil
	a.mu.Unlock()
	if snapshot == nil || a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, EventState, *snapshot)
}

// ---- 以下方法暴露给前端 ----

// DefaultConfig 返回一份出厂配置，供「恢复默认」使用。
// 与启动时用的是同一份，否则「恢复默认」会把用户从接收端打回 loopback。
func (a *App) DefaultConfig() session.Config { return guiDefaultConfig() }

// GetConfig 返回当前配置。
func (a *App) GetConfig() session.Config { return a.engine.Config() }

// UpdateConfig 校验并保存配置，返回归一化后的结果。
func (a *App) UpdateConfig(cfg session.Config) (session.Config, error) {
	saved, err := a.engine.SetConfig(cfg)
	if err != nil {
		return saved, err
	}
	a.queueState()
	return saved, nil
}

// ApplyPortVariant 切换端口变体并返回新配置。
func (a *App) ApplyPortVariant(variant string) (session.Config, error) {
	cfg := a.engine.Config().ApplyVariant(protocol.PortVariant(variant))
	return a.UpdateConfig(cfg)
}

// Start 按当前配置启动。
func (a *App) Start() error {
	err := a.engine.Start()
	a.queueState()
	return err
}

// Stop 停止运行。
func (a *App) Stop() error {
	err := a.engine.Stop()
	a.queueState()
	return err
}

// GetSnapshot 主动拉取一次状态，前端首屏与断线兜底用。
func (a *App) GetSnapshot() session.Snapshot { return a.engine.Snapshot() }

// GetLogHistory 返回最近的日志，供前端首屏回填。
func (a *App) GetLogHistory() []obs.Record {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]obs.Record, len(a.history))
	copy(out, a.history)
	return out
}

// ClearLogs 清空后端日志缓冲。
func (a *App) ClearLogs() {
	a.mu.Lock()
	a.history = nil
	a.pendingLogs = nil
	a.dropped = 0
	a.mu.Unlock()
}

// SendTouch 让车机模拟器回注一次触摸（像素坐标）。
func (a *App) SendTouch(action string, x int, y int) error {
	return a.engine.SendTouch(action, x, y)
}

// SendTap 连发 down + up，模拟一次点击。
func (a *App) SendTap(x int, y int) error {
	if err := a.engine.SendTouch("down", x, y); err != nil {
		return err
	}
	return a.engine.SendTouch("up", x, y)
}

// SendKey 让车机模拟器回注一次按键。
func (a *App) SendKey(keyValue int) error { return a.engine.SendKey(keyValue) }

// BrowseMDNS 浏览局域网 EasyConn 服务。
func (a *App) BrowseMDNS(timeoutMs int) ([]session.MDNSRecord, error) {
	if timeoutMs <= 0 {
		timeoutMs = 3000
	}
	return a.engine.Browse(time.Duration(timeoutMs) * time.Millisecond)
}

// ListInterfaces 列出本机网卡，帮用户确认该把手机连到哪个地址。
func (a *App) ListInterfaces() []session.NetInterface { return discovery.Interfaces() }

// ProbeGateways 手动触发一轮网关探针（自动发现真实车机的主路径）。
func (a *App) ProbeGateways() (session.GatewayScan, error) {
	scan, err := a.engine.ProbeGateways(context.Background())
	a.queueState()
	return scan, err
}

// GetGatewayScan 返回最近一轮网关探测结果，首屏用。
func (a *App) GetGatewayScan() session.GatewayScan { return a.engine.GatewayScan() }

// ListGatewayCandidates 只枚举候选地址不做探测，便于用户先确认探哪些地址。
func (a *App) ListGatewayCandidates() []session.ProbeCandidate {
	cfg := a.engine.Config()
	return discovery.GatewayCandidates(discovery.ScanOptionsFor(cfg, "preview").Candidates)
}

// 这里刻意没有 UseDiscoveredVehicle 绑定：它会把角色切成手机模拟器，而 GUI 拿掉
// 角色选择器之后没有开关能切回来，暴露给前端等于留一个单向陷阱。引擎侧的入口照旧，
// 由 CLI 与集成测试使用。

// GetPhoneAddr 返回车机模拟器当前生效的手机地址及其来源。
func (a *App) GetPhoneAddr() session.PhoneAddrState { return a.engine.PhoneAddr() }

// ForgetPhones 清空探针学到的手机地址，换设备联调时用。
func (a *App) ForgetPhones() session.PhoneAddrState {
	state := a.engine.ForgetPhones()
	a.queueState()
	return state
}

// SetAutoProbeGateway 单独开关自动探测；运行中也允许改。
func (a *App) SetAutoProbeGateway(enabled bool) session.Config {
	cfg := a.engine.SetAutoProbeGateway(enabled)
	a.queueState()
	return cfg
}

// DetectPreviewTools 报告本机是否有 ffplay/ffmpeg。
func (a *App) DetectPreviewTools() media.PreviewTools { return media.DetectPreviewTools() }

// PreviewStream 用 ffplay 播放已落盘的码流。
func (a *App) PreviewStream() error {
	a.engine.FlushRecorder()
	return media.PlayWithFFplay(a.engine.StreamPath())
}

// RevealStream 在系统文件管理器里定位码流文件。
func (a *App) RevealStream() error {
	a.engine.FlushRecorder()
	return media.RevealInFileManager(a.engine.StreamPath())
}

// StreamPath 返回当前码流文件路径。
func (a *App) StreamPath() string { return a.engine.StreamPath() }
