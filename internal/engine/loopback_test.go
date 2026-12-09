package engine

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// freeBasePort 找一段连续 4 个可 bind 的端口，避免与真机端口和其它测试冲突。
func freeBasePort(t *testing.T) int {
	t.Helper()
	for base := 41000; base < 45000; base += 8 {
		listeners := make([]net.Listener, 0, 4)
		ok := true
		for offset := 0; offset < 4; offset++ {
			listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", base+offset))
			if err != nil {
				ok = false
				break
			}
			listeners = append(listeners, listener)
		}
		for _, listener := range listeners {
			_ = listener.Close()
		}
		if ok {
			return base
		}
	}
	t.Fatal("找不到连续 4 个空闲端口")
	return 0
}

type capture struct {
	mu      sync.Mutex
	records []obs.Record
}

func (c *capture) log(record obs.Record) {
	c.mu.Lock()
	c.records = append(c.records, record)
	c.mu.Unlock()
}

func (c *capture) contains(substr string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, record := range c.records {
		if strings.Contains(record.Msg, substr) {
			return true
		}
	}
	return false
}

func (c *capture) dump() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, record := range c.records {
		fmt.Fprintf(&b, "[%s %s %s] %s\n", record.Level, record.Role, record.Tag, record.Msg)
	}
	return b.String()
}

func loopbackConfig(t *testing.T) session.Config {
	t.Helper()
	base := freeBasePort(t)
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeLoopback
	cfg.ProbePort = base
	cfg.PXCPort = base + 1
	cfg.CtrlPort = base + 2
	cfg.DataPort = base + 3
	cfg.PhoneHost = "127.0.0.1"
	cfg.PhoneProbeHost = "127.0.0.1"
	cfg.PhoneListenHost = "127.0.0.1"
	cfg.ProbeBindHost = "127.0.0.1"
	// 单测里不碰 5353，也不往用户目录写码流。
	cfg.AdvertiseMDNS = false
	cfg.RecordStream = false
	cfg.PullIntervalMs = 5
	cfg.OutputDir = t.TempDir()
	return cfg
}

// runLoopback 跑一次 loopback 并等到收到至少 minFrames 帧或超时。
func runLoopback(t *testing.T, cfg session.Config, minFrames uint64, timeout time.Duration) (session.Snapshot, *capture) {
	t.Helper()
	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log

	eng := New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })

	deadline := time.Now().Add(timeout)
	var snapshot session.Snapshot
	for time.Now().Before(deadline) {
		snapshot = eng.Snapshot()
		if snapshot.Stats.Frames >= minFrames {
			break
		}
		if snapshot.HU != nil && snapshot.HU.Phase == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	snapshot = eng.Snapshot()
	return snapshot, recorder
}

func stepByKey(state *session.RoleState, key string) (obs.Step, bool) {
	if state == nil {
		return obs.Step{}, false
	}
	for _, step := range state.Steps {
		if step.Key == key {
			return step, true
		}
	}
	return obs.Step{}, false
}

func requireStepOK(t *testing.T, state *session.RoleState, key string, dump func() string) obs.Step {
	t.Helper()
	step, ok := stepByKey(state, key)
	if !ok {
		t.Fatalf("时序里没有步骤 %q\n%s", key, dump())
	}
	if step.Status != obs.StepOK {
		t.Fatalf("步骤 %q 状态 %s（%s）\n%s", key, step.Status, step.Detail, dump())
	}
	return step
}

func TestLoopbackCompletesFullHandshakeAndPullsFrames(t *testing.T) {
	snapshot, logs := runLoopback(t, loopbackConfig(t), 5, 10*time.Second)

	if snapshot.HU == nil || snapshot.Phone == nil {
		t.Fatalf("loopback 应同时有两个角色: hu=%v phone=%v", snapshot.HU != nil, snapshot.Phone != nil)
	}
	// 03 速查 §5 的整条会话时序都要跑通。
	for _, key := range []string{
		"probe", "pxc", "connectType", "clientInfo", "huidProof", "p2c", "authResult", "extra",
		"heartbeat", "ctrl", "config", "configExtend", "dataStart", "dataConn", "firstFrame",
	} {
		requireStepOK(t, snapshot.HU, key, logs.dump)
	}
	for _, key := range []string{"listen", "probeOut", "clientInfo", "ctrlAccept", "config", "dataStart", "dataAccept", "firstPull"} {
		requireStepOK(t, snapshot.Phone, key, logs.dump)
	}

	stats := snapshot.Stats
	if stats.Frames < 5 {
		t.Fatalf("应至少拉到 5 帧，实际 %d\n%s", stats.Frames, logs.dump())
	}
	if stats.Pulls < stats.Frames {
		t.Fatalf("114 次数 %d 少于收到的帧数 %d：拉流应是请求-应答式", stats.Pulls, stats.Frames)
	}
	if !stats.SawSPS || !stats.SawPPS || !stats.SawIDR {
		t.Fatalf("码流缺少参数集/关键帧: %+v", stats)
	}
	if stats.EmptyResponses != 0 || stats.Timeouts != 0 || stats.NonAnnexB != 0 {
		t.Fatalf("出现协议层异常: empty=%d timeout=%d nonAnnexB=%d", stats.EmptyResponses, stats.Timeouts, stats.NonAnnexB)
	}

	// 心跳必须回 ACK type，禁止 echo（03 速查 §2）。
	if !logs.contains("心跳应答命令字 0x70000001") {
		t.Fatalf("没看到 0x70000001 心跳 ACK 的证据\n%s", logs.dump())
	}
	// encryptedHUID 的 RSA 公钥解密校验要真的跑过。
	if !logs.contains("encryptedHUID 校验通过") {
		t.Fatalf("HUID RSA 证明未通过\n%s", logs.dump())
	}
	// 手机端按 16 向下对齐后应答（docs §5.6）。
	configStep := requireStepOK(t, snapshot.HU, "config", logs.dump)
	if !strings.Contains(configStep.Detail, "1024x592") {
		t.Fatalf("config 应答宽高应按 16 对齐成 1024x592，实际 %q", configStep.Detail)
	}
}

