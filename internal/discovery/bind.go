package discovery

import (
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
)

// virtualIfacePrefixes 是 TUN/VPN 一类虚拟网卡的名字前缀。
//
// Clash / Surge 的 TUN 模式在 macOS 上插的是 utun*，与系统 VPN、Tailscale 共用同一个
// 命名空间；Linux / Windows 上则是 tun*/tap*/wg*/ppp* 或 Clash/Meta/Mihomo/Wintun。
// 这些卡有两个共同点：网段是隧道自己编的（常见 198.18/15、100.64/10），而且经常被系统
// 列成默认路由。于是「按网卡推断车机网段」会推出隧道里的 .1，「按默认路由找网关」会找到
// 隧道网关 —— 两条自动发现路径一起被带偏，最坏还会连上本进程自己的探针口。
var virtualIfacePrefixes = []string{"utun", "tun", "tap", "ppp", "ipsec", "wg", "zt", "tailscale"}

// virtualIfaceSubstrings 匹配 Windows/Linux 上常见 VPN / TUN / 虚拟交换机网卡关键字。
var virtualIfaceSubstrings = []string{
	"clash", "mihomo", "wintun", "sing-tun", "sing-box", "singbox",
	"vethernet", "hyper-v", "vmware", "virtualbox",
	"wireguard", "openvpn", "zerotier", "nordlynx", "radmin", "hamachi",
}

// tunnelAddrPrefixes 是 TUN/代理/VPN 常用的保留网段（Clash fake-ip 198.18.0.0/15、CGNAT 100.64.0.0/10）。
var tunnelAddrPrefixes = []netip.Prefix{
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("100.64.0.0/10"),
}

// IsTunnelAddr 判断地址是否落在 Clash/VPN 常见隧道保留网段（198.18.0.0/15 或 100.64.0.0/10）。
func IsTunnelAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = normalizeLocal(addr)
	if !addr.Is4() {
		return false
	}
	for _, p := range tunnelAddrPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// IsVirtualIface 判断网卡名是不是 TUN/VPN/虚拟交换机一类的虚拟卡。
func IsVirtualIface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, prefix := range virtualIfacePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	if lower == "meta" || strings.HasPrefix(lower, "meta ") ||
		strings.HasPrefix(lower, "meta-") || strings.HasPrefix(lower, "meta_") {
		return true
	}
	for _, sub := range virtualIfaceSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// TunnelIfaces 返回本机上**带地址**的虚拟隧道网卡名（去重后按名字排序）。
//
// 只报带地址的：macOS 上 utun0..utun3 常年存在但没有 IPv4，把它们也算进来会让
// 「你本机开着隧道」这句提示变成永远为真的噪音。
func TunnelIfaces() []string {
	seen := map[string]bool{}
	var out []string
	for _, local := range LocalAddrs() {
		if !IsVirtualIface(local.Iface) || seen[local.Iface] {
			continue
		}
		seen[local.Iface] = true
		out = append(out, local.Iface)
	}
	sort.Strings(out)
	return out
}

// ifacePrefix 是某张网卡上的一个网段。
type ifacePrefix struct {
	prefix netip.Prefix
	iface  string
}

// virtualPrefixes 枚举全部虚拟隧道网卡上的网段，用来判定「这个地址其实在隧道里」。
func virtualPrefixes() []ifacePrefix {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []ifacePrefix
	for _, iface := range interfaces {
		if !IsVirtualIface(iface.Name) {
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
			parsed, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			parsed = normalizeLocal(parsed)
			ones, _ := ipNet.Mask.Size()
			if ones <= 0 || ones > parsed.BitLen() {
				continue
			}
			prefix := netip.PrefixFrom(parsed, ones).Masked()
			if prefix.IsValid() {
				out = append(out, ifacePrefix{prefix: prefix, iface: iface.Name})
			}
		}
	}
	return out
}

