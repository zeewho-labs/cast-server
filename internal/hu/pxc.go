package hu

import (
	"context"
	"fmt"
	"time"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
)

// runPXC 完成 10922 上的控制面握手，并起心跳协程。
//
// 顺序对齐 docs/01easyconn_cast/02-实现方式.md §3：
//
//	0x10000 → 0x10001
//	0x10010 → 0x10011（ClientInfo，字段名是 package）
//	0x20000 → 0x20001（第二条连接：P2C 通道，见 runP2C）
//	0x10690 → 0x10691
//	运行中 0x70000000 → 0x70000001
//
// 其中 0x10690 仍然要发：iOS 收到它会取消 P2C bootstrap 超时
// （setFtpBandwidth 分支 → cancelP2CBootstrapTimeout），不发的话手机几秒后会自己把
// C2P 关掉。但它**替代不了** P2C 通道 —— 它只是让手机别自毁，authResult 依然只从
// 首帧 0x20000 的那条连接下发。所以先建 P2C，再发 0x10690。
func (s *Simulator) runPXC(ctx context.Context, host string) error {
	s.setPhase("pxcConnect", "连接手机 PXC")
	s.timeline.Begin(StepPXC)
	conn, err := s.dial(ctx, host, s.cfg.PXCPort, "PXC")
	if err != nil {
		s.timeline.Fail(StepPXC, err.Error())
		return err
	}
	link := newPXCConn(conn, s.reporter, s.handleInboundPXC)
	s.mu.Lock()
	s.pxcLink = link
	s.mu.Unlock()
	s.timeline.Done(StepPXC, conn.RemoteAddr().String())

	timeout := time.Duration(s.cfg.PXCTimeoutMs) * time.Millisecond

	if s.cfg.SendConnectType {
		s.timeline.Begin(StepConnectTyp)
		if _, err := link.request(ctx, protocol.PXCFrame{Command: protocol.CmdConnectType}, protocol.CmdConnectTypeReply, timeout, obs.TagPXC); err != nil {
			s.timeline.Fail(StepConnectTyp, err.Error())
			return err
		}
		s.timeline.Done(StepConnectTyp, "C2P 通道已登记")
	} else {
		s.timeline.Skip(StepConnectTyp, "配置里关闭了 ConnectType bootstrap")
	}

	reply, err := s.exchangeClientInfo(ctx, link, timeout)
	if err != nil {
		return err
	}

	// 紧跟 clientInfo 建 P2C：手机在 clientInfo reply 之后就开始等这条连接。
	if err := s.runP2C(ctx, host); err != nil {
		return err
	}

	if s.cfg.SendExtraBandwidth {
		s.timeline.Begin(StepExtra)
		frame, err := protocol.NewPXCJSON(protocol.CmdExtraBandwidth, 0, protocol.ExtraBandwidth{USBSpeed: 480, WiFiSpeed: 866})
		if err != nil {
			s.timeline.Fail(StepExtra, err.Error())
			return err
		}
		if _, err := link.request(ctx, frame, protocol.CmdExtraBandwidthReply, timeout, obs.TagPXC); err != nil {
			s.timeline.Fail(StepExtra, err.Error())
			return err
		}
		s.timeline.Done(StepExtra, "手机已确认握手完成")
	} else {
		s.timeline.Skip(StepExtra, "配置里关闭了 0x10690")
	}

	// xorKey 取手机 clientInfo 应答里的 token（iOS 侧叫 dataXorToken）；
	// 配置里显式给了 XorKey 时以配置为准，便于强制验证 xor 分支。
	if s.cfg.XorKey == 0 && reply.Token != 0 {
		s.reporter.Logf(obs.Warn, obs.TagPXC, "手机 clientInfo token=%d，非 0：Mirror Data 将按该 token 做 xor", reply.Token)
	}

	s.timeline.Begin(StepHeartbeat)
	go s.heartbeatLoop(ctx, link, timeout)
	return nil
}

func (s *Simulator) exchangeClientInfo(ctx context.Context, link *pxcConn, timeout time.Duration) (protocol.ClientInfoReply, error) {
	s.setPhase("clientInfo", "交换 ClientInfo")
	s.timeline.Begin(StepClientInfo)
	body := s.clientInfoBody()
	frame, err := protocol.NewPXCJSON(protocol.CmdClientInfo, 0, body)
	if err != nil {
		s.timeline.Fail(StepClientInfo, err.Error())
		return protocol.ClientInfoReply{}, err
	}
	replyFrame, err := link.request(ctx, frame, protocol.CmdClientInfoReply, timeout, obs.TagPXC)
	if err != nil {
		s.timeline.Fail(StepClientInfo, err.Error())
		return protocol.ClientInfoReply{}, err
	}
	var reply protocol.ClientInfoReply
	if err := replyFrame.DecodeJSON(&reply); err != nil {
		s.timeline.Fail(StepClientInfo, "应答不是合法 JSON")
		return protocol.ClientInfoReply{}, fmt.Errorf("ClientInfo 应答解析失败: %w", err)
	}
	s.timeline.Done(StepClientInfo, fmt.Sprintf("%s %s / token=%d", reply.PhoneOS, reply.PhoneModel, reply.Token))
	s.reporter.Logf(obs.Info, obs.TagPXC, "手机身份 os=%s ver=%s model=%s package=%s pxcVersion=%s supportH264IFrame=%v",
		reply.PhoneOS, reply.PhoneOSVersion, reply.PhoneModel, reply.Package, reply.PXCVersion, reply.SupportH264IFrame)

	s.verifyHUIDProof(reply)
	return reply, nil
}

