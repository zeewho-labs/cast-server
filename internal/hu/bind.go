package hu

import (
	"fmt"
	"net"
	"net/netip"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/session"
)

// prepareBinds 把两个手动开关解析成确定的地址：探针监听地址、回连手机的本地源地址。
//
// 为什么要能手动钉死：Clash 这类 TUN 模式代理会插一张 utun 卡并把默认路由指过去。
// 回连手机时内核照着路由表挑源地址，挑到隧道那一侧的包就有去无回；监听侧的 0.0.0.0
// 虽然也覆盖局域网卡，但排查时看不出到底是哪张卡在收。解析失败必须在 Start 里就报
// 出来 —— 拖到第一次 dial 才失败，等于把配置错误伪装成「手机连不上」。
func (s *Simulator) prepareBinds() error {
	probe, err := discovery.ResolveBindHost(s.cfg.ProbeBindHost)
	if err != nil {
		return fmt.Errorf("探针监听地址 probeBindHost=%q 无法解析: %w", s.cfg.ProbeBindHost, err)
	}
	dial, err := discovery.ResolveBindHost(s.cfg.DialBindHost)
	if err != nil {
		return fmt.Errorf("回连源地址 dialBindHost=%q 无法解析: %w", s.cfg.DialBindHost, err)
	}
	if dial.Wildcard {
		// 源地址填 0.0.0.0 就是「不指定」。留着它会让日志看起来像做了什么，其实没有。
		dial = discovery.BindTarget{}
	}
	s.mu.Lock()
	s.probeBind, s.dialBind = probe, dial
	s.mu.Unlock()
	s.logBinds(probe, dial)
	return nil
}

// logBinds 把最终生效的绑定决策写进日志：这是排查「包走错网卡」时的第一现场。
func (s *Simulator) logBinds(probe, dial discovery.BindTarget) {
	s.reporter.Logf(obs.Info, obs.TagSys, "本地绑定：探针监听 %s；回连手机源地址 %s",
		probe.Describe(), dial.Describe())
	for _, item := range []struct {
		target discovery.BindTarget
		what   string
	}{{probe, "探针监听"}, {dial, "回连源"}} {
		if item.target.Virtual() {
			s.reporter.Logf(obs.Warn, obs.TagSys,
				"%s地址 %s 在隧道网卡 %s 上（Clash/VPN 的 TUN 会插这种卡）：手机在局域网里，"+
					"绑到隧道上收不到也发不出，确认这是你要的",
				item.what, item.target.Addr, item.target.Iface)
		}
	}
	tunnels := discovery.TunnelIfaces()
	if len(tunnels) == 0 {
		return
	}
	if dial.Pinned() {
		s.reporter.Logf(obs.Debug, obs.TagSys, "本机存在隧道网卡 %v，但回连源地址已钉死，不受它们的默认路由影响", tunnels)
		return
	}
	s.reporter.Logf(obs.Warn, obs.TagSys,
		"本机存在隧道网卡 %v：Clash/VPN 的 TUN 模式会抢默认路由，回连手机时系统可能挑出隧道里的源地址。"+
			"回连一直超时的话，用 %s=en0（或局域网 IP）把源地址钉在真实网卡上",
		tunnels, session.EnvDialBind)
}

// probeBindTarget 返回探针监听地址的解析结果。
func (s *Simulator) probeBindTarget() discovery.BindTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.probeBind
}

// dialBindTarget 返回回连源地址的解析结果。
func (s *Simulator) dialBindTarget() discovery.BindTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dialBind
}

// dialLocalAddr 返回本次 dial 要绑的本地源地址；nil 表示交给系统挑。
//
// 优先级：
//  1. 显式配置的 dialBindHost（用户选定网卡/IP）；
//  2. 自动同网段物理网卡匹配（discovery.SameSubnetSource）：绕开 Clash/Mihomo TUN 抢默认路由；
//  3. 其余（如 127.0.0.1 或跨网段路由）返回 nil 交给操作系统。
//
// 地址族必须与目标一致：给 IPv6 目标绑一个 IPv4 源地址，内核直接回错误，比不绑更糟。
func (s *Simulator) dialLocalAddr(host string) net.Addr {
	bind := s.dialBindTarget()
	if bind.Pinned() {
		if target, err := netip.ParseAddr(host); err == nil && target.Is4() != bind.Addr.Is4() {
			s.reporter.Logf(obs.Warn, obs.TagSys,
				"回连源地址 %s 与目标 %s 不是同一个地址族，本次不绑源地址", bind.Addr, host)
			return nil
		}
		return &net.TCPAddr{IP: bind.Addr.AsSlice()}
	}
	if auto, ok := discovery.SameSubnetSource(host); ok {
		s.reporter.Logf(obs.Info, obs.TagSys,
			"自动匹配同网段物理网卡 %s（%s）回连 %s（绕过虚拟/TUN 隧道）", auto.Iface, auto.Addr, host)
		return &net.TCPAddr{IP: auto.Addr.AsSlice()}
	}
	return nil
}