// inVirtualSubnet 判断地址是否落在某条隧道网段里，命中时返回网卡名。
func inVirtualSubnet(ip string, prefixes []ifacePrefix) (string, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	addr = normalizeLocal(addr)
	for _, item := range prefixes {
		if item.prefix.Contains(addr) {
			return item.iface, true
		}
	}
	return "", false
}

// BindTarget 是一个解析好的本地绑定目标。
type BindTarget struct {
	// Spec 是用户填的原始值，日志里原样回显，好让人确认自己填的东西被怎么理解了。
	Spec string
	// Addr 是最终要 bind 的地址；通配或未指定时无效。
	Addr netip.Addr
	// Iface 是该地址所在网卡名；直接填 IP 时也会反查出来。
	Iface string
	// Wildcard 表示用户明确要「所有网卡」（0.0.0.0 / ::）。
	Wildcard bool
}

// Pinned 表示解析出了一个具体地址，可以直接拿去 bind。
func (t BindTarget) Pinned() bool { return t.Addr.IsValid() }

// Virtual 表示钉住的那张卡是 TUN/VPN 虚拟卡（按网卡名或隧道保留网段判定）—— 绑上去等于把包送进隧道。
func (t BindTarget) Virtual() bool {
	return t.Pinned() && (IsVirtualIface(t.Iface) || IsTunnelAddr(t.Addr))
}

// Host 返回可以直接交给 net.Listen 的主机部分。
func (t BindTarget) Host() string {
	switch {
	case t.Pinned():
		return t.Addr.String()
	case t.Spec != "":
		return t.Spec
	default:
		return "0.0.0.0"
	}
}

// Describe 返回一句能直接进日志的说明。
func (t BindTarget) Describe() string {
	switch {
	case t.Pinned() && t.Iface != "":
		return fmt.Sprintf("%s（网卡 %s，来自 %q）", t.Addr, t.Iface, t.Spec)
	case t.Pinned():
		return fmt.Sprintf("%s（来自 %q）", t.Addr, t.Spec)
	case t.Wildcard:
		return t.Spec + "（所有网卡）"
	default:
		return "未指定（由系统路由表决定）"
	}
}

// ResolveBindHost 把「本地绑定地址」这类配置项解析成确定的地址。
//
// 接受三种写法，都是为了同一件事：在 Clash TUN 这种「默认路由被隧道抢走」的环境里，
// 把监听与回连钉死在真正的局域网卡上，而不是交给系统去挑。
//   - 空串：不指定，由系统路由表决定（默认行为）；
//   - 0.0.0.0 / ::：明确要所有网卡；
//   - 具体 IP 或网卡名（en0）：钉死到那张卡上。填网卡名比背 IP 省事，
//     换了网段（车机热点重新发 DHCP）也不用改配置。
func ResolveBindHost(spec string) (BindTarget, error) {
	return resolveBindHost(spec, LocalAddrs())
}

// resolveBindHost 是可注入地址表的纯逻辑，便于单测构造多网卡场景。
func resolveBindHost(spec string, locals []LocalAddr) (BindTarget, error) {
	spec = strings.TrimSpace(spec)
	target := BindTarget{Spec: spec}
	if spec == "" {
		return target, nil
	}
	if addr, err := netip.ParseAddr(spec); err == nil {
		addr = normalizeLocal(addr)
		if addr.IsUnspecified() {
			target.Wildcard = true
			return target, nil
		}
		for _, local := range locals {
			if local.Addr == addr {
				target.Addr, target.Iface = addr, local.Iface
				return target, nil
			}
		}
		return BindTarget{}, fmt.Errorf("本机没有 %s 这个地址，bind 上去一定失败；本机可用地址：%s",
			spec, strings.Join(describeLocals(locals), " "))
	}
	// 不是 IP 就当网卡名。同一张卡上可能既有 IPv4 又有 IPv6，优先挑非链路本地的 IPv4：
	// 探针握手与三个业务口都只在 IPv4 上验证过。
	var fallback *LocalAddr
	for i := range locals {
		if !strings.EqualFold(locals[i].Iface, spec) || !locals[i].Addr.IsValid() {
			continue
		}
		if locals[i].Addr.Is4() && !locals[i].Addr.IsLinkLocalUnicast() {
			target.Addr, target.Iface = locals[i].Addr, locals[i].Iface
			return target, nil
		}
		if fallback == nil {
			fallback = &locals[i]
		}
	}
	if fallback != nil {
		target.Addr, target.Iface = fallback.Addr, fallback.Iface
		return target, nil
	}
	return BindTarget{}, fmt.Errorf("%q 既不是合法 IP，本机也没有这张网卡（或它没有地址）；本机网卡：%s",
		spec, strings.Join(ifaceNames(locals), " "))
}

