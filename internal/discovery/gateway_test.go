package discovery

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"zeeho-cast-server/internal/session"
)

func TestGatewayCandidatesDeduplicatesAndKeepsSourcePriority(t *testing.T) {
	candidates := GatewayCandidates(CandidateOptions{
		Manual:       []string{KnownVehicleGateway, "192.168.7.1", "192.168.7.1"},
		IncludeKnown: true,
	})
	seen := map[string]int{}
	for _, candidate := range candidates {
		seen[candidate.IP]++
	}
	for ip, count := range seen {
		if count > 1 {
			t.Fatalf("%s 出现 %d 次，候选必须去重", ip, count)
		}
	}
	// 手填的 192.168.0.1 应该保留 manual 来源，不该被后面的 known 覆盖。
	for _, candidate := range candidates {
		if candidate.IP == KnownVehicleGateway && candidate.Source != session.SourceManual {
			t.Fatalf("先入的来源应保留，实际 %s", candidate.Source)
		}
	}
	if candidates[0].IP != KnownVehicleGateway {
		t.Fatalf("手填地址应排在最前，实际 %s", candidates[0].IP)
	}
}

func TestGatewayCandidatesIncludesKnownVehicleAddress(t *testing.T) {
	with := GatewayCandidates(CandidateOptions{IncludeKnown: true})
	if !containsIP(with, KnownVehicleGateway) {
		t.Fatalf("IncludeKnown 时应包含文档里的真机地址 %s", KnownVehicleGateway)
	}
	without := GatewayCandidates(CandidateOptions{IncludeKnown: false})
	for _, candidate := range without {
		if candidate.IP == KnownVehicleGateway && candidate.Source == session.SourceKnown {
			t.Fatal("关掉 IncludeKnown 后不该再加已知值")
		}
	}
}

func TestGatewayCandidatesRejectsNonIPv4AndLoopbackWhenAsked(t *testing.T) {
	candidates := GatewayCandidates(CandidateOptions{
		Manual: []string{"::1", "fe80::1", "not-an-ip", "", "127.0.0.1"},
	})
	for _, candidate := range candidates {
		ip := net.ParseIP(candidate.IP)
		if ip == nil || ip.To4() == nil {
			t.Fatalf("非 IPv4 候选不该进来: %q", candidate.IP)
		}
	}
	if !containsIP(candidates, "127.0.0.1") {
		t.Fatal("默认应保留回环（loopback 自测要用）")
	}

	skipped := GatewayCandidates(CandidateOptions{
		Manual:       []string{"127.0.0.1"},
		SkipLoopback: true,
	})
	if containsIP(skipped, "127.0.0.1") {
		t.Fatal("SkipLoopback 时不该保留回环")
	}
}

// 本机总该能枚举出至少一个候选（默认路由或网段推断），否则自动发现根本没法工作。
func TestGatewayCandidatesFindsSomethingOnThisMachine(t *testing.T) {
	candidates := GatewayCandidates(CandidateOptions{SkipLoopback: true, IncludeKnown: false})
	if len(candidates) == 0 {
		t.Skip("当前环境没有活动网卡与默认路由，跳过")
	}
	for _, candidate := range candidates {
		switch candidate.Source {
		case session.SourceDefaultRoute, session.SourceSubnetGuess:
		default:
			t.Fatalf("未预期的来源 %s", candidate.Source)
		}
	}
	t.Logf("本机候选：%v", describe(candidates))
}

func TestSubnetGatewayGuess(t *testing.T) {
	cases := []struct {
		name string
		cidr string
		want string
		ok   bool
	}{
		// 车机做 DHCP 网关时几乎总是网段的 .1（真机日志里是 192.168.0.1）。
		{"典型 /24", "192.168.0.23/24", "192.168.0.1", true},
		{"车机热点常见段", "192.168.1.10/24", "192.168.1.1", true},
		{"非 /24 也能推", "10.20.30.44/22", "10.20.28.1", true},
		{"/30 边界内", "172.16.5.6/30", "172.16.5.5", true},
		// 本机就是 .1 时说明热点是自己开的，探自己没意义。
		{"本机即网关", "192.168.0.1/24", "", false},
		// 太大的网段推出来的 .1 没意义，只会白等超时。
		{"/8 太大", "10.1.2.3/8", "", false},
		{"/31 点对点", "10.1.2.3/31", "", false},
		{"/32 单地址", "100.64.0.9/32", "", false},
		{"链路本地", "169.254.3.4/16", "", false},
		{"回环", "127.0.0.1/8", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ip, ipNet, err := net.ParseCIDR(c.cidr)
			if err != nil {
				t.Fatalf("解析 %s 失败: %v", c.cidr, err)
			}
			// net.Interface.Addrs() 给的是「本机地址 + 网段掩码」，这里照样构造。
			got, ok := subnetGatewayGuess(&net.IPNet{IP: ip, Mask: ipNet.Mask})
			if ok != c.ok {
				t.Fatalf("%s：ok=%v，期望 %v（got=%q）", c.cidr, ok, c.ok, got)
			}
			if ok && got != c.want {
				t.Fatalf("%s → %q，期望 %q", c.cidr, got, c.want)
			}
		})
	}
}

