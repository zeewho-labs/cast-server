package engine

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// phoneIP 是这些用例里「手机」的地址。
//
// 用回环而不是本机网卡地址：车机现在会拒绝把**本机非 loopback 网卡上的地址**学成手机
// （那是自己探到了自己，见 TestProbeFromOwnAddressIsAckedButNotLearned），而一台机器上
// 又造不出真正属于别人的源地址。回环是唯一既能真连、又代表「另一个对端」的地址，
// README §8 的同机双进程联调就是这么跑的。
const phoneIP = "127.0.0.1"

// localIPv4 找一个本机的非回环 IPv4，用来构造「本机自己探到自己」。
func localIPv4(t *testing.T) string {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Skipf("枚举网卡失败: %v", err)
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip := ipNet.IP.To4(); ip != nil && !ip.IsLinkLocalUnicast() {
				return ip.String()
			}
		}
	}
	t.Skip("本机没有非回环 IPv4，跳过")
	return ""
}

// sendProbe 从指定本地地址向车机探针口发一次完整探针握手。
func sendProbe(t *testing.T, localIP, host string, port int, phoneType string) {
	t.Helper()
	dialer := net.Dialer{
		// 绑定源地址，这样车机看到的 RemoteAddr 就是我们指定的那个网卡地址。
		LocalAddr: &net.TCPAddr{IP: net.ParseIP(localIP)},
		Timeout:   3 * time.Second,
	}
	conn, err := dialer.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("从 %s 探 %s:%d 失败: %v", localIP, host, port, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	frame, err := protocol.NewPXCJSON(protocol.CmdProbe, 0, protocol.ProbeRequest{
		PhoneType:   phoneType,
		PackageName: "com.cfmoto",
	})
	if err != nil {
		t.Fatalf("构造探针失败: %v", err)
	}
	if _, err := conn.Write(frame.Encode()); err != nil {
		t.Fatalf("发探针失败: %v", err)
	}
	framer := protocol.NewPXCFramer(64 << 10)
	buf := make([]byte, 1024)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			reply, ok, ferr := framer.Next()
			if ferr != nil {
				t.Fatalf("解析 ACK 失败: %v", ferr)
			}
			if ok {
				if reply.Command != protocol.CmdProbeReply {
					t.Fatalf("期望探针 ACK，收到 %s", protocol.PXCCommandName(reply.Command))
				}
				return
			}
		}
		if err != nil {
			t.Fatalf("等 ACK 失败: %v", err)
		}
	}
}

// startHU 起一个只跑车机模拟器的引擎，探针口绑 0.0.0.0 以便从任意本机地址探进来。
func startHU(t *testing.T, mutate func(*session.Config)) (*Engine, *capture, int) {
	t.Helper()
	base := freeBasePort(t)
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.ProbeBindHost = "0.0.0.0"
	cfg.ProbePort = base
	cfg.PXCPort = base + 1
	cfg.CtrlPort = base + 2
	cfg.DataPort = base + 3
	cfg.PhoneHost = ""
	cfg.AdvertiseMDNS = false
	cfg.AutoProbeGateway = false
	cfg.RecordStream = false
	cfg.ConnectTimeoutMs = 500
	cfg.OutputDir = t.TempDir()
	if mutate != nil {
		mutate(&cfg)
	}

	recorder := &capture{}
	reporter := obs.New("sys")
	reporter.OnLog = recorder.log
	eng := New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	if err := eng.Start(); err != nil {
		t.Fatalf("启动车机模拟器失败: %v", err)
	}
	t.Cleanup(func() { _ = eng.Stop() })
	waitForProbeListener(t, eng)
	return eng, recorder, base
}

func waitForLearned(t *testing.T, eng *Engine, wantIP string, logs *capture) session.PhoneAddrState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := eng.PhoneAddr()
		if state.Source == session.AddrLearned && state.Effective == wantIP {
			return state
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("没有学到手机地址 %s，当前 %+v\n%s", wantIP, eng.PhoneAddr(), logs.dump())
	return session.PhoneAddrState{}
}

