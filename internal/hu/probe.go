package hu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// errSelfProbe 表示这条探针来自本机自己，已经回过 ACK 但不能当成手机学习。
// 单独一个哨兵是为了让 accept 循环别再叠一条泛化的「探针会话失败」告警 ——
// 具体原因在 learnFromProbe 里已经解释清楚了。
var errSelfProbe = errors.New("探针来自本机自己")

// listenProbe 绑定探针口；失败时 +1 重试，最多 protocol.ProbeBindRetries 次
// （docs/01easyconn_cast/03-线协议速查.md §1「车 bind 10930 失败会 +1，最多 10 次」）。
func (s *Simulator) listenProbe() (net.Listener, int, error) {
	// bind 到 prepareBinds 解析出来的地址而不是配置原文：配置里允许写网卡名（en0），
	// 那个字符串直接交给 net.Listen 是拼不出监听地址的。
	host := s.probeBindTarget().Host()
	var lastErr error
	for i := 0; i < protocol.ProbeBindRetries; i++ {
		port := s.cfg.ProbePort + i
		if port > 65535 {
			break
		}
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		listener, err := net.Listen("tcp", addr)
		if err == nil {
			if i > 0 {
				s.reporter.Logf(obs.Warn, obs.TagProbe, "探针口 %d 被占用，已顺延到 %d", s.cfg.ProbePort, port)
			}
			return listener, port, nil
		}
		lastErr = err
		s.reporter.Logf(obs.Debug, obs.TagProbe, "bind %s 失败: %v", addr, err)
	}
	return nil, 0, fmt.Errorf("探针口 %d 起连续 %d 个端口都无法监听（Windows 上注意防火墙/占用）: %w",
		s.cfg.ProbePort, protocol.ProbeBindRetries, lastErr)
}

// acceptProbes 是整个角色里唯一 Accept 探针口的地方。
//
// 会话侧要等地址时不自己 Accept，而是等 learnFromProbe 发来的信号（见 awaitLearn）：
// 两个协程同时 Accept 同一个 listener 会互相截胡，等地址的那个可能永远等不到
// 自己要的那次探针。
func (s *Simulator) acceptProbes(ctx context.Context, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				s.reporter.Logf(obs.Warn, obs.TagProbe, "探针口 accept 失败: %v", err)
			}
			return
		}
		if _, err := s.handleProbe(conn); err != nil && !errors.Is(err, errSelfProbe) {
			s.reporter.Logf(obs.Warn, obs.TagProbe, "探针会话失败: %v", err)
		}
	}
}

// handleProbe 处理一次探针：校验 phoneType，回 ACK，记住来源地址，然后**主动关闭连接**。
// 03 速查 §2 明确「ACK 后车关 fd」，手机侧也是按一次性连接实现的。
func (s *Simulator) handleProbe(conn net.Conn) (session.LearnedPhone, error) {
	defer conn.Close()
	s.reporter.Logf(obs.Info, obs.TagProbe, "探针连接来自 %s", conn.RemoteAddr())

	deadline := time.Now().Add(time.Duration(s.cfg.PXCTimeoutMs) * time.Millisecond)
	_ = conn.SetDeadline(deadline)

	framer := protocol.NewPXCFramer(64 << 10)
	buf := make([]byte, 4096)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			for {
				frame, ok, ferr := framer.Next()
				if ferr != nil {
					return session.LearnedPhone{}, ferr
				}
				if !ok {
					break
				}
				s.reporter.Framef(obs.Info, obs.TagProbe, obs.DirRx, frame.Payload, "← %s %dB %s",
					protocol.PXCCommandName(frame.Command), len(frame.Payload), prettyJSON(frame.Payload))
				if frame.Command != protocol.CmdProbe {
					s.reporter.Logf(obs.Warn, obs.TagProbe, "探针口收到非探针帧 %s，忽略",
						protocol.PXCCommandName(frame.Command))
					continue
				}
				return s.replyProbe(conn, frame)
			}
		}
		if err != nil {
			return session.LearnedPhone{}, fmt.Errorf("读探针帧失败: %w", err)
		}
	}
}

// replyProbe 回 ACK 并在**成功之后**才学习来源地址。
// 顺序很重要：没握完手的连接不能当成一台可回连的手机。
func (s *Simulator) replyProbe(conn net.Conn, frame protocol.PXCFrame) (session.LearnedPhone, error) {
	var request protocol.ProbeRequest
	if err := frame.DecodeJSON(&request); err != nil {
		return session.LearnedPhone{}, fmt.Errorf("探针 body 不是合法 JSON: %w", err)
	}
	transport, ok := protocol.TransportTypeForPhone(request.PhoneType)
	if !ok {
		// 车端只强制校验 phoneType；不认识就不该放它进来。
		reply, err := protocol.NewPXCJSON(protocol.CmdProbeReply, frame.Reserved, protocol.ProbeReply{Status: "false"})
		if err != nil {
			return session.LearnedPhone{}, err
		}
		_, _ = conn.Write(reply.Encode())
		return session.LearnedPhone{}, fmt.Errorf("phoneType=%q 不被车端识别，已回 status=false", request.PhoneType)
	}
	s.reporter.Logf(obs.Info, obs.TagProbe, "phoneType=%s packageName=%s → transportType=%d",
		request.PhoneType, request.PackageName, transport)

	reply, err := protocol.NewPXCJSON(protocol.CmdProbeReply, frame.Reserved, protocol.ProbeReply{Status: "true"})
	if err != nil {
		return session.LearnedPhone{}, err
	}
	raw := reply.Encode()
	if _, err := conn.Write(raw); err != nil {
		return session.LearnedPhone{}, fmt.Errorf("回探针 ACK 失败: %w", err)
	}
	s.reporter.Framef(obs.Info, obs.TagProbe, obs.DirTx, raw, "→ %s {\"status\":\"true\"}，随后按协议关闭该连接",
		protocol.PXCCommandName(protocol.CmdProbeReply))

	return s.learnFromProbe(conn, request, transport)
}

