package hu

import (
	"context"
	"fmt"
	"sync"
	"time"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
)

// authGate 是「本场会话已拿到 authResult」这一次性事件的门闩。
//
// 每场会话新建一个：手机在 P2C 断开时会把 authResultSent 清掉
// （EasyConnCoordinator.finish 里 commands.contains(p2cConnect) 那段），
// 所以上一场的授权对新会话不算数。
type authGate struct {
	once sync.Once
	ch   chan struct{}
}

func newAuthGate() *authGate { return &authGate{ch: make(chan struct{})} }

func (g *authGate) open() { g.once.Do(func() { close(g.ch) }) }

// runP2C 在 C2P 握手完成后**再开一条**到手机 10922 的连接，首帧发 p2cConnect(0x20000)。
//
// 为什么必须是独立的第二条连接：真车会向手机 10922 建两条 TCP，一条首帧 0x10000（C2P，
// 车→手机的请求走它），一条首帧 0x20000（P2C，手机→车的通知走它）。iOS 客户端只把
// 「首帧是 0x20000 的那条」登记进 pxcChannels[p2cConnect]（EasyConnCoordinator
// registerPXCChannel），而 authResult 只从这条连接下发（sendAuthResultIfReady：拿不到
// P2C 通道就只打一句 "authResult deferred: P2C channel not ready"）。
//
// 没有它的后果实测过：C2P 全程走通（connectType / clientInfo / encryptedHUID /
// 0x10690 / 心跳全绿），Mirror Ctrl 也能连上 10921，但 getVersion(48) 发出去 20ms 内
// socket 就被手机关掉 —— handleRVControl 的第一道 guard 是 isAuthorizedPeer，它要求
// authResultSent，为 false 时直接 connection.cancel()。
//
// 时机对齐 iOS：clientInfo reply 之后它就起 scheduleP2CBootstrapTimeout() 等这条连接，
// 所以这里紧跟在 clientInfo/HUID 校验之后建，不等 0x10690。
func (s *Simulator) runP2C(ctx context.Context, host string) error {
	s.setPhase("p2cConnect", "另开 P2C 通道（authResult 只走这条）")
	s.timeline.Begin(StepP2C)

	// 门闩要在读协程起来之前就位：手机是「回 0x20001 后紧接着发 authResult」，
	// 晚一步建门闩就会漏掉这次信号。
	s.mu.Lock()
	gate := newAuthGate()
	s.auth = gate
	s.mu.Unlock()

	conn, err := s.dial(ctx, host, s.cfg.PXCPort, "P2C")
	if err != nil {
		s.timeline.Fail(StepP2C, err.Error())
		return err
	}
	link := newPXCConn(conn, s.reporter, s.handleInboundP2C)
	s.mu.Lock()
	s.p2cLink = link
	s.mu.Unlock()

	// authResult 这一步要在发出 0x20000 **之前**就置为进行中：手机是回完 0x20001
	// 立刻紧跟 authResult，晚一步 Begin 会把已经 Done 的步骤又打回进行中。
	s.timeline.Begin(StepAuthResult)

	timeout := time.Duration(s.cfg.PXCTimeoutMs) * time.Millisecond
	if _, err := link.request(ctx, protocol.PXCFrame{Command: protocol.CmdP2CConnect},
		protocol.CmdP2CConnectReply, timeout, obs.TagPXC); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 不当致命错误：对端可能是不实现 P2C 的手机端（easyconn-pi 那类），那时候
		// 只走 C2P 照样能投屏。硬失败会把本来能跑的链路也退回等探针。
		s.timeline.Fail(StepP2C, err.Error())
		s.reporter.Logf(obs.Warn, obs.TagPXC,
			"P2C bootstrap 没被应答（%v）：连接留着继续听。若对面是 iOS 客户端，"+
				"它只在 P2C 上发 authResult，接下来 Mirror Ctrl 很可能一连上就被关掉", err)
		return nil
	}
	s.timeline.Done(StepP2C, conn.RemoteAddr().String()+"（第二条 PXC 连接）")
	s.reporter.Logf(obs.Info, obs.TagPXC,
		"P2C 通道已登记（本地 %s）：手机的 authResult / 心跳 / appStatus 都从这条连接来",
		conn.LocalAddr())
	go s.watchP2C(ctx, link)
	return nil
}