// xorKey != 0 是文档里写了但 easyconn-pi / iOS 客户端都没走的分支，
// 这条用例保证两端的变换实现互为逆运算。
func TestLoopbackWithNonZeroXorKey(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.XorKey = 0xdead_beef
	snapshot, logs := runLoopback(t, cfg, 3, 10*time.Second)

	requireStepOK(t, snapshot.HU, "firstFrame", logs.dump)
	if snapshot.Stats.Frames < 3 {
		t.Fatalf("xorKey=0x%08x 下应正常收帧，实际 %d\n%s", cfg.XorKey, snapshot.Stats.Frames, logs.dump())
	}
	if !snapshot.Stats.SawIDR || snapshot.Stats.NonAnnexB != 0 {
		t.Fatalf("xor 还原后码流应仍是合法 Annex-B: %+v", snapshot.Stats)
	}
}

// iOS createPackage 的 (len ^ type) 变体：两端用同一策略时应完全互通。
func TestLoopbackWithLenXorTypeTrailer(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.TrailerPolicy = protocol.TrailerLenXorType.String()
	cfg.StrictTrailer = true
	snapshot, logs := runLoopback(t, cfg, 3, 10*time.Second)

	requireStepOK(t, snapshot.HU, "config", logs.dump)
	requireStepOK(t, snapshot.HU, "firstFrame", logs.dump)
	if snapshot.Stats.Frames < 3 {
		t.Fatalf("lenXorType 策略下应正常收帧，实际 %d\n%s", snapshot.Stats.Frames, logs.dump())
	}
}

func TestLoopbackRVPortVariant(t *testing.T) {
	cfg := loopbackConfig(t).ApplyVariant(protocol.VariantRV)
	// ApplyVariant 会把端口改回真机常量，这里再挪回测试段避免冲突。
	base := freeBasePort(t)
	cfg.ProbePort, cfg.PXCPort, cfg.CtrlPort, cfg.DataPort = base, base+1, base+2, base+3
	snapshot, logs := runLoopback(t, cfg, 3, 10*time.Second)

	if snapshot.Ports.Variant != string(protocol.VariantRV) {
		t.Fatalf("端口变体应为 rv，实际 %s", snapshot.Ports.Variant)
	}
	if snapshot.Ports.CtrlName != "RV Ctrl" || snapshot.Ports.DataName != "RV Data" {
		t.Fatalf("变体标签不对: %+v", snapshot.Ports)
	}
	requireStepOK(t, snapshot.HU, "firstFrame", logs.dump)
	if snapshot.Stats.Frames < 3 {
		t.Fatalf("RV 变体下应正常收帧，实际 %d\n%s", snapshot.Stats.Frames, logs.dump())
	}
}

// 复现 docs/projection-protocol.md §7.4/§7.5 的真机失败模式：
// 手机对首个 114 回空应答 → 车机必须把整场会话判成报废，而不是继续等。
func TestLoopbackFirstFrameStarvationFailsSession(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.PhoneStarveFirstPull = true
	snapshot, logs := runLoopback(t, cfg, 1, 6*time.Second)

	step, ok := stepByKey(snapshot.HU, "firstFrame")
	if !ok {
		t.Fatalf("缺少首帧步骤\n%s", logs.dump())
	}
	if step.Status != obs.StepFail {
		t.Fatalf("首帧空应答时该步骤应为 fail，实际 %s（%s）\n%s", step.Status, step.Detail, logs.dump())
	}
	if snapshot.Stats.EmptyResponses == 0 {
		t.Fatal("空应答应被计数")
	}
	if snapshot.HU.Phase != "failed" {
		t.Fatalf("车机应进入 failed，实际 %s", snapshot.HU.Phase)
	}
	// 握手本身是通的，失败只在媒体面：这正是文档 §7.5 的第二类失败模式。
	requireStepOK(t, snapshot.HU, "dataStart", logs.dump)
}