// 核心场景：手机来探 → 车机学到该地址 → 用它发起回连。
func TestHULearnsPhoneAddressFromProbeAndDialsIt(t *testing.T) {
	ip := phoneIP
	eng, logs, probePort := startHU(t, nil)

	// 车机没有手机地址，此刻应该在等探针。
	if state := eng.PhoneAddr(); state.Source != session.AddrPending {
		t.Fatalf("启动时应处于等待探针状态: %+v", state)
	}

	sendProbe(t, ip, ip, probePort, "iOS")
	state := waitForLearned(t, eng, ip, logs)

	if state.Policy != session.PolicyLearnFirst {
		t.Fatalf("默认策略应是 learnFirst，实际 %s", state.Policy)
	}
	if len(state.Learned) == 0 || state.Learned[0].IP != ip {
		t.Fatalf("学习历史里应有该地址: %+v", state.Learned)
	}
	if state.Learned[0].PhoneType != "iOS" {
		t.Fatalf("应记下 phoneType: %+v", state.Learned[0])
	}
	if state.Learned[0].Transport != protocol.TransportIOS {
		t.Fatalf("iOS 应映射成 transport 6，实际 %d", state.Learned[0].Transport)
	}
	if state.Learned[0].ProbePort != probePort {
		t.Fatalf("应记下实际探针端口 %d，实际 %d", probePort, state.Learned[0].ProbePort)
	}
	if !logs.contains("已学习手机地址 " + ip) {
		t.Fatalf("学到新地址要写日志\n%s", logs.dump())
	}

	// 学到之后车机会用它去连手机的 PXC 口。对面没人监听，所以必然连接失败——
	// 但失败信息里必须出现学到的地址，这就是「用它发起回连」的证据。
	deadline := time.Now().Add(5 * time.Second)
	want := net.JoinHostPort(ip, strconv.Itoa(probePort+1))
	for time.Now().Before(deadline) && !logs.contains(want) {
		time.Sleep(20 * time.Millisecond)
	}
	if !logs.contains(want) {
		t.Fatalf("车机应用学到的地址回连 %s\n%s", want, logs.dump())
	}
}

// 同一台手机重复探针只累加计数，不该刷出多条历史。
func TestRepeatedProbesFromSamePhoneDoNotFlap(t *testing.T) {
	ip := phoneIP
	eng, logs, probePort := startHU(t, nil)

	for i := 0; i < 3; i++ {
		sendProbe(t, ip, ip, probePort, "Android")
	}
	state := waitForLearned(t, eng, ip, logs)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state = eng.PhoneAddr()
		if len(state.Learned) > 0 && state.Learned[0].Count >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(state.Learned) != 1 {
		t.Fatalf("同一地址重复探针不该新增历史条目: %+v", state.Learned)
	}
	if state.Learned[0].Count < 3 {
		t.Fatalf("重复探针应累加计数，实际 %d", state.Learned[0].Count)
	}
	if state.Learned[0].FirstAt > state.Learned[0].LastAt {
		t.Fatalf("首见时间不该晚于最近时间: %+v", state.Learned[0])
	}
}