// watchP2C 只做诊断：P2C 一断，手机侧 authResultSent 立刻回到 false，之后 10921/10920
// 上的每一帧都会被判未鉴权。不主动收摊是因为 Ctrl/Data 的失败路径已经能报出问题，
// 这里补一句因果，免得用户只看到「Mirror Ctrl 连接已断开」而不知道根子在 P2C。
func (s *Simulator) watchP2C(ctx context.Context, link *pxcConn) {
	select {
	case <-ctx.Done():
		return
	case <-link.done:
	}
	if ctx.Err() != nil {
		return
	}
	s.reporter.Logf(obs.Warn, obs.TagPXC,
		"P2C 通道已断开：手机会立刻清掉授权状态（authResultSent=false），"+
			"Mirror Ctrl/Data 上后续的帧都会被当成未鉴权而被关闭")
}

// awaitAuthResult 在建 Mirror Ctrl 之前等 P2C 上的 authResult。
//
// 超时不当致命错误：手机可能正等用户在屏幕上确认本车机（authPending），这时候硬失败
// 会把整场会话退回等探针，反而看不出卡在哪一步。所以只告警并继续往下试 —— 后面
// Mirror Ctrl 被手机关掉的话，日志里这两条连起来就能读出因果。
func (s *Simulator) awaitAuthResult(ctx context.Context) error {
	s.mu.Lock()
	gate := s.auth
	link := s.p2cLink
	s.mu.Unlock()
	if gate == nil {
		return nil
	}
	// 已经到了就别刷日志。
	select {
	case <-gate.ch:
		return nil
	default:
	}

	timeout := time.Duration(s.cfg.AuthResultTimeoutMs) * time.Millisecond
	s.setPhase("authWait", "等手机在 P2C 上下发 authResult")
	s.reporter.Logf(obs.Info, obs.TagPXC, "等 authResult（最多 %s）：拿到它之前连 Mirror Ctrl 会被手机直接关掉", timeout)

	var linkDone <-chan struct{}
	if link != nil {
		linkDone = link.done
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-gate.ch:
		return nil
	case <-linkDone:
		// 同样不当致命：让后面的 Mirror Ctrl 去暴露真实症状，日志里这两条连起来就是因果。
		s.track().Fail(StepAuthResult, "P2C 通道被关掉，没等到 authResult")
		s.reporter.Logf(obs.Warn, obs.TagPXC,
			"等 authResult 时 P2C 通道被对面关掉了：可能是手机拒绝本车机（HUID=%s），"+
				"也可能对面根本不支持独立 P2C 通道", s.cfg.HUID)
		return nil
	case <-timer.C:
		s.track().Fail(StepAuthResult, fmt.Sprintf("%s 内没等到 authResult", timeout))
		s.reporter.Logf(obs.Warn, obs.TagPXC,
			"%s 内没等到 authResult：手机可能在等你在手机上确认本车机（HUID=%s），"+
				"也可能这台手机不需要授权。继续尝试 Mirror Ctrl —— 若它一连上就被关掉，就是授权没过",
			timeout, s.cfg.HUID)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// markAuthResult 记下手机的授权结论。authOk=false 不开门闩：那时候往下走只会被
// 手机一帧一帧地关，不如让 awaitAuthResult 超时并把原因写清楚。
func (s *Simulator) markAuthResult(frame protocol.PXCFrame, channel string) {
	var result protocol.AuthResult
	if err := frame.DecodeJSON(&result); err != nil {
		s.reporter.Framef(obs.Warn, obs.TagPXC, obs.DirRx, frame.Payload,
			"← %s（%s）body 非 JSON，按未授权处理", protocol.PXCCommandName(frame.Command), channel)
		return
	}
	if !result.AuthOK {
		s.track().Fail(StepAuthResult, "手机回 authOk=false")
		s.reporter.Logf(obs.Error, obs.TagPXC, "← %s authOk=false（%s）：手机拒绝本车机 HUID=%s",
			protocol.PXCCommandName(frame.Command), channel, s.cfg.HUID)
		return
	}
	s.mu.Lock()
	gate := s.auth
	s.mu.Unlock()
	s.track().Done(StepAuthResult, "authOk=true（"+channel+"）")
	s.reporter.Logf(obs.Info, obs.TagPXC,
		"← %s authOk=true（%s）：Mirror Ctrl/Data 现在才被手机当成已鉴权连接",
		protocol.PXCCommandName(frame.Command), channel)
	if gate != nil {
		gate.open()
	}
}

// handleInboundP2C 处理 P2C 通道上手机主动发来的帧。
//
// 这条通道上车机基本只是听：手机的心跳、前后台、锁屏状态都是单向通知。所以除了
// 心跳按约定回一帧，其余一律只记录 —— 不认识就断连或刷屏都会毁掉真机联调。
func (s *Simulator) handleInboundP2C(frame protocol.PXCFrame) {
	link := s.currentP2C()
	switch frame.Command {
	case protocol.CmdAuthResult:
		s.markAuthResult(frame, "P2C")
	case protocol.CmdHeartbeat:
		// iOS 发完 authResult 就起 startP2CHeartbeat()，每几秒在这条连接上发 0x70000000。
		// 回**同一个** cmd 而不是 +1：iOS 把 P2C 上收到的 0x70000000 当成车机的应答，
		// 只记活性、不再回包（onP2CChannel 分支），所以不会无限往返。
		s.reporter.Logf(obs.Debug, obs.TagPXC, "← %s（P2C 手机心跳），回同 cmd",
			protocol.PXCCommandName(frame.Command))
		if link != nil {
			_ = link.send(protocol.PXCFrame{Command: protocol.CmdHeartbeat, Reserved: frame.Reserved},
				obs.TagPXC, "（P2C 心跳应答，同 cmd）")
		}
	case protocol.CmdHeartbeatReply:
		s.reporter.Logf(obs.Debug, obs.TagPXC, "← %s（P2C，无需应答）", protocol.PXCCommandName(frame.Command))
	case protocol.CmdAppStatusForeground, protocol.CmdAppStatusBackground,
		protocol.CmdScreenLocked, protocol.CmdScreenUnlocked:
		// 单向通知，无 ACK。手机进后台/锁屏时投屏画面会停，这几条是排查「画面不动了」的第一手线索。
		s.reporter.Logf(obs.Debug, obs.TagPXC, "← %s（P2C 状态通知）", protocol.PXCCommandName(frame.Command))
	case protocol.CmdAuthPending:
		// 03 速查 §2：0x70000020 勿回。
		s.reporter.Logf(obs.Warn, obs.TagPXC, "← %s（P2C）：手机在等用户确认本车机，先别急着重连",
			protocol.PXCCommandName(frame.Command))
		s.track().Detail(StepAuthResult, "手机回了 authPending，需要在手机上确认车机")
	case protocol.CmdAuthFail:
		s.track().Fail(StepAuthResult, "手机回 authFail")
		s.reporter.Framef(obs.Error, obs.TagPXC, obs.DirRx, frame.Payload, "← %s（P2C）：手机拒绝本车机",
			protocol.PXCCommandName(frame.Command))
	case protocol.CmdPXCError:
		s.reporter.Framef(obs.Error, obs.TagPXC, obs.DirRx, frame.Payload, "← %s（P2C）: %s",
			protocol.PXCCommandName(frame.Command), string(frame.Payload))
	case protocol.CmdDisconnect:
		s.reporter.Logf(obs.Warn, obs.TagPXC, "← %s（P2C）：手机请求断开", protocol.PXCCommandName(frame.Command))
	default:
		s.reporter.Framef(obs.Debug, obs.TagPXC, obs.DirRx, frame.Payload,
			"← P2C 上未处理的帧 %s reserved=0x%08x %dB（只记录，不回包）",
			protocol.PXCCommandName(frame.Command), frame.Reserved, len(frame.Payload))
	}
}