// learnFromProbe 把探针连接的源地址记成「手机在哪」。
//
// ACK 已经在 replyProbe 里发过了，这里拒绝学习不改变探针语义：对面照样收到
// status=true，只是不会被当成一台可回连的手机。
func (s *Simulator) learnFromProbe(conn net.Conn, request protocol.ProbeRequest, transport int) (session.LearnedPhone, error) {
	ip, err := ProbeSource(conn.RemoteAddr())
	if err != nil {
		s.reporter.Logf(obs.Warn, obs.TagProbe, "%v", err)
		return session.LearnedPhone{}, err
	}
	// 本机自己的地址不可能是「对面那台手机」。学下来的后果很隐蔽：车机会连上自己的
	// 手机模拟器，日志、时序、码流统计全是绿的（自己给自己投屏），真手机却永远等不到
	// 回连 —— 生效地址在会话开始时定一次，后来的探针只更新学习记录（§7.7）。
	// 当显式开启 AllowSelfProbe（同机 iOS Simulator 共享宿主局域网卡）时，放行真实局域网卡，
	// 但虚拟/隧道网卡（utun* 等）始终拒绝。
	if iface, self := discovery.SelfInterface(ip); rejectSelfProbe(iface, self, s.cfg.AllowSelfProbe) {
		s.reporter.Logf(obs.Warn, obs.TagProbe,
			"探针来源 %s 是本机网卡 %s 上的地址，只回 ACK 不学习：这是本机自己探到了自家探针口 %d，"+
				"常见于 VPN 隧道被系统列成默认路由后 app 级网关探测扫到自己",
			ip, iface, s.probeBoundPort())
		return session.LearnedPhone{}, fmt.Errorf("%w：%s（本机网卡 %s）", errSelfProbe, ip, iface)
	} else if self {
		s.reporter.Logf(obs.Info, obs.TagProbe,
			"探针来源 %s 属于本机局域网卡 %s，已按 allowSelfProbe=true 放行学习（同机模拟器场景）",
			ip, iface)
	}
	entry := session.LearnedPhone{
		IP:          ip,
		PhoneType:   request.PhoneType,
		PackageName: request.PackageName,
		Transport:   transport,
		ProbePort:   s.probeBoundPort(),
		LastAt:      time.Now().UnixMilli(),
	}

	// 先让宿主记下，再把这个地址变成本角色的生效值：反过来的话 PhoneAddr() 会先报
	// 「已学到」而宿主的记忆还是空的，外部（UI、ForgetPhones）看到的是一个转瞬即逝的
	// 不一致状态 —— 此时清空学习记录会被随后到达的这次上报重新填回去。
	if s.deps.OnLearnPhone != nil {
		s.deps.OnLearnPhone(entry)
	}

	s.mu.Lock()
	changed := s.probedHost != ip
	s.probedHost = ip
	// 重新探进来说明这台手机此刻在线，之前「连不上」的判定作废，值得再连一次。
	delete(s.unreachable, ip)
	s.mu.Unlock()

	if changed {
		s.reporter.Logf(obs.Info, obs.TagProbe,
			"已学习手机地址 %s（来自探针入站连接的源地址，phoneType=%s）；后续回连 %d/%d/%d 用它",
			ip, request.PhoneType, s.cfg.PXCPort, s.cfg.CtrlPort, s.cfg.DataPort)
	} else {
		s.reporter.Logf(obs.Debug, obs.TagProbe, "手机 %s 再次探针，地址未变", ip)
	}
	s.track().Done(StepProbe, "学到手机 "+ip)
	s.notifyLearn()
	s.notify()
	return entry, nil
}

// BoundProbePort 返回探针口**真的 bind 成功**的端口，未起来时是 0。
//
// 宿主要拿它跟配置值对比：bind 失败会 +1 顺延，静默顺延过去就是「明明起来了却连不上」。
func (s *Simulator) BoundProbePort() int { return s.probeBoundPort() }

func (s *Simulator) probeBoundPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.probePort
}

// rejectSelfProbe 判断来自本机网卡的探针是否应当拒绝学习。
// allowSelfProbe=false 时拒绝全部非 loopback 本机地址；
// allowSelfProbe=true 时允许真实局域网卡（如 en0/en1），但始终拒绝虚拟/隧道网卡（utun* 等）。
func rejectSelfProbe(iface string, isSelf, allowSelfProbe bool) bool {
	if !isSelf {
		return false
	}
	if !allowSelfProbe {
		return true
	}
	return discovery.IsVirtualIface(iface)
}