func describeLocals(locals []LocalAddr) []string {
	out := make([]string, 0, len(locals))
	for _, local := range locals {
		if local.Addr.IsValid() {
			out = append(out, local.Addr.String()+"@"+local.Iface)
		}
	}
	return out
}

func ifaceNames(locals []LocalAddr) []string {
	seen := map[string]bool{}
	var out []string
	for _, local := range locals {
		if local.Iface == "" || seen[local.Iface] {
			continue
		}
		seen[local.Iface] = true
		out = append(out, local.Iface)
	}
	sort.Strings(out)
	return out
}

type localSubnet struct {
	addr     netip.Addr
	prefix   netip.Prefix
	iface    string
	loopback bool
}

func enumerateLocalSubnets() []localSubnet {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []localSubnet
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		loopback := iface.Flags&net.FlagLoopback != 0
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			parsed, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			parsed = normalizeLocal(parsed)
			if !parsed.Is4() || parsed.IsLinkLocalUnicast() {
				continue
			}
			ones, bits := ipNet.Mask.Size()
			if ones <= 0 || ones > bits {
				continue
			}
			prefix := netip.PrefixFrom(parsed, ones).Masked()
			if !prefix.IsValid() {
				continue
			}
			out = append(out, localSubnet{
				addr:     parsed,
				prefix:   prefix,
				iface:    iface.Name,
				loopback: loopback,
			})
		}
	}
	return out
}

// SameSubnetSource 查找本机处于 targetIP 同一二层网段的非虚拟物理网卡 IPv4（最长前缀匹配）。
//
// 当用户未显式钉死 DialBindHost、且本机跑着 Clash/Mihomo TUN（默认路由被 198.18.0.1 抢占）
// 时，用它自动把 Dialer.LocalAddr 绑到目标手机所在的物理局域网卡，绕开隧道劫持。
func SameSubnetSource(targetIP string) (BindTarget, bool) {
	return sameSubnetSource(targetIP, enumerateLocalSubnets())
}

func sameSubnetSource(targetIP string, subnets []localSubnet) (BindTarget, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(targetIP))
	if err != nil {
		return BindTarget{}, false
	}
	addr = normalizeLocal(addr)
	if !addr.Is4() || addr.IsLoopback() || addr.IsUnspecified() || addr.IsLinkLocalUnicast() || IsTunnelAddr(addr) {
		return BindTarget{}, false
	}
	var (
		found    bool
		best     localSubnet
		bestBits int
	)
	for _, s := range subnets {
		if s.loopback || !s.addr.Is4() || IsVirtualIface(s.iface) || IsTunnelAddr(s.addr) {
			continue
		}
		if !s.prefix.Contains(addr) {
			continue
		}
		bits := s.prefix.Bits()
		if !found || bits > bestBits || (bits == bestBits && s.iface < best.iface) {
			found = true
			best = s
			bestBits = bits
		}
	}
	if !found {
		return BindTarget{}, false
	}
	return BindTarget{
		Spec:  "auto:" + best.iface,
		Addr:  best.addr,
		Iface: best.iface,
	}, true
}
