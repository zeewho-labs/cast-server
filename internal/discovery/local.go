package discovery

import (
	"net"
	"net/netip"
)

// LocalAddr 是本机某张网卡上的一个地址。
type LocalAddr struct {
	Addr netip.Addr
	// Iface 是该地址所在网卡名，用于日志里说清「这是我自己哪张卡」。
	Iface string
	// Loopback 表示该地址来自 loopback 网卡（lo0）。
	Loopback bool
}

// LocalAddrs 枚举本机所有网卡上的地址，loopback 网卡也在内并打上标记。
func LocalAddrs() []LocalAddr {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []LocalAddr
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		loopback := iface.Flags&net.FlagLoopback != 0
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			parsed, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			out = append(out, LocalAddr{Addr: normalizeLocal(parsed), Iface: iface.Name, Loopback: loopback})
		}
	}
	return out
}

// SelfInterface 判断 ip 是不是本机某张**非 loopback** 网卡上的地址，命中时返回网卡名。
//
// 用途是识别「自己探到了自己」：这台机器上如果有 VPN 隧道（utun*）或多张网卡，
// 系统会把隧道地址也列成默认路由，app 级网关探针于是会连上本进程自己的探针口，
// 车机模拟器再把这条入站连接的源地址当成手机学下来 —— 结果就是自己给自己投屏。
//
// **刻意不把 loopback 算作「自己」**：README §8 有一条已验证的工作流是同一台 Mac 上
// 两个进程（-role hu 与 -role phone）都用 127.0.0.1 互连，cmd/loopback 与
// internal/engine 的集成测试也依赖 127.0.0.1 能被学习。那是真的两个对端，
// 而非 loopback 网卡地址被自己探到时，两端一定是同一个进程。
func SelfInterface(ip string) (string, bool) {
	return selfInterface(ip, LocalAddrs())
}

// selfInterface 是可注入地址表的纯逻辑，便于单测构造多网卡场景。
func selfInterface(ip string, locals []LocalAddr) (string, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	addr = normalizeLocal(addr)
	for _, local := range locals {
		if local.Loopback || !local.Addr.IsValid() {
			continue
		}
		if local.Addr == addr {
			return local.Iface, true
		}
	}
	return "", false
}

// normalizeLocal 把地址折成可直接比较的形态：IPv4-mapped 还原成 IPv4，去掉 zone。
// 双栈 socket 给出的源地址是 ::ffff:a.b.c.d，网卡表里是 a.b.c.d，不归一就永远不相等。
func normalizeLocal(addr netip.Addr) netip.Addr {
	return addr.Unmap().WithZone("")
}
