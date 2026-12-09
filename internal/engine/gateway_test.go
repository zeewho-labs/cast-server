package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/session"
)

// 用真的 HU 模拟器（listen 探针口）当被探目标，端到端验证
// 「网关探针 → 命中 → 一键套用地址」这条链路。
func TestProbeGatewaysFindsRunningHUSimulator(t *testing.T) {
	base := freeBasePort(t)

	// 先把车机模拟器跑起来：它会 listen 探针口等人来探。
	vehicleCfg := loopbackConfig(t)
	vehicleCfg.Mode = session.ModeHU
	vehicleCfg.ProbePort = base
	vehicleCfg.PXCPort = base + 1
	vehicleCfg.CtrlPort = base + 2
	vehicleCfg.DataPort = base + 3
	vehicleCfg.PhoneHost = "127.0.0.1"
	vehicleCfg.ConnectTimeoutMs = 500

	vehicle := New(obs.New("sys"))
	if _, err := vehicle.SetConfig(vehicleCfg); err != nil {
		t.Fatalf("车机配置非法: %v", err)
	}
	if err := vehicle.Start(); err != nil {
		t.Fatalf("启动车机模拟器失败: %v", err)
	}
	t.Cleanup(func() { _ = vehicle.Stop() })
	waitForProbeListener(t, vehicle)

	// 再用另一个引擎去探它。
	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	seeker := New(reporter)
	seekerCfg := session.DefaultConfig()
	seekerCfg.Mode = session.ModePhone
	seekerCfg.ProbePort = base
	seekerCfg.PhoneProbeHost = "127.0.0.1"
	seekerCfg.PhoneHost = "127.0.0.1"
	seekerCfg.GatewayProbeTimeoutMs = 400
	seekerCfg.GatewayIncludeKnown = false
	if _, err := seeker.SetConfig(seekerCfg); err != nil {
		t.Fatalf("探测方配置非法: %v", err)
	}

	scan, err := seeker.ProbeGateways(context.Background())
	if err != nil {
		t.Fatalf("探测失败: %v", err)
	}
	hit, ok := scan.FirstHit()
	if !ok {
		t.Fatalf("应命中本机车机模拟器 127.0.0.1:%d\n结果=%+v\n日志=\n%s", base, scan.Results, recorder.dump())
	}
	if hit.IP != "127.0.0.1" || hit.Port != base {
		t.Fatalf("命中地址不对: %s:%d", hit.IP, hit.Port)
	}
	if hit.Status != "true" {
		t.Fatalf("车机应回 status=true，实际 %q", hit.Status)
	}
	if !strings.Contains(scan.Hint, "已发现车机") {
		t.Fatalf("提示应说明发现了车机: %q", scan.Hint)
	}
	if !recorder.contains("网关探针开始") || !recorder.contains("网关探针结束") {
		t.Fatalf("探测过程要有日志留痕\n%s", recorder.dump())
	}

	// 快照里要带上这轮结果，前端才看得到。
	if snapshot := seeker.Snapshot(); snapshot.Gateway.Hits != 1 {
		t.Fatalf("快照里的探测结果不对: %+v", snapshot.Gateway)
	}

	// 一键套用：地址要同时落到探针目标与车机模拟器的对端。
	saved, err := seeker.UseDiscoveredVehicle(hit.IP, hit.Port)
	if err != nil {
		t.Fatalf("套用地址失败: %v", err)
	}
	if saved.PhoneProbeHost != hit.IP || saved.PhoneHost != hit.IP || saved.ProbePort != hit.Port {
		t.Fatalf("套用后配置不对: %+v", saved)
	}
	if saved.Mode != session.ModePhone {
		t.Fatalf("真车联调时角色应为手机模拟器，实际 %s", saved.Mode)
	}
}

func waitForProbeListener(t *testing.T, eng *Engine) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if state := eng.Snapshot().HU; state != nil && len(state.Listening) > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("车机模拟器的探针口没起来")
}

func TestProbeGatewaysReportsMissWithHint(t *testing.T) {
	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	eng := New(reporter)

	cfg := session.DefaultConfig()
	cfg.Mode = session.ModePhone
	// TEST-NET-3 保证不可达，且只探它。
	cfg.PhoneProbeHost = "203.0.113.9"
	cfg.PhoneHost = "203.0.113.9"
	cfg.GatewayProbeTimeoutMs = 150
	cfg.GatewayIncludeKnown = false
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}

	scan, err := eng.ProbeGateways(context.Background())
	if err != nil {
		t.Fatalf("探测不该返回错误: %v", err)
	}
	if scan.Hits != 0 {
		t.Fatalf("不该命中: %+v", scan.Results)
	}
	if scan.Hint == "" {
		t.Fatal("未命中必须给可操作提示")
	}
	if !recorder.contains("网关探针结束") {
		t.Fatalf("结束日志缺失\n%s", recorder.dump())
	}
	// 端口区间必须覆盖 10 个：车端 bind 失败会顺延。
	if scan.PortTo-scan.PortFrom != 9 {
		t.Fatalf("端口区间应是 10 个，实际 %d..%d", scan.PortFrom, scan.PortTo)
	}
}

