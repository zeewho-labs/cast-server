package discovery

import (
	"net/netip"
	"strings"
	"testing"
)

// Clash 的 TUN 卡在 macOS 上就叫 utun*，必须能被认出来；真实局域网卡一个都不能误伤，
// 误判成隧道的后果是网段推断把真车那一侧整段丢掉。
func TestIsVirtualIface(t *testing.T) {
	cases := map[string]bool{
		"utun0":               true,
		"utun4":               true,
		"tun0":                true,
		"tap0":                true,
		"wg0":                 true,
		"ppp0":                true,
		"TAP-Windows Adapter": true,
		"en0":                 false,
		"en1":                 false,
		"eth0":                false,
		"bridge0":             false,
		"awdl0":               false,
		"lo0":                 false,
		"":                    false,
	}
	for name, want := range cases {
		if got := IsVirtualIface(name); got != want {
			t.Fatalf("IsVirtualIface(%q) = %v，期望 %v", name, got, want)
		}
	}
}

func TestResolveBindHostEmptyAndWildcard(t *testing.T) {
	locals := []LocalAddr{local("192.168.1.10", "en0", false)}

	empty, err := resolveBindHost("  ", locals)
	if err != nil {
		t.Fatalf("留空是合法的「由系统决定」: %v", err)
	}
	if empty.Pinned() || empty.Wildcard {
		t.Fatalf("留空不该解析出任何目标: %+v", empty)
	}
	if empty.Host() != "0.0.0.0" {
		t.Fatalf("留空时监听地址应回落到所有网卡，实际 %q", empty.Host())
	}

	for _, spec := range []string{"0.0.0.0", "::"} {
		target, err := resolveBindHost(spec, locals)
		if err != nil {
			t.Fatalf("%s 应被当成通配: %v", spec, err)
		}
		if !target.Wildcard || target.Pinned() {
			t.Fatalf("%s 应是通配而不是具体地址: %+v", spec, target)
		}
		if target.Host() != spec {
			t.Fatalf("通配应原样交给 net.Listen，实际 %q", target.Host())
		}
	}
}

// 填网卡名是这条功能的重点用法：Clash TUN 抢了默认路由时，用户记得住的是 en0，
// 而不是这一次 DHCP 分到的地址。
func TestResolveBindHostByIfaceNamePrefersIPv4(t *testing.T) {
	locals := []LocalAddr{
		local("fe80::1", "en0", false),
		local("2001:db8::5", "en0", false),
		local("192.168.1.10", "en0", false),
		local("198.18.0.1", "utun4", false),
	}
	target, err := resolveBindHost("en0", locals)
	if err != nil {
		t.Fatalf("按网卡名解析失败: %v", err)
	}
	if target.Addr.String() != "192.168.1.10" || target.Iface != "en0" {
		t.Fatalf("应挑出 en0 上的 IPv4，实际 %+v", target)
	}
	if target.Virtual() {
		t.Fatalf("en0 不是隧道卡: %+v", target)
	}
	if !strings.Contains(target.Describe(), "en0") {
		t.Fatalf("说明里要能看出用了哪张卡: %q", target.Describe())
	}

	// 大小写不该成为门槛。
	if upper, err := resolveBindHost("EN0", locals); err != nil || upper.Addr != target.Addr {
		t.Fatalf("网卡名匹配应忽略大小写: %+v err=%v", upper, err)
	}
}

// 绑到隧道卡上是合法但危险的选择，要能被标出来提醒用户。
func TestResolveBindHostFlagsTunnelIface(t *testing.T) {
	locals := []LocalAddr{local("198.18.0.1", "utun4", false)}
	target, err := resolveBindHost("utun4", locals)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !target.Virtual() {
		t.Fatalf("utun4 应被标成隧道卡: %+v", target)
	}
}

func TestResolveBindHostByIP(t *testing.T) {
	locals := []LocalAddr{
		local("192.168.1.10", "en0", false),
		local("127.0.0.1", "lo0", true),
	}
	target, err := resolveBindHost("192.168.1.10", locals)
	if err != nil {
		t.Fatalf("本机有这个地址，应解析成功: %v", err)
	}
	if target.Iface != "en0" {
		t.Fatalf("填 IP 时也要反查出网卡名，实际 %+v", target)
	}
	if got := target.Host(); got != "192.168.1.10" {
		t.Fatalf("Host() 应返回具体地址，实际 %q", got)
	}
	if _, err := resolveBindHost("127.0.0.1", locals); err != nil {
		t.Fatalf("回环也是本机地址（同机双进程联调要用）: %v", err)
	}
}

// 填了本机没有的地址就一定 bind 不上，错误里必须把可用地址列出来，
// 否则用户只会拿到一句 can't assign requested address。
func TestResolveBindHostRejectsForeignAddressAndUnknownIface(t *testing.T) {
	locals := []LocalAddr{local("192.168.1.10", "en0", false)}

	_, err := resolveBindHost("10.0.0.5", locals)
	if err == nil {
		t.Fatal("本机没有的地址应被拒绝")
	}
	if !strings.Contains(err.Error(), "192.168.1.10") {
		t.Fatalf("错误里要列出本机可用地址，实际 %v", err)
	}

	_, err = resolveBindHost("en9", locals)
	if err == nil {
		t.Fatal("不存在的网卡应被拒绝")
	}
	if !strings.Contains(err.Error(), "en0") {
		t.Fatalf("错误里要列出本机有哪些网卡，实际 %v", err)
	}
}