// 两个不同来源同时探：生效地址取最近一次，历史两条都留着供 UI 展示。
//
// 两个来源用 ::1 与 127.0.0.1 —— 一台机器上造不出属于别人的源地址，而这两个都是
// 合法的回环对端，地址串不同，足以验证「历史按来源分条、生效取最近」。
func TestMultipleProbeSourcesKeepHistoryAndUseLatest(t *testing.T) {
	eng, logs, probePort := startHU(t, func(cfg *session.Config) {
		// 双栈监听，IPv6 那一路才连得进来。
		cfg.ProbeBindHost = "::"
	})

	sendProbe(t, "::1", "::1", probePort, "Android")
	waitForLearned(t, eng, "::1", logs)

	sendProbe(t, "127.0.0.1", "127.0.0.1", probePort, "iOS")

	deadline := time.Now().Add(5 * time.Second)
	var state session.PhoneAddrState
	for time.Now().Before(deadline) {
		state = eng.PhoneAddr()
		if state.Effective == "127.0.0.1" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state.Effective != "127.0.0.1" {
		t.Fatalf("生效地址应是最近一次探针的来源，实际 %+v\n%s", state, logs.dump())
	}
	if len(state.Learned) != 2 {
		t.Fatalf("两个来源都该留在历史里: %+v", state.Learned)
	}
	ips := []string{state.Learned[0].IP, state.Learned[1].IP}
	if !strings.Contains(strings.Join(ips, ","), "::1") {
		t.Fatalf("历史里应仍有第一个来源 ::1: %v", ips)
	}
}

// 本机自己探到自家探针口时：ACK 照发，但绝不能把这个地址学成手机。
//
// 这就是真机联调翻车的那一幕：这台 Mac 上 VPN 隧道地址被系统列成默认路由，
// app 级网关探针于是连上本进程的探针口，车机把源地址（本机 IP）当成手机学下来，
// 之后自己连自己，真 iPhone 再怎么探都等不到回连。
func TestProbeFromOwnAddressIsAckedButNotLearned(t *testing.T) {
	ip := localIPv4(t)
	eng, logs, probePort := startHU(t, nil)

	// sendProbe 自己会校验收到的是 0x70000011 —— 拒绝学习不改变探针语义。
	sendProbe(t, ip, ip, probePort, "iOS")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !logs.contains("是本机网卡") {
		time.Sleep(20 * time.Millisecond)
	}
	if !logs.contains("是本机网卡") {
		t.Fatalf("要有一条说得清原因的告警\n%s", logs.dump())
	}
	state := eng.PhoneAddr()
	if state.Source == session.AddrLearned || len(state.Learned) != 0 {
		t.Fatalf("本机自己的地址不该进学习记录: %+v", state)
	}
	if logs.contains("已学习手机地址 " + ip) {
		t.Fatalf("不该出现学习日志\n%s", logs.dump())
	}
	// 车机应该还在等真手机，而不是跑去连自己。
	if logs.contains(net.JoinHostPort(ip, strconv.Itoa(probePort+1))) {
		t.Fatalf("不该用本机地址发起回连\n%s", logs.dump())
	}

	// 学习通道没被这次拒绝弄坏：真手机（这里用回环代表另一个对端）随后探进来仍能学到。
	sendProbe(t, phoneIP, phoneIP, probePort, "iOS")
	waitForLearned(t, eng, phoneIP, logs)
}

// 手填优先策略下，学到的地址只进历史、不抢生效值。
func TestManualFirstPolicyKeepsManualEffectiveAfterLearning(t *testing.T) {
	ip := phoneIP
	eng, logs, probePort := startHU(t, func(cfg *session.Config) {
		cfg.PhoneAddrPolicy = session.PolicyManualFirst
		cfg.PhoneHost = "10.255.255.1"
	})

	sendProbe(t, ip, ip, probePort, "Android")

	deadline := time.Now().Add(5 * time.Second)
	var state session.PhoneAddrState
	for time.Now().Before(deadline) {
		state = eng.PhoneAddr()
		if len(state.Learned) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(state.Learned) == 0 {
		t.Fatalf("应记下学到的地址\n%s", logs.dump())
	}
	if state.Effective != "10.255.255.1" || state.Source != session.AddrManual {
		t.Fatalf("手填优先策略下生效值不该被学到的地址顶掉: %+v", state)
	}
	if !strings.Contains(state.Note, ip) {
		t.Fatalf("说明里应交代忽略了探到的地址: %q", state.Note)
	}
}

// 学到的地址要跨会话保留：停止再启动不必让手机重新探一次。
func TestLearnedPhoneSurvivesSessionRestart(t *testing.T) {
	ip := phoneIP
	eng, logs, probePort := startHU(t, nil)

	sendProbe(t, ip, ip, probePort, "iOS")
	waitForLearned(t, eng, ip, logs)

	if err := eng.Stop(); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	// 会话已停，PhoneAddr 走的是引擎侧的记忆而不是角色。
	state := eng.PhoneAddr()
	if state.Effective != ip || state.Source != session.AddrLearned {
		t.Fatalf("停止后仍应记得学到的地址: %+v", state)
	}

	if err := eng.Start(); err != nil {
		t.Fatalf("重启失败: %v", err)
	}
	// 等新会话真的走到「决定连哪台手机」这一步，而不是只等引擎侧的记忆。
	reused := fmt.Sprintf("本次会话回连手机 %s", ip)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !logs.contains(reused) {
		time.Sleep(20 * time.Millisecond)
	}
	if !logs.contains(reused) {
		t.Fatalf("重启后应直接用学到的地址开会话，而不是再等一次探针\n%s", logs.dump())
	}
	if got := eng.PhoneAddr(); got.Effective != ip || got.Source != session.AddrLearned {
		t.Fatalf("重启后应直接沿用学到的地址: %+v\n%s", got, logs.dump())
	}
}

func TestForgetPhonesClearsLearnedState(t *testing.T) {
	ip := phoneIP
	eng, logs, probePort := startHU(t, nil)

	sendProbe(t, ip, ip, probePort, "iOS")
	waitForLearned(t, eng, ip, logs)

	state := eng.ForgetPhones()
	if len(state.Learned) != 0 {
		t.Fatalf("清空后历史应为空: %+v", state.Learned)
	}
	if known, ok := eng.KnownPhone(); ok {
		t.Fatalf("清空后不该还有记忆: %+v", known)
	}
	if !logs.contains("已清空学到的手机地址") {
		t.Fatalf("清空要写日志\n%s", logs.dump())
	}
}

// 不认识的 phoneType 会被回 status=false，那种连接不能当成可回连的手机。
func TestRejectedProbeDoesNotLearnAddress(t *testing.T) {
	ip := phoneIP
	eng, logs, probePort := startHU(t, nil)

	// 直接发一个车端不认识的 phoneType，握手会被拒。
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: 3 * time.Second}
	conn, err := dialer.Dial("tcp", net.JoinHostPort(ip, strconv.Itoa(probePort)))
	if err != nil {
		t.Fatalf("拨号失败: %v", err)
	}
	frame, _ := protocol.NewPXCJSON(protocol.CmdProbe, 0, protocol.ProbeRequest{
		PhoneType:   "Symbian",
		PackageName: "com.nope",
	})
	_, _ = conn.Write(frame.Encode())
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	_, _ = conn.Read(buf)
	_ = conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if logs.contains("不被车端识别") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !logs.contains("不被车端识别") {
		t.Fatalf("应记录拒绝原因\n%s", logs.dump())
	}
	if state := eng.PhoneAddr(); state.Source == session.AddrLearned {
		t.Fatalf("被拒的探针不该学到地址: %+v", state)
	}
}
