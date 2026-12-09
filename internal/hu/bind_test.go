package hu

import (
	"net"
	"strings"
	"testing"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/session"
)

func newBindSimulator(t *testing.T, sink *logSink, mutate func(*session.Config)) *Simulator {
	t.Helper()
	reporter := obs.New("sys")
	reporter.OnLog = sink.log
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.PhoneHost = ""
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg, Deps{Reporter: reporter})
}

// 不填绑定地址时一切照旧：监听所有网卡，源地址交给系统挑。
func TestPrepareBindsDefaultsToWildcardAndSystemSource(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, nil)
	if err := sim.prepareBinds(); err != nil {
		t.Fatalf("默认配置应能解析: %v", err)
	}
	if got := sim.probeBindTarget().Host(); got != "0.0.0.0" {
		t.Fatalf("默认应监听所有网卡，实际 %q", got)
	}
	if sim.dialBindTarget().Pinned() {
		t.Fatalf("默认不该钉死源地址: %+v", sim.dialBindTarget())
	}
	if sim.dialLocalAddr("203.0.113.20") != nil {
		t.Fatal("没指定源地址且目标不在任何本机物理网段时必须让内核自己挑")
	}
	if sim.dialLocalAddr("127.0.0.1") != nil {
		t.Fatal("回环目标不该绑定物理源地址")
	}
	if !sink.find(obs.Info, "本地绑定") {
		t.Fatalf("绑定决策必须进日志，那是排查走错网卡的第一现场\n%s", sink.dump())
	}
}

func TestDialLocalAddrAutoSelectsSameSubnetPhysicalNIC(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, nil)
	if err := sim.prepareBinds(); err != nil {
		t.Fatalf("prepareBinds: %v", err)
	}
	lanIP := firstNonVirtualLocalIPv4(t)
	local := sim.dialLocalAddr(lanIP)
	if local == nil {
		t.Fatalf("目标 %s 与本机物理网卡同网段，应自动绑定物理源地址以绕过 TUN", lanIP)
	}
	tcp, ok := local.(*net.TCPAddr)
	if !ok || tcp.IP.String() != lanIP {
		t.Fatalf("自动匹配的源地址 = %v, 期望 %s", local, lanIP)
	}
}

// 源地址填 0.0.0.0 等于没填，别让日志看起来像做了什么。
func TestPrepareBindsTreatsWildcardDialSourceAsUnset(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, func(cfg *session.Config) { cfg.DialBindHost = "0.0.0.0" })
	if err := sim.prepareBinds(); err != nil {
		t.Fatalf("应能解析: %v", err)
	}
	if sim.dialBindTarget().Pinned() || sim.dialBindTarget().Wildcard {
		t.Fatalf("0.0.0.0 作为源地址应被当成未指定: %+v", sim.dialBindTarget())
	}
}

// 这是 Clash TUN 场景的正解：把回连的源地址钉在真实局域网卡上。
func TestPrepareBindsPinsDialSourceToLocalAddress(t *testing.T) {
	sink := &logSink{}
	host := firstLocalIPv4(t)
	sim := newBindSimulator(t, sink, func(cfg *session.Config) { cfg.DialBindHost = host })
	if err := sim.prepareBinds(); err != nil {
		t.Fatalf("本机地址应能解析: %v", err)
	}
	local := sim.dialLocalAddr("192.168.1.20")
	if local == nil {
		t.Fatal("指定了源地址就该绑上去")
	}
	tcp, ok := local.(*net.TCPAddr)
	if !ok || tcp.IP.String() != host {
		t.Fatalf("源地址应是 %s，实际 %v", host, local)
	}
	// 地址族不一致时绑上去内核会直接报错，宁可不绑。
	if got := sim.dialLocalAddr("2001:db8::5"); got != nil {
		t.Fatalf("IPv4 源地址不该绑到 IPv6 目标上，实际 %v", got)
	}
	if !sink.find(obs.Info, host) {
		t.Fatalf("日志里要能看到最终用的源地址\n%s", sink.dump())
	}
}

// 填了本机没有的地址，必须在 Start 阶段就报错：拖到第一次 dial 才失败，
// 用户会以为是手机的问题。
func TestPrepareBindsRejectsAddressNotOnThisMachine(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, func(cfg *session.Config) { cfg.DialBindHost = "203.0.113.7" })
	err := sim.prepareBinds()
	if err == nil {
		t.Fatal("本机没有的源地址应被拒绝")
	}
	if !strings.Contains(err.Error(), "dialBindHost") {
		t.Fatalf("错误要指明是哪个配置项，实际 %v", err)
	}

	sink = &logSink{}
	sim = newBindSimulator(t, sink, func(cfg *session.Config) { cfg.ProbeBindHost = "en-nope" })
	if err := sim.prepareBinds(); err == nil || !strings.Contains(err.Error(), "probeBindHost") {
		t.Fatalf("不存在的监听网卡应被拒绝并指明配置项，实际 %v", err)
	}
}

// Start 必须把绑定错误直接抛出来，而不是起一半再失败。
func TestStartFailsFastOnBadBindHost(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, func(cfg *session.Config) { cfg.DialBindHost = "203.0.113.7" })
	if err := sim.Start(t.Context()); err == nil {
		sim.Stop()
		t.Fatal("绑定地址非法时 Start 应直接失败")
	}
	if state := sim.State(); state.Error == "" {
		t.Fatal("失败原因要能传给 UI")
	}
}

// 生效地址连不上时退到另一个来源：手填优先 + 手机换了地址不能把会话锁死。
func TestReachableAddrFallsBackWhenEffectiveIsUnreachable(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, func(cfg *session.Config) {
		cfg.PhoneHost = "192.168.1.99"
		cfg.PhoneAddrPolicy = session.PolicyManualFirst
	})
	state := session.ResolvePhoneAddr(session.PolicyManualFirst, "192.168.1.99",
		session.LearnedPhone{IP: "192.168.1.5"}, []session.LearnedPhone{{IP: "192.168.1.5"}})

	host, source, _ := sim.reachableAddr(state)
	if host != "192.168.1.99" || source != session.AddrManual {
		t.Fatalf("一切正常时就该用手填的那个: %q/%s", host, source)
	}

	sim.markUnreachable("192.168.1.99")
	host, source, note := sim.reachableAddr(state)
	if host != "192.168.1.5" || source != session.AddrLearned {
		t.Fatalf("手填地址连不上时应退到学到的地址: %q/%s", host, source)
	}
	if !strings.Contains(note, "192.168.1.99") {
		t.Fatalf("说明里要交代为什么换了地址: %q", note)
	}

	// 两个都连不上就只能等下一次探针。
	sim.markUnreachable("192.168.1.5")
	if host, _, _ := sim.reachableAddr(state); host != "" {
		t.Fatalf("都连不上时应回到等探针，实际 %q", host)
	}
}

// 仅手填策略没有退路，但也不能因此挑一个策略明确排除掉的地址。
func TestReachableAddrHasNoFallbackForExclusivePolicies(t *testing.T) {
	sink := &logSink{}
	sim := newBindSimulator(t, sink, nil)
	state := session.ResolvePhoneAddr(session.PolicyManualOnly, "192.168.1.99",
		session.LearnedPhone{IP: "192.168.1.5"}, []session.LearnedPhone{{IP: "192.168.1.5"}})
	sim.markUnreachable("192.168.1.99")
	if host, _, _ := sim.reachableAddr(state); host != "" {
		t.Fatalf("仅手填策略下不该退到学到的地址，实际 %q", host)
	}
}