// 停止时必须主动关掉数据连接：拉流读超时可能有数秒，Stop 不能挂那么久。
func TestStopIsPromptWhilePulling(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.PullIntervalMs = 200
	cfg.PullTimeoutMs = 30_000

	reporter := obs.New("sys")
	eng := New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && eng.Snapshot().Stats.Frames == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if eng.Snapshot().Stats.Frames == 0 {
		t.Fatal("没进入拉流状态，这条用例前提不成立")
	}

	start := time.Now()
	if err := eng.Stop(); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Stop 花了 %s，说明还在等 pullTimeout(%dms)", elapsed, cfg.PullTimeoutMs)
	}
	if eng.Running() {
		t.Fatal("Stop 之后 Running 应为 false")
	}
}

func TestPhoneOnlyModeStartsListenersAndStopsClean(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.Mode = session.ModePhone

	eng := New(obs.New("sys"))
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	snapshot := eng.Snapshot()
	if snapshot.HU != nil {
		t.Fatal("phone 模式不应起车机角色")
	}
	if snapshot.Phone == nil || len(snapshot.Phone.Listening) != 3 {
		t.Fatalf("手机模拟器应监听三口: %+v", snapshot.Phone)
	}
	if err := eng.Stop(); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	// 停止后端口必须真的释放，否则下一轮启动会 bind 失败。
	addr := fmt.Sprintf("127.0.0.1:%d", cfg.PXCPort)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("停止后 %s 仍被占用: %v", addr, err)
	}
	_ = listener.Close()
}

// 车机模拟器单独跑、对面没有手机时应快速失败在 connect 那一步（不卡等超时），
// 然后**回到等探针**而不是收摊。
//
// 这条用例原来断言的是「停在 failed」。改掉是因为那个终态本身就是死局：探针口还开着，
// 却没有会话去回连后来才探进来的手机（生效地址在会话开始时定一次，README §7.7），
// 于是 iPhone 怎么探都没人理。现在保留「快速失败 + 失败原因可见」这两点，
// 终态改成 awaitProbe。
func TestHUOnlyModeFailsFastThenAwaitsProbe(t *testing.T) {
	cfg := loopbackConfig(t)
	cfg.Mode = session.ModeHU
	cfg.ConnectTimeoutMs = 500
	cfg.AutoReconnect = false

	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	eng := New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })

	deadline := time.Now().Add(5 * time.Second)
	var snapshot session.Snapshot
	for time.Now().Before(deadline) {
		snapshot = eng.Snapshot()
		if snapshot.HU != nil && snapshot.HU.Phase == "awaitProbe" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if snapshot.HU == nil || snapshot.HU.Phase != "awaitProbe" {
		t.Fatalf("连不上手机后应回到等探针，实际 %+v\n%s", snapshot.HU, recorder.dump())
	}
	// 失败原因必须留在快照里，否则界面上只剩「等手机来探」，看不出上一次为什么没连上。
	if !strings.Contains(snapshot.HU.Error, "连接 PXC") {
		t.Fatalf("应保留 connect PXC 的失败原因，实际 %q", snapshot.HU.Error)
	}
	if !recorder.contains("回到等探针状态") {
		t.Fatalf("日志要说清接下来在等什么\n%s", recorder.dump())
	}
	// 探针口仍然在监听：这是手机唯一能把自己地址告诉车机的入口。
	if len(snapshot.HU.Listening) == 0 {
		t.Fatal("探针口应已监听")
	}
}