func TestSubnetGuessesOnThisMachineAreWellFormed(t *testing.T) {
	for _, guess := range subnetGuesses() {
		ip := net.ParseIP(guess.IP)
		if ip == nil || ip.To4() == nil {
			t.Fatalf("推断出的候选不是 IPv4: %q", guess.IP)
		}
		if guess.Iface == "" {
			t.Fatalf("推断来源必须带网卡名: %+v", guess)
		}
		t.Logf("网段推断：%s@%s", guess.IP, guess.Iface)
	}
}

func TestNetFingerprintIsStableAndNonEmpty(t *testing.T) {
	first := NetFingerprint()
	if first == "" {
		t.Fatal("指纹不该为空")
	}
	if second := NetFingerprint(); second != first {
		t.Fatalf("网络没变时指纹应稳定\n first=%s\nsecond=%s", first, second)
	}
	if !strings.Contains(first, "##gw:") {
		t.Fatalf("指纹应包含网关部分: %s", first)
	}
}

func TestWatcherDoesNotFireWhenNetworkStable(t *testing.T) {
	fired := make(chan string, 4)
	watcher := NewWatcher(30*time.Millisecond, func(reason string) { fired <- reason })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	watcher.Run(ctx)
	select {
	case reason := <-fired:
		t.Fatalf("网络稳定时不该回调（避免定时打网络），实际收到 %q", reason)
	default:
	}
}

func TestNewWatcherFallsBackToDefaultInterval(t *testing.T) {
	if got := NewWatcher(0, nil).interval; got != DefaultWatchInterval {
		t.Fatalf("interval<=0 应回落到默认值，实际 %s", got)
	}
}

func TestCurrentSSIDDegradesGracefully(t *testing.T) {
	// 不断言具体 SSID：CI 与无线权限受限的机器上读不到是正常的，
	// 这里只要求它不 panic、不卡死，并且返回合法状态。
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ssid, state := CurrentSSID(ctx)
	switch state {
	case session.SSIDVehicleHotspot, session.SSIDOther:
		if ssid == "" {
			t.Fatalf("状态 %s 时 SSID 不该为空", state)
		}
	case session.SSIDUnavailable:
		if ssid != "" {
			t.Fatalf("unavailable 时 SSID 应为空，实际 %q", ssid)
		}
	default:
		t.Fatalf("未预期的 SSID 状态 %q", state)
	}
	t.Logf("本机 SSID 判定：state=%s ssid=%q", state, ssid)
}

func TestCandidateSourceLabels(t *testing.T) {
	cases := map[session.CandidateSource]string{
		session.SourceDefaultRoute: "默认路由",
		session.SourceSubnetGuess:  "网段推断",
		session.SourceKnown:        "已知值",
		session.SourceManual:       "手动填写",
	}
	for source, want := range cases {
		if got := source.Label(); got != want {
			t.Fatalf("%s 的标签是 %q，期望 %q", source, got, want)
		}
	}
	if got := session.CandidateSource("weird").Label(); got != "weird" {
		t.Fatalf("未知来源应原样返回，实际 %q", got)
	}
}

func containsIP(candidates []session.ProbeCandidate, ip string) bool {
	for _, candidate := range candidates {
		if candidate.IP == ip {
			return true
		}
	}
	return false
}

func describe(candidates []session.ProbeCandidate) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		entry := candidate.IP + "(" + string(candidate.Source) + ")"
		if candidate.Iface != "" {
			entry += "@" + candidate.Iface
		}
		out = append(out, entry)
	}
	return out
}
