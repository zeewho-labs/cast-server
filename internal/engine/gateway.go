package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/session"
)

// gatewayDiscovery 管理 app 级别的网关探针：启动扫一轮 + 网络变化重扫。
//
// 它不属于任何角色会话：app 一打开就该知道「附近有没有车机」，而会话可能还没启动。
// 角色内的探测（手机模拟器启动时那一轮）走 phone.discoverVehicle，两者共用
// internal/discovery 的探测器。
type gatewayDiscovery struct {
	mu      sync.Mutex
	scan    session.GatewayScan
	running bool
	cancel  context.CancelFunc
	// inflight 保证同一时刻只有一轮扫描，避免网络变化抖动时并发打网络。
	inflight bool
	wg       sync.WaitGroup
}

// GatewayScan 返回最近一轮探测结果。
func (e *Engine) GatewayScan() session.GatewayScan {
	e.gateway.mu.Lock()
	defer e.gateway.mu.Unlock()
	return e.gateway.scan
}

func (e *Engine) setGatewayScan(scan session.GatewayScan) {
	e.gateway.mu.Lock()
	e.gateway.scan = scan
	e.gateway.mu.Unlock()
	e.pushState()
}

// StartAutoDiscovery 启动自动发现：立刻扫一轮，然后低频轮询网络变化。
// 重复调用会先停掉上一轮。
func (e *Engine) StartAutoDiscovery() {
	e.StopAutoDiscovery()
	ctx, cancel := context.WithCancel(context.Background())
	e.gateway.mu.Lock()
	e.gateway.running = true
	e.gateway.cancel = cancel
	e.gateway.mu.Unlock()

	e.gateway.wg.Add(1)
	go func() {
		defer e.gateway.wg.Done()
		if reason := autoScanSkipReason(e.Config()); reason != "" {
			e.reporter.Logf(obs.Info, obs.TagProbe, "%s", reason)
		} else {
			_ = e.runScan(ctx, "startup")
		}
		interval := time.Duration(e.Config().GatewayWatchIntervalMs) * time.Millisecond
		// 观察器照常跑：用户可能中途把角色切成手机模拟器，那时网络一变就该重探。
		watcher := discovery.NewWatcher(interval, func(reason string) {
			// 每次都读当前配置：用户中途关掉自动探测或换角色应立刻生效。
			if skip := autoScanSkipReason(e.Config()); skip != "" {
				e.reporter.Logf(obs.Debug, obs.TagProbe, "%s，但%s", reason, skip)
				return
			}
			e.reporter.Logf(obs.Info, obs.TagProbe, "%s，重新探测网关", reason)
			_ = e.runScan(ctx, "netChange")
		})
		watcher.Run(ctx)
	}()
}

// autoScanSkipReason 说明这一轮**自动**探测为什么不做，返回空串表示该探。
//
// 两条规则的先后有讲究：显式开关排在角色前面，用户自己关掉时看到的应该是
// 「你关掉了」而不是角色解释。手动「重探网关」不走这里 —— 那是明确的用户意图，
// 任何角色下都该照做。
func autoScanSkipReason(cfg session.Config) string {
	if !cfg.AutoProbeGateway {
		return "自动网关探测已关闭，可在配置里打开或手动重探"
	}
	// README §7.3：车机模拟器角色不做这个探测，它自己就是被探的那一端。
	// 更实际的理由是这条探测会伤人：本机只要有 VPN 隧道被系统列成默认路由，
	// 探针就会连上本进程自己的探针口，车机再把这条连接的源地址学成「手机」。
	if cfg.Mode.PlaysVehicle() {
		return fmt.Sprintf("当前角色是%s，本机自己就在扮演车机，跳过找车机的网关探测（避免探到自家探针口）；"+
			"需要看网络里有什么就点「重探网关」", cfg.Mode.Label())
	}
	return ""
}

// StopAutoDiscovery 停止自动发现并等待收尾。
func (e *Engine) StopAutoDiscovery() {
	e.gateway.mu.Lock()
	cancel := e.gateway.cancel
	e.gateway.cancel = nil
	e.gateway.running = false
	e.gateway.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	e.gateway.wg.Wait()
}

// ProbeGateways 手动触发一轮探测。
func (e *Engine) ProbeGateways(ctx context.Context) (session.GatewayScan, error) {
	return e.runScan(ctx, "manual"), nil
}

