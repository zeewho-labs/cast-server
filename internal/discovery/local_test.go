package discovery

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"zeeho-cast-server/internal/session"
)

func local(ip, iface string, loopback bool) LocalAddr {
	return LocalAddr{Addr: netip.MustParseAddr(ip), Iface: iface, Loopback: loopback}
}

func mustPrefix(t *testing.T, cidr string) netip.Prefix {
	t.Helper()
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", cidr, err)
	}
	return prefix
}

// 这台机器上的 VPN 隧道地址正是导致「自己探到自己」的那类地址，必须被识别出来；
// loopback 则必须放过 —— README §8 的双进程同机联调靠 127.0.0.1 互连。
func TestSelfInterfaceRejectsOwnNICButKeepsLoopback(t *testing.T) {
	locals := []LocalAddr{
		local("127.0.0.1", "lo0", true),
		local("::1", "lo0", true),
		local("192.168.1.10", "en1", false),
		local("100.64.0.9", "utun4", false),
		local("2001:db8::5", "en1", false),
	}
	cases := []struct {
		ip    string
		iface string
		self  bool
	}{
		{"100.64.0.9", "utun4", true},
		{"192.168.1.10", "en1", true},
		{"::ffff:192.168.1.10", "en1", true}, // 双栈 socket accept IPv4 时给的形态
		{"2001:db8::5", "en1", true},
		{"127.0.0.1", "", false},
		{"::1", "", false},
		{"192.168.1.20", "", false}, // 同网段的另一台设备：真手机就长这样
		{"not-an-ip", "", false},
	}
	for _, tc := range cases {
		iface, self := selfInterface(tc.ip, locals)
		if self != tc.self {
			t.Fatalf("%s：self=%v，期望 %v", tc.ip, self, tc.self)
		}
		if iface != tc.iface {
			t.Fatalf("%s：网卡名 %q，期望 %q", tc.ip, iface, tc.iface)
		}
	}
}

// 带 zone 的地址（fe80::1%en0）在两侧写法未必一致，归一后要能对上。
func TestSelfInterfaceIgnoresZone(t *testing.T) {
	locals := []LocalAddr{local("fe80::1", "en0", false)}
	if _, self := selfInterface("fe80::1%en0", locals); !self {
		t.Fatal("带 zone 的链路本地地址也应认出是本机")
	}
}

// 真实网卡表上跑一遍：loopback 永远不算「自己」，非 loopback 地址一定算。
func TestSelfInterfaceOnRealInterfaces(t *testing.T) {
	if _, self := SelfInterface("127.0.0.1"); self {
		t.Fatal("127.0.0.1 必须能被学习，否则同机双进程联调与 loopback 自测全废")
	}
	for _, addr := range LocalAddrs() {
		if addr.Loopback || !addr.Addr.IsValid() {
			continue
		}
		iface, self := SelfInterface(addr.Addr.String())
		if !self || iface != addr.Iface {
			t.Fatalf("本机地址 %s（%s）应被识别为自己，实际 self=%v iface=%q",
				addr.Addr, addr.Iface, self, iface)
		}
		return
	}
	t.Skip("本机没有非 loopback 地址，跳过")
}

// 只探到自己时，提示必须说破「这不是车机」，否则用户会照着这个 IP 去联调。
func TestHintCallsOutSelfOnlyHits(t *testing.T) {
	scan := session.GatewayScan{
		SelfHits: 2, PortFrom: 10930, PortTo: 10939,
		SSIDState: session.SSIDUnavailable,
	}
	hint := hintFor(scan)
	if !strings.Contains(hint, "本机自己") || !strings.Contains(hint, "不是发现了车机") {
		t.Fatalf("提示应说破探到的是本机自己，实际 %q", hint)
	}
}

// 一轮真实扫描里，落在本机网卡上的候选必须被标出来 —— UI 与提示都靠这个标记
// 区分「发现了车机」和「探到了自己」。
// 这里不去 bind 本机的非 loopback 地址（那会弹 macOS 防火墙授权），只验证标记本身：
// 探一个必然关闭的端口就够，Self 与 Hit 是两件独立的事。
func TestScanMarksCandidatesThatAreThisMachine(t *testing.T) {
	var host string
	for _, addr := range LocalAddrs() {
		if !addr.Loopback && addr.Addr.Is4() {
			host = addr.Addr.String()
			break
		}
	}
	if host == "" {
		t.Skip("本机没有非 loopback IPv4，跳过")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占端口失败: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	scan := Scan(context.Background(), ScanOptions{
		Candidates: CandidateOptions{Manual: []string{host, "127.0.0.1"}, ManualOnly: true},
		Probe:      ProbeOptions{PortFrom: port, PortCount: 1, Timeout: 300 * time.Millisecond},
		SkipSSID:   true,
	})
	if len(scan.Results) != 2 {
		t.Fatalf("两个候选应各出一条结果: %+v", scan.Results)
	}
	if !scan.Results[0].Self || scan.Results[0].SelfIface == "" {
		t.Fatalf("%s 是本机地址，要标出来并给出网卡名: %+v", host, scan.Results[0])
	}
	if scan.Results[1].Self {
		t.Fatalf("127.0.0.1 不该被当成「自己」：同机双进程联调靠它: %+v", scan.Results[1])
	}
}