func TestSetAutoProbeGatewayWorksWhileRunning(t *testing.T) {
	eng := New(obs.New("sys"))
	if _, err := eng.SetConfig(loopbackConfig(t)); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })

	// 普通配置提交在运行中会被拒；自动探测开关是 app 级旁路，必须能改。
	if _, err := eng.SetConfig(eng.Config()); err == nil {
		t.Fatal("运行中改整份配置应被拒绝，这条用例的前提不成立")
	}
	if cfg := eng.SetAutoProbeGateway(false); cfg.AutoProbeGateway {
		t.Fatal("关闭自动探测未生效")
	}
	if cfg := eng.SetAutoProbeGateway(true); !cfg.AutoProbeGateway {
		t.Fatal("开启自动探测未生效")
	}
}

func TestStartAutoDiscoveryRunsOnceAndStopsCleanly(t *testing.T) {
	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	eng := New(reporter)

	cfg := session.DefaultConfig()
	cfg.Mode = session.ModePhone
	cfg.PhoneProbeHost = "203.0.113.9"
	cfg.PhoneHost = "203.0.113.9"
	cfg.GatewayProbeTimeoutMs = 120
	cfg.GatewayIncludeKnown = false
	cfg.GatewayWatchIntervalMs = 1000
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}

	eng.StartAutoDiscovery()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && eng.GatewayScan().At == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	scan := eng.GatewayScan()
	if scan.At == 0 {
		t.Fatalf("启动后应自动探一轮\n%s", recorder.dump())
	}
	if scan.Trigger != "startup" {
		t.Fatalf("首轮触发来源应是 startup，实际 %q", scan.Trigger)
	}

	start := time.Now()
	eng.StopAutoDiscovery()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("StopAutoDiscovery 花了 %s，取消没生效", elapsed)
	}
	// 停完再停一次不该 panic 或挂住。
	eng.StopAutoDiscovery()
}

func TestAutoDiscoveryRespectsDisabledFlag(t *testing.T) {
	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	eng := New(reporter)

	cfg := session.DefaultConfig()
	cfg.AutoProbeGateway = false
	cfg.GatewayWatchIntervalMs = 1000
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	eng.StartAutoDiscovery()
	time.Sleep(300 * time.Millisecond)
	eng.StopAutoDiscovery()

	if eng.GatewayScan().At != 0 {
		t.Fatal("关掉自动探测后不该主动探")
	}
	if !recorder.contains("自动网关探测已关闭") {
		t.Fatalf("应说明为什么没探\n%s", recorder.dump())
	}
}

// 扮演车机时不该去找车机（README §7.3）。这不只是语义洁癖：本机有 VPN 隧道时
// 系统会把隧道地址列成默认路由，这一轮探测会连上本进程自己的探针口，
// 车机再把那条连接的源地址学成「手机」，于是自己给自己投屏。
func TestAutoDiscoverySkippedWhilePlayingVehicle(t *testing.T) {
	for _, mode := range []session.Mode{session.ModeHU, session.ModeLoopback} {
		t.Run(string(mode), func(t *testing.T) {
			recorder := &capture{}
			reporter := obs.New("sys")
			reporter.OnLog = recorder.log
			eng := New(reporter)

			cfg := session.DefaultConfig()
			cfg.Mode = mode
			cfg.AutoProbeGateway = true
			cfg.GatewayProbeTimeoutMs = 120
			cfg.GatewayWatchIntervalMs = 1000
			if _, err := eng.SetConfig(cfg); err != nil {
				t.Fatalf("配置非法: %v", err)
			}

			eng.StartAutoDiscovery()
			time.Sleep(300 * time.Millisecond)
			eng.StopAutoDiscovery()

			if eng.GatewayScan().At != 0 {
				t.Fatalf("%s 角色下不该自动探网关: %+v", mode, eng.GatewayScan())
			}
			if !recorder.contains("本机自己就在扮演车机") {
				t.Fatalf("要说清为什么不探\n%s", recorder.dump())
			}
			// 手动重探是明确的用户意图，任何角色下都该照做。
			if _, err := eng.ProbeGateways(context.Background()); err != nil {
				t.Fatalf("手动重探不该被角色挡掉: %v", err)
			}
			if eng.GatewayScan().At == 0 {
				t.Fatal("手动重探应真的跑了一轮")
			}
		})
	}
}

func TestUseDiscoveredVehicleRejectsEmptyIP(t *testing.T) {
	eng := New(obs.New("sys"))
	if _, err := eng.UseDiscoveredVehicle("", 0); err == nil {
		t.Fatal("空地址应报错")
	}
}