// 真机联调的常态：手机比车机晚上线。车机启动时手填地址连不上，
// 之后手机来探一次，就该学到地址并把整场会话跑通。
func TestHUConnectsPhoneThatShowsUpAfterFirstFailure(t *testing.T) {
	base := freeBasePort(t)

	huCfg := loopbackConfig(t)
	huCfg.Mode = session.ModeHU
	huCfg.ProbePort, huCfg.PXCPort, huCfg.CtrlPort, huCfg.DataPort = base, base+1, base+2, base+3
	// GUI 的出厂值组合：手填 127.0.0.1 + 不自动重连。这正是原来的死局配置。
	huCfg.PhoneHost = "127.0.0.1"
	huCfg.AutoReconnect = false
	huCfg.ConnectTimeoutMs = 500

	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	vehicle := New(reporter)
	if _, err := vehicle.SetConfig(huCfg); err != nil {
		t.Fatalf("车机配置非法: %v", err)
	}
	if err := vehicle.Start(); err != nil {
		t.Fatalf("启动车机失败: %v", err)
	}
	t.Cleanup(func() { _ = vehicle.Stop() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if state := vehicle.Snapshot().HU; state != nil && state.Phase == "awaitProbe" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state := vehicle.Snapshot().HU; state == nil || state.Phase != "awaitProbe" {
		t.Fatalf("车机应先连不上再回到等探针，实际 %+v\n%s", state, recorder.dump())
	}

	// 手机这时才上线，监听车机要连的三口。
	phoneCfg := loopbackConfig(t)
	phoneCfg.Mode = session.ModePhone
	phoneCfg.ProbePort, phoneCfg.PXCPort, phoneCfg.CtrlPort, phoneCfg.DataPort = base, base+1, base+2, base+3
	phoneCfg.PhoneListenHost = "127.0.0.1"
	phoneCfg.PhoneProbeGateway = false
	phoneEngine := New(obs.New("sys"))
	if _, err := phoneEngine.SetConfig(phoneCfg); err != nil {
		t.Fatalf("手机配置非法: %v", err)
	}
	if err := phoneEngine.Start(); err != nil {
		t.Fatalf("启动手机失败: %v", err)
	}
	t.Cleanup(func() { _ = phoneEngine.Stop() })

	// 手机去探车机探针口 —— 车机知道手机在哪的唯一途径。
	results := discovery.ProbeCandidates(context.Background(),
		[]session.ProbeCandidate{{IP: "127.0.0.1", Source: session.SourceManual}},
		discovery.ProbeOptions{PortFrom: base, PortCount: 1, Timeout: 2 * time.Second})
	if len(results) != 1 || !results[0].Hit {
		t.Fatalf("探针应握手成功: %+v", results)
	}

	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && vehicle.Snapshot().Stats.Frames == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	snapshot := vehicle.Snapshot()
	if snapshot.Stats.Frames == 0 {
		t.Fatalf("手机上线并探过之后，车机应连上并拉到帧\n%s", recorder.dump())
	}
	requireStepOK(t, snapshot.HU, "firstFrame", recorder.dump)
}

func TestSetConfigRejectedWhileRunning(t *testing.T) {
	cfg := loopbackConfig(t)
	reporter := obs.New("sys")
	eng := New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })

	if _, err := eng.SetConfig(cfg); err == nil {
		t.Fatal("运行中修改配置应被拒绝")
	}
	if err := eng.Start(); err == nil {
		t.Fatal("重复启动应被拒绝")
	}
}

// 触控归一化必须用 config(16) 协商后的采集尺寸（1024x592），而不是配置里请求的
// 1024x600：用后者算 y 会偏 4 个像素。这里让坐标在两端之间往返一圈来验证。
func TestTouchUsesNegotiatedCaptureSizeForNormalization(t *testing.T) {
	cfg := loopbackConfig(t)
	reporter := obs.New("sys")
	recorder := &capture{}
	reporter.OnLog = recorder.log

	eng := New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && eng.Snapshot().Stats.Frames == 0 {
		time.Sleep(20 * time.Millisecond)
	}

	// 592 的正中是 296；若按 600 归一化，手机端会还原成 292。
	const wantX, wantY = 512, 296
	if err := eng.SendTouch("down", wantX, wantY); err != nil {
		t.Fatalf("回注触控失败: %v", err)
	}
	if err := eng.SendKey(3); err != nil {
		t.Fatalf("回注按键失败: %v", err)
	}

	want := fmt.Sprintf("像素(%d,%d)", wantX, wantY)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !recorder.contains(want) {
		time.Sleep(20 * time.Millisecond)
	}
	if !recorder.contains(want) {
		t.Fatalf("手机端没有还原出 %s（说明归一化用错了尺寸）\n%s", want, recorder.dump())
	}
	if !recorder.contains("key=3") {
		t.Fatalf("按键事件未到达手机端\n%s", recorder.dump())
	}
}

func TestSendTouchRequiresRunningHU(t *testing.T) {
	eng := New(obs.New("sys"))
	if err := eng.SendTouch("down", 10, 10); err == nil {
		t.Fatal("未运行时回注触控应报错")
	}
	if err := eng.SendKey(3); err == nil {
		t.Fatal("未运行时回注按键应报错")
	}
}

func TestSendTouchRejectsUnknownAction(t *testing.T) {
	eng := New(obs.New("sys"))
	if _, err := eng.SetConfig(loopbackConfig(t)); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && eng.Snapshot().Stats.Frames == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	err := eng.SendTouch("wiggle", 0, 0)
	if err == nil {
		t.Fatal("未知动作应报错")
	}
	if !strings.Contains(err.Error(), "未知触摸动作") {
		t.Fatalf("错误信息应指出动作非法，实际 %v", err)
	}
}
