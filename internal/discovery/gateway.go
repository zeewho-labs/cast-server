package discovery

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/jackpal/gateway"

	"zeeho-cast-server/internal/session"
)

// KnownVehicleGateway 是文档里出现过的真机地址
// （docs/projection-protocol.md §7.4 的真机日志：车机 192.168.0.1）。
// 作为兜底候选，覆盖默认路由拿不到、网段推断也不命中的情况。
const KnownVehicleGateway = "192.168.0.1"

// CandidateOptions 控制候选枚举。
type CandidateOptions struct {
	// Manual 是配置里手填的地址，优先级最高。
	Manual []string
	// IncludeKnown 控制是否加入 KnownVehicleGateway。
	IncludeKnown bool
	// SkipLoopback 为真时丢掉回环地址（真机联调用；loopback 自测需要保留）。
	SkipLoopback bool
	// ManualOnly 为真时只探 Manual 里的地址，不做默认路由与网段推断。
	ManualOnly bool
}

// GatewayCandidates 枚举所有值得探的车机候选地址。
//
// 三个来源合并去重：
//  1. 系统默认路由（可能有多条：同时插网线又连车机 Wi-Fi 时默认路由未必指向车机）；
//  2. 每张活动网卡所在网段的 .1（车机做 DHCP 网关时几乎总是这个）；
//  3. 文档里的真机已知值。
//
// 自动推断出来的候选会过掉隧道网段：Clash TUN / VPN 起来之后默认路由指向 utun，
// 「默认网关」与「本网段 .1」算出来的都是隧道内部地址，探它们只是白等超时。手填的
// 候选不过滤 —— 那是用户点名要探的，我们没有比他更清楚。
//
// 返回的顺序即探测顺序，来源优先级高的在前。
func GatewayCandidates(opts CandidateOptions) []session.ProbeCandidate {
	var out []session.ProbeCandidate
	seen := map[string]bool{}

	add := func(ip string, source session.CandidateSource, iface string) {
		ip = strings.TrimSpace(ip)
		if ip == "" || seen[ip] {
			return
		}
		parsed := net.ParseIP(ip)
		if parsed == nil || parsed.To4() == nil {
			// 探针握手只在 IPv4 上验证过，IPv6 候选直接跳过而不是猜。
			return
		}
		if opts.SkipLoopback && parsed.IsLoopback() {
			return
		}
		seen[ip] = true
		out = append(out, session.ProbeCandidate{IP: ip, Source: source, Iface: iface})
	}

	for _, ip := range opts.Manual {
		add(ip, session.SourceManual, "")
	}
	if opts.ManualOnly {
		return out
	}
	tunnels := virtualPrefixes()
	for _, ip := range defaultRouteGateways() {
		if _, virtual := inVirtualSubnet(ip.String(), tunnels); virtual {
			continue
		}
		add(ip.String(), session.SourceDefaultRoute, "")
	}
	for _, guess := range subnetGuesses() {
		add(guess.IP, session.SourceSubnetGuess, guess.Iface)
	}
	if opts.IncludeKnown {
		add(KnownVehicleGateway, session.SourceKnown, "")
	}
	return out
}

// defaultRouteGateways 读系统路由表里的默认网关。
//
// Go 标准库没有这个能力。这里用纯 Go 的 jackpal/gateway：darwin 解析
// `route -n get default` 的输出、windows 走 GetIpForwardTable、linux 读
// /proc/net/route，全都不需要 CGO，符合本项目「无 CGO」的约束。
func defaultRouteGateways() []net.IP {
	if ips, err := gateway.DiscoverGateways(); err == nil && len(ips) > 0 {
		return ips
	}
	// DiscoverGateways 在部分平台/网络下会失败，退回单网关接口再试一次。
	if ip, err := gateway.DiscoverGateway(); err == nil && ip != nil {
		return []net.IP{ip}
	}
	return nil
}

type subnetGuess struct {
	IP    string
	Iface string
}

// subnetGuesses 对每张活动**物理**网卡算出「本网段的 .1」。
//
// 跳过隧道卡：Clash TUN 给自己发的是 198.18.0.1/16 之类的地址，推出来的 .1 就是隧道
// 自己那一端，探它必然超时；而真车永远在物理网卡（Wi-Fi / 以太网）那一侧。
func subnetGuesses() []subnetGuess {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	sort.Slice(interfaces, func(i, j int) bool { return interfaces[i].Index < interfaces[j].Index })

	var out []subnetGuess
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if IsVirtualIface(iface.Name) {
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
			if guess, ok := subnetGatewayGuess(ipNet); ok {
				out = append(out, subnetGuess{IP: guess, Iface: iface.Name})
			}
		}
	}
	return out
}

// subnetGatewayGuess 把「本机某个 IPv4 地址 + 掩码」推成同网段的 .1。
//
// 只处理 /16../30：更大的网段（某些 VPN 给 /8）算出来的 .1 没有意义，
// 探它只是白等一个超时；/31、/32 是点对点或单地址，也没有 .1 的概念。
func subnetGatewayGuess(ipNet *net.IPNet) (string, bool) {
	ip := ipNet.IP.To4()
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return "", false
	}
	ones, bits := ipNet.Mask.Size()
	if bits != 32 || ones < 16 || ones > 30 {
		return "", false
	}
	base := ip.Mask(ipNet.Mask)
	if base == nil {
		return "", false
	}
	candidate := make(net.IP, len(base))
	copy(candidate, base)
	candidate[3] |= 1
	if candidate.Equal(ip) {
		// 本机自己就是 .1（我们在开热点），探自己没意义。
		return "", false
	}
	return candidate.String(), true
}

// NetFingerprint 生成「网卡地址 + 默认网关」的指纹，用于低频轮询检测网络变化。
// 只有指纹变了才值得重新发探针，避免定时打网络。
func NetFingerprint() string {
	var parts []string
	if interfaces, err := net.Interfaces(); err == nil {
		for _, iface := range interfaces {
			if iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			up := "down"
			if iface.Flags&net.FlagUp != 0 {
				up = "up"
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			var list []string
			for _, addr := range addrs {
				if ipNet, ok := addr.(*net.IPNet); ok {
					if ipNet.IP.To4() != nil {
						list = append(list, ipNet.String())
					}
				}
			}
			sort.Strings(list)
			parts = append(parts, fmt.Sprintf("%s/%s/%s", iface.Name, up, strings.Join(list, ",")))
		}
	}
	var gateways []string
	for _, ip := range defaultRouteGateways() {
		gateways = append(gateways, ip.String())
	}
	sort.Strings(gateways)
	sort.Strings(parts)
	return strings.Join(parts, "|") + "##gw:" + strings.Join(gateways, ",")
}