func TestDiscoverySummaryIsReadable(t *testing.T) {
	summary := DiscoverySummary(session.GatewayScan{
		Results:    make([]session.ProbeResult, 3),
		Hits:       1,
		PortFrom:   10930,
		PortTo:     10939,
		DurationMs: 42,
	})
	for _, want := range []string{"候选 3 个", "命中 1 个", "10930..10939", "42ms"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("摘要缺少 %q：%s", want, summary)
		}
	}
}

// 手机模拟器启动时应自己发起一轮网关探测（角色归属：这是手机侧行为）。
func TestPhoneRoleProbesGatewayOnStart(t *testing.T) {
	base := freeBasePort(t)

	vehicleCfg := loopbackConfig(t)
	vehicleCfg.Mode = session.ModeHU
	vehicleCfg.ProbePort = base
	vehicleCfg.PXCPort = base + 1
	vehicleCfg.CtrlPort = base + 2
	vehicleCfg.DataPort = base + 3
	vehicleCfg.ConnectTimeoutMs = 400
	vehicle := New(obs.New("sys"))
	if _, err := vehicle.SetConfig(vehicleCfg); err != nil {
		t.Fatalf("车机配置非法: %v", err)
	}
	if err := vehicle.Start(); err != nil {
		t.Fatalf("启动车机模拟器失败: %v", err)
	}
	t.Cleanup(func() { _ = vehicle.Stop() })
	waitForProbeListener(t, vehicle)

	// 手机模拟器要监听三口，用另一段端口避免与车机模拟器抢。
	phoneBase := freeBasePort(t)
	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	phoneEngine := New(reporter)
	phoneCfg := session.DefaultConfig()
	phoneCfg.Mode = session.ModePhone
	phoneCfg.PhoneListenHost = "127.0.0.1"
	phoneCfg.PXCPort = phoneBase + 1
	phoneCfg.CtrlPort = phoneBase + 2
	phoneCfg.DataPort = phoneBase + 3
	// 探针目标指向真「车机」的端口。
	phoneCfg.ProbePort = base
	phoneCfg.PhoneProbeHost = "127.0.0.1"
	phoneCfg.PhoneHost = "127.0.0.1"
	phoneCfg.PhoneProbeGateway = true
	phoneCfg.GatewayProbeTimeoutMs = 400
	phoneCfg.GatewayIncludeKnown = false
	phoneCfg.RecordStream = false
	phoneCfg.AdvertiseMDNS = false
	if _, err := phoneEngine.SetConfig(phoneCfg); err != nil {
		t.Fatalf("手机配置非法: %v", err)
	}
	if err := phoneEngine.Start(); err != nil {
		t.Fatalf("启动手机模拟器失败: %v", err)
	}
	t.Cleanup(func() { _ = phoneEngine.Stop() })

	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if state := phoneEngine.Snapshot().Phone; state != nil {
			if step, ok := stepByKey(state, "probeOut"); ok && step.Status == obs.StepOK {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	state := phoneEngine.Snapshot().Phone
	if state == nil {
		t.Fatal("手机角色缺失")
	}
	step, ok := stepByKey(state, "probeOut")
	if !ok || step.Status != obs.StepOK {
		t.Fatalf("手机模拟器启动时应探到车机，实际 %+v\n%s", step, recorder.dump())
	}
	if !strings.Contains(step.Detail, "127.0.0.1") {
		t.Fatalf("时序详情应带命中地址: %q", step.Detail)
	}
	// 探测结果也要并进全局快照。
	if phoneEngine.GatewayScan().Hits == 0 {
		t.Fatalf("手机侧探测结果应并进快照: %+v", phoneEngine.GatewayScan())
	}
}

// loopback 自测不该被网关探测干扰：那里用固定 host 保证确定性。
func TestLoopbackSkipsGatewayProbeInPhoneRole(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.PhoneProbeGateway = true
	snapshot, logs := runLoopback(t, cfg, 3, 10*time.Second)

	if snapshot.Stats.Frames < 3 {
		t.Fatalf("loopback 仍应正常出帧，实际 %d 帧\n%s", snapshot.Stats.Frames, logs.dump())
	}
	requireStepOK(t, snapshot.Phone, "probeOut", logs.dump)
	// loopback 里手机角色不该跑网关扫描，快照里的 gateway 应保持空。
	if scan := snapshot.Gateway; scan.At != 0 {
		t.Fatalf("loopback 下不该发起网关探测: %+v", scan)
	}
}

func TestScanOptionsForFeedsConfiguredProbePort(t *testing.T) {
	cfg := session.DefaultConfig()
	cfg.ProbePort = 11930
	opts := discovery.ScanOptionsFor(cfg, "manual")
	from, to := opts.Probe.PortRange()
	if from != 11930 || to != 11939 {
		t.Fatalf("端口区间应跟随配置: %d..%d", from, to)
	}
}