// verifyHUIDProof 用手机下发的 pubkey 公钥解密 encryptedHUID 校验 HUID。
// 校验失败只告警不断链：真机上手机可能没配对过本模拟器的 HUID。
func (s *Simulator) verifyHUIDProof(reply protocol.ClientInfoReply) {
	if !s.cfg.VerifyHUID {
		s.timeline.Skip(StepHUIDProof, "配置里关闭了 HUID 校验")
		return
	}
	if reply.PubKey == "" || reply.EncryptedHUID == "" {
		s.timeline.Skip(StepHUIDProof, "手机未提供 pubkey/encryptedHUID")
		s.reporter.Logf(obs.Warn, obs.TagPXC, "手机 ClientInfo 应答没带 pubkey/encryptedHUID，跳过 RSA 校验（MVP 客户端常见）")
		return
	}
	s.timeline.Begin(StepHUIDProof)
	if err := protocol.VerifyEncryptedHUID(reply.PubKey, reply.EncryptedHUID, s.cfg.HUID); err != nil {
		s.timeline.Fail(StepHUIDProof, err.Error())
		s.reporter.Logf(obs.Warn, obs.TagPXC, "encryptedHUID 校验失败（不中断会话）: %v", err)
		return
	}
	s.timeline.Done(StepHUIDProof, "RSA-1024 公钥解密后与 HUID 一致")
	s.reporter.Logf(obs.Info, obs.TagPXC, "encryptedHUID 校验通过：手机确实持有 pubkey 对应私钥，明文等于 HUID=%s", s.cfg.HUID)
}

func (s *Simulator) heartbeatLoop(ctx context.Context, link *pxcConn, timeout time.Duration) {
	interval := time.Duration(s.cfg.HeartbeatMs) * time.Millisecond
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// 第一拍立刻发：既贴近真机（握手完就开始保活），也让「必须回 ACK type」
	// 这条约束在时序图上马上出结果，而不是等一个心跳周期。
	first := true
	for {
		if !first {
			select {
			case <-ctx.Done():
				return
			case <-link.done:
				return
			case <-ticker.C:
			}
		}
		reply, err := link.request(ctx, protocol.PXCFrame{Command: protocol.CmdHeartbeat}, protocol.CmdHeartbeatReply, timeout, obs.TagPXC)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.track().Fail(StepHeartbeat, err.Error())
			s.reporter.Logf(obs.Error, obs.TagPXC, "PXC 心跳失败: %v", err)
			return
		}
		if first {
			// 03 速查 §2：手机必须回 ACK type，禁止 echo 0x70000000。
			s.track().Done(StepHeartbeat, "收到 0x70000001 ACK（未 echo）")
			s.reporter.Logf(obs.Info, obs.TagPXC, "心跳应答命令字 0x%08x，符合「必须回 ACK type」", reply.Command)
			first = false
		}
	}
}

// handleInboundPXC 处理手机主动发来的帧。
func (s *Simulator) handleInboundPXC(frame protocol.PXCFrame) {
	link := s.currentPXC()
	switch frame.Command {
	case protocol.CmdHeartbeat:
		// 手机在 P2C 方向也会主动心跳；车机回 ACK type。
		s.reporter.Framef(obs.Debug, obs.TagPXC, obs.DirRx, frame.Payload, "← %s（手机主动心跳）",
			protocol.PXCCommandName(frame.Command))
		if link != nil {
			_ = link.send(protocol.PXCFrame{Command: protocol.CmdHeartbeatReply, Reserved: frame.Reserved}, obs.TagPXC, "（心跳 ACK）")
		}
	case protocol.CmdHeartbeatReply:
		s.reporter.Logf(obs.Debug, obs.TagPXC, "← %s（无需应答）", protocol.PXCCommandName(frame.Command))
	case protocol.CmdP2CConnect:
		// 手机建反向通道：回 cmd+1 空帧。
		s.reporter.Logf(obs.Info, obs.TagPXC, "← %s，回 ACK", protocol.PXCCommandName(frame.Command))
		if link != nil {
			_ = link.send(protocol.PXCFrame{Command: protocol.CmdP2CConnectReply, Reserved: frame.Reserved}, obs.TagPXC, "")
		}
	case protocol.CmdAuthPending:
		// 03 速查 §2：0x70000020 勿回。
		s.reporter.Logf(obs.Warn, obs.TagPXC, "← %s：手机在等用户确认 HUID，按协议不回包",
			protocol.PXCCommandName(frame.Command))
		s.track().Detail(StepHUIDProof, "手机回了 authPending，需要在手机上确认车机")
	case protocol.CmdAuthResult:
		// iOS 只在 P2C 上发它，但别的实现（Android 车机侧文档、easyconn-pi）在 C2P 上
		// 发也算数，所以同样开门闩，不要让会话白等一个超时。
		s.markAuthResult(frame, "C2P")
	case protocol.CmdPXCError:
		s.reporter.Framef(obs.Error, obs.TagPXC, obs.DirRx, frame.Payload, "← %s: %s",
			protocol.PXCCommandName(frame.Command), string(frame.Payload))
	case protocol.CmdAuthFail:
		s.reporter.Framef(obs.Error, obs.TagPXC, obs.DirRx, frame.Payload, "← %s：手机拒绝本车机",
			protocol.PXCCommandName(frame.Command))
	case protocol.CmdDisconnect:
		s.reporter.Logf(obs.Warn, obs.TagPXC, "← %s：手机请求断开", protocol.PXCCommandName(frame.Command))
	default:
		s.reporter.Framef(obs.Warn, obs.TagPXC, obs.DirRx, frame.Payload,
			"← 未处理的 PXC 帧 %s reserved=0x%08x %dB",
			protocol.PXCCommandName(frame.Command), frame.Reserved, len(frame.Payload))
	}
}