func (e *Engine) runScan(ctx context.Context, trigger string) session.GatewayScan {
	e.gateway.mu.Lock()
	if e.gateway.inflight {
		current := e.gateway.scan
		e.gateway.mu.Unlock()
		e.reporter.Logf(obs.Debug, obs.TagProbe, "已有一轮探测在跑，跳过本次（%s）", trigger)
		return current
	}
	e.gateway.inflight = true
	previous := e.gateway.scan
	e.gateway.mu.Unlock()

	// 让 UI 立刻显示「探测中」，一轮可能要一两秒。
	previous.Running = true
	previous.Trigger = trigger
	e.setGatewayScan(previous)

	cfg := e.Config()
	opts := discovery.ScanOptionsFor(cfg, trigger)
	from, to := opts.Probe.PortRange()
	e.reporter.Logf(obs.Info, obs.TagProbe,
		"网关探针开始（%s）：端口 %d..%d，单次超时 %dms，并发 %d",
		trigger, from, to, cfg.GatewayProbeTimeoutMs, cfg.GatewayProbeConcurrency)

	scan := discovery.Scan(ctx, opts)
	e.logScan(scan)

	e.gateway.mu.Lock()
	e.gateway.inflight = false
	e.gateway.mu.Unlock()
	e.setGatewayScan(scan)
	return scan
}

func (e *Engine) logScan(scan session.GatewayScan) {
	switch scan.SSIDState {
	case session.SSIDVehicleHotspot:
		e.reporter.Logf(obs.Info, obs.TagProbe, "当前 Wi-Fi 是 %s，符合车机热点命名", scan.SSID)
	case session.SSIDOther:
		e.reporter.Logf(obs.Info, obs.TagProbe, "当前 Wi-Fi 是 %s（不像车机热点）", scan.SSID)
	default:
		e.reporter.Logf(obs.Debug, obs.TagProbe, "本机读不到 SSID（权限或平台限制），跳过热点判断")
	}
	for _, result := range scan.Results {
		if result.Hit && result.Self {
			// 这不是发现车机，是自己探到了自己；说清楚才不会让人照着这个地址去联调。
			e.reporter.Logf(obs.Warn, obs.TagProbe,
				"%s:%d 应答了探针，但它是本机网卡 %s 上的地址 —— 探到的是本进程自己，不是车机",
				result.IP, result.Port, result.SelfIface)
			continue
		}
		if result.Hit {
			e.reporter.Logf(obs.Info, obs.TagProbe,
				"命中 %s:%d（%s）RTT=%dms status=%q reserved=0x%08x ack=%s",
				result.IP, result.Port, result.Source.Label(), result.RTTMs,
				result.Status, result.Reserved, result.ACKPayload)
			continue
		}
		e.reporter.Logf(obs.Debug, obs.TagProbe, "未命中 %s（%s）试了 %d 个端口：%s",
			result.IP, result.Source.Label(), result.PortsTried, result.Error)
	}
	level := obs.Warn
	if scan.Hits > 0 {
		level = obs.Info
	}
	self := ""
	if scan.SelfHits > 0 {
		self = fmt.Sprintf("（另有 %d 个命中是本机自己）", scan.SelfHits)
	}
	e.reporter.Logf(level, obs.TagProbe, "网关探针结束：%d/%d 命中%s，耗时 %dms。%s",
		scan.Hits, len(scan.Results), self, scan.DurationMs, scan.Hint)
}

// SetAutoProbeGateway 单独开关自动探测。
//
// 它刻意绕过 SetConfig 的「运行中不许改」限制：网关探测是 app 级别的旁路行为，
// 不参与会话的线协议，运行中也应该能随手关掉（比如不想让它打网络）。
func (e *Engine) SetAutoProbeGateway(enabled bool) session.Config {
	e.mu.Lock()
	e.cfg.AutoProbeGateway = enabled
	cfg := e.cfg
	e.mu.Unlock()
	state := "关闭"
	if enabled {
		state = "开启"
	}
	e.reporter.Logf(obs.Info, obs.TagProbe, "自动网关探测已%s", state)
	e.pushState()
	return cfg
}

// UseDiscoveredVehicle 把探到的车机地址写进配置，作为「一键联调」的入口。
//
// 车机地址要同时落到 PhoneProbeHost（手机主动探针的目标）和 PhoneHost
// （车机模拟器要连的对端），这样两种角色都能直接用。
func (e *Engine) UseDiscoveredVehicle(ip string, port int) (session.Config, error) {
	if ip == "" {
		return e.Config(), errors.New("engine: 地址为空")
	}
	cfg := e.Config()
	cfg.PhoneProbeHost = ip
	cfg.PhoneHost = ip
	if port > 0 {
		cfg.ProbePort = port
	}
	// 用真车联调时角色一定是手机模拟器：车机是对面那台真设备。
	cfg.Mode = session.ModePhone
	saved, err := e.SetConfig(cfg)
	if err != nil {
		return saved, err
	}
	e.reporter.Logf(obs.Info, obs.TagProbe,
		"已套用车机地址 %s:%d，角色切到手机模拟器，点启动即可等它回连 %d/%d/%d",
		ip, cfg.ProbePort, saved.PXCPort, saved.CtrlPort, saved.DataPort)
	e.pushState()
	return saved, nil
}

// DiscoverySummary 给 CLI 用的一行摘要。
func DiscoverySummary(scan session.GatewayScan) string {
	return fmt.Sprintf("候选 %d 个，命中 %d 个，端口 %d..%d，耗时 %dms",
		len(scan.Results), scan.Hits, scan.PortFrom, scan.PortTo, scan.DurationMs)
}