// 真实网卡表上跑一遍：本机的每个地址都该能按 IP 解析回它自己那张卡。
func TestResolveBindHostOnRealInterfaces(t *testing.T) {
	for _, addr := range LocalAddrs() {
		if !addr.Addr.Is4() {
			continue
		}
		target, err := ResolveBindHost(addr.Addr.String())
		if err != nil {
			t.Fatalf("本机地址 %s 应能解析: %v", addr.Addr, err)
		}
		if target.Iface != addr.Iface {
			t.Fatalf("%s 应落在 %s 上，实际 %s", addr.Addr, addr.Iface, target.Iface)
		}
		return
	}
	t.Skip("本机没有 IPv4，跳过")
}

// 隧道网卡上的地址不能进自动推断的候选：那是隧道自己的网段，探它只会白等超时。
func TestSubnetGuessesSkipTunnelInterfaces(t *testing.T) {
	for _, guess := range subnetGuesses() {
		if IsVirtualIface(guess.Iface) {
			t.Fatalf("隧道卡 %s 不该参与网段推断（推出来的 %s 在隧道里）", guess.Iface, guess.IP)
		}
	}
	for _, name := range TunnelIfaces() {
		if !IsVirtualIface(name) {
			t.Fatalf("TunnelIfaces 返回了非隧道卡 %s", name)
		}
	}
}

func TestInVirtualSubnet(t *testing.T) {
	prefixes := []ifacePrefix{
		{prefix: mustPrefix(t, "198.18.0.0/16"), iface: "utun4"},
		{prefix: mustPrefix(t, "100.64.0.0/10"), iface: "utun5"},
	}
	if iface, ok := inVirtualSubnet("198.18.0.1", prefixes); !ok || iface != "utun4" {
		t.Fatalf("198.18.0.1 应落在 utun4 的网段里，实际 %q/%v", iface, ok)
	}
	if _, ok := inVirtualSubnet("192.168.1.1", prefixes); ok {
		t.Fatal("局域网网关不该被当成隧道地址：那正是我们要探的车机候选")
	}
	if _, ok := inVirtualSubnet("not-an-ip", prefixes); ok {
		t.Fatal("非法地址不该命中")
	}
}

func TestIsVirtualIfaceWindowsAndTunnelAddrs(t *testing.T) {
	virtualNames := []string{
		"Meta", "Clash", "Clash Tunnel", "mihomo", "Wintun Userspace Tunnel",
		"sing-tun", "vEthernet (Default Switch)", "Hyper-V Virtual Ethernet",
		"VMware Network Adapter VMnet8", "VirtualBox Host-Only Ethernet Adapter",
		"WireGuard Tunnel", "OpenVPN TAP-Windows6", "ZeroTier One", "NordLynx",
	}
	for _, name := range virtualNames {
		if !IsVirtualIface(name) {
			t.Fatalf("IsVirtualIface(%q) = false, want true", name)
		}
	}
	physicalNames := []string{"WLAN", "Wi-Fi", "Wi-Fi 2", "Ethernet", "以太网", "en0", "en1", "eth0"}
	for _, name := range physicalNames {
		if IsVirtualIface(name) {
			t.Fatalf("IsVirtualIface(%q) = true, want false", name)
		}
	}

	tunnelIPs := []string{"198.18.0.1", "198.19.255.254", "100.64.0.9", "100.127.255.1"}
	for _, raw := range tunnelIPs {
		if !IsTunnelAddr(netip.MustParseAddr(raw)) {
			t.Fatalf("IsTunnelAddr(%s) = false, want true", raw)
		}
	}
	lanIPs := []string{"192.168.17.15", "192.168.1.10", "10.0.0.5", "172.16.1.2", "127.0.0.1"}
	for _, raw := range lanIPs {
		if IsTunnelAddr(netip.MustParseAddr(raw)) {
			t.Fatalf("IsTunnelAddr(%s) = true, want false", raw)
		}
	}
}

func TestSameSubnetSourceBypassesClashTUNAndLongestPrefixWins(t *testing.T) {
	subnets := []localSubnet{
		{addr: netip.MustParseAddr("198.18.0.1"), prefix: mustPrefix(t, "198.18.0.0/15"), iface: "Meta"},
		{addr: netip.MustParseAddr("192.168.0.10"), prefix: mustPrefix(t, "192.168.0.0/16"), iface: "Ethernet"},
		{addr: netip.MustParseAddr("192.168.17.10"), prefix: mustPrefix(t, "192.168.17.0/24"), iface: "WLAN"},
		{addr: netip.MustParseAddr("192.168.17.99"), prefix: mustPrefix(t, "192.168.17.0/24"), iface: "Clash"},
		{addr: netip.MustParseAddr("127.0.0.1"), prefix: mustPrefix(t, "127.0.0.0/8"), iface: "lo0", loopback: true},
	}

	// Longest physical prefix /24 (WLAN) wins over /16 (Ethernet) and ignores virtual Clash / Meta.
	got, ok := sameSubnetSource("192.168.17.15", subnets)
	if !ok || got.Addr.String() != "192.168.17.10" || got.Iface != "WLAN" {
		t.Fatalf("sameSubnetSource(192.168.17.15) = %+v (ok=%v), want 192.168.17.10@WLAN", got, ok)
	}
	// Loopback and tunnel targets and unmatched external IPs return false (let OS route).
	for _, target := range []string{"127.0.0.1", "198.18.0.5", "10.20.30.40", "203.0.113.20"} {
		if got, ok := sameSubnetSource(target, subnets); ok {
			t.Fatalf("sameSubnetSource(%s) should not match, got %+v", target, got)
		}
	}
}
