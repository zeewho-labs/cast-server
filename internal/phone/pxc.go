package phone

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"time"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
)

// probe 主动连车机探针口并发 0x70000010，等 status=true 后按协议关闭连接。
func (s *Simulator) probe(ctx context.Context, host string, port int) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: time.Duration(s.cfg.ConnectTimeoutMs) * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("连接车机探针口 %s 失败: %w", addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Duration(s.cfg.PXCTimeoutMs) * time.Millisecond))

	frame, err := protocol.NewPXCJSON(protocol.CmdProbe, 0, protocol.ProbeRequest{
		PhoneType:   s.cfg.PhoneType,
		PackageName: s.cfg.PhonePackage,
	})
	if err != nil {
		return err
	}
	raw := frame.Encode()
	if _, err := conn.Write(raw); err != nil {
		return fmt.Errorf("发送探针失败: %w", err)
	}
	s.reporter.Framef(obs.Info, obs.TagProbe, obs.DirTx, raw, "→ %s phoneType=%s packageName=%s",
		protocol.PXCCommandName(protocol.CmdProbe), s.cfg.PhoneType, s.cfg.PhonePackage)

	framer := protocol.NewPXCFramer(64 << 10)
	buf := make([]byte, 2048)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			for {
				reply, ok, ferr := framer.Next()
				if ferr != nil {
					return ferr
				}
				if !ok {
					break
				}
				s.reporter.Framef(obs.Info, obs.TagProbe, obs.DirRx, reply.Payload, "← %s %s",
					protocol.PXCCommandName(reply.Command), string(reply.Payload))
				if reply.Command != protocol.CmdProbeReply {
					continue
				}
				var status protocol.ProbeReply
				if err := reply.DecodeJSON(&status); err != nil {
					return fmt.Errorf("探针应答 body 非 JSON: %w", err)
				}
				if status.Status != "true" && status.Status != "True" {
					return fmt.Errorf("车机拒绝探针: status=%q", status.Status)
				}
				return nil
			}
		}
		if err != nil {
			return fmt.Errorf("读探针应答失败: %w", err)
		}
	}
}

// servePXC 处理车机连进来的 PXC 通道。
func (s *Simulator) servePXC(ctx context.Context, conn net.Conn) {
	framer := protocol.NewPXCFramer(0)
	buf := make([]byte, 32<<10)
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			for {
				frame, ok, ferr := framer.Next()
				if ferr != nil {
					s.reporter.Logf(obs.Error, obs.TagPXC, "PXC 分帧失败: %v", ferr)
					return
				}
				if !ok {
					break
				}
				if err := s.handlePXC(conn, frame); err != nil {
					s.reporter.Logf(obs.Error, obs.TagPXC, "%v", err)
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Simulator) handlePXC(conn net.Conn, frame protocol.PXCFrame) error {
	s.reporter.Framef(obs.Info, obs.TagPXC, obs.DirRx, frame.Payload, "← %s %dB %s",
		protocol.PXCCommandName(frame.Command), len(frame.Payload), summarizeJSON(frame.Payload))

	switch frame.Command {
	case protocol.CmdConnectType:
		return s.replyPXC(conn, protocol.PXCFrame{Command: protocol.CmdConnectTypeReply, Reserved: frame.Reserved}, "")
	case protocol.CmdP2CConnect:
		return s.acceptP2C(conn, frame)
	case protocol.CmdClientInfo:
		return s.replyClientInfo(conn, frame)
	case protocol.CmdExtraBandwidth:
		// 空 body ACK；车机收到才认为 C2P 握手完成。
		return s.replyPXC(conn, protocol.PXCFrame{Command: protocol.CmdExtraBandwidthReply, Reserved: frame.Reserved}, "")
	case protocol.CmdHeartbeat:
		// 03 速查 §2：必须回 ACK type 0x70000001，禁止 echo。
		return s.replyPXC(conn, protocol.PXCFrame{Command: protocol.CmdHeartbeatReply, Reserved: frame.Reserved}, "（ACK type，不 echo）")
	case protocol.CmdHeartbeatReply:
		return nil
	case protocol.CmdAuthPending:
		// 车端 Auth -7：这一帧不能回。
		s.reporter.Logf(obs.Warn, obs.TagPXC, "收到 %s，按协议不回包", protocol.PXCCommandName(frame.Command))
		return nil
	case protocol.CmdMirrorControl, protocol.CmdMirrorState:
		s.reporter.Logf(obs.Info, obs.TagPXC, "收到镜像控制 %s：%s",
			protocol.PXCCommandName(frame.Command), string(frame.Payload))
		return nil
	case protocol.CmdDisconnect:
		s.reporter.Logf(obs.Warn, obs.TagPXC, "车机请求断开")
		return nil
	default:
		s.reporter.Logf(obs.Warn, obs.TagPXC, "未支持的 PXC 命令 %s，忽略（真机会回 0x80000020）",
			protocol.PXCCommandName(frame.Command))
		return nil
	}
}

// acceptP2C 接受车机的第二条 PXC 连接（首帧 0x20000）并在它上面下发 authResult。
//
// 与 iOS 客户端同构（EasyConnCoordinator：bootstrap 回 cmd+1，随后
// sendAuthResultIfReady 在这条连接上发 {"authOk":true}）。真机把 authResult 当成
// 10921/10920 的通行证，手机模拟器照做，loopback 才能验到车机侧「等 authResult
// 再连 Mirror Ctrl」这段时序。
func (s *Simulator) acceptP2C(conn net.Conn, frame protocol.PXCFrame) error {
	if err := s.replyPXC(conn, protocol.PXCFrame{Command: protocol.CmdP2CConnectReply, Reserved: frame.Reserved},
		"（P2C 通道已登记）"); err != nil {
		return err
	}
	body, err := json.Marshal(protocol.AuthResult{AuthOK: true})
	if err != nil {
		return err
	}
	return s.replyPXC(conn, protocol.PXCFrame{Command: protocol.CmdAuthResult, Payload: body},
		"（P2C 授权通过，车机可以连 Mirror Ctrl/Data 了）")
}

func (s *Simulator) replyClientInfo(conn net.Conn, frame protocol.PXCFrame) error {
	var info protocol.ClientInfo
	if err := frame.DecodeJSON(&info); err != nil {
		return fmt.Errorf("ClientInfo body 非 JSON: %w", err)
	}
	if info.HUID == "" {
		// 与 iOS VehicleClientInfo 一致：没有 HUID 直接拒绝。
		return fmt.Errorf("ClientInfo 缺少 HUID，按 iOS 客户端行为拒绝该帧")
	}
	s.timeline.Begin(StepClientInfo)
	s.reporter.Logf(obs.Info, obs.TagPXC, "车机身份 HUID=%s HUName=%s flavor=%d supportFunction=%d transportType=%d",
		info.HUID, info.HUName, info.Flavor, info.SupportFunction, info.TransportType)

	reply := protocol.ClientInfoReply{
		PXCVersion:        "1.0.0",
		PhoneUUID:         "SIM-PHONE-0001",
		PhoneBrand:        "zeeho-cast-server",
		PhoneModel:        "phone-simulator",
		PhoneOS:           s.cfg.PhoneType,
		PhoneOSVersion:    "1.0",
		Package:           s.cfg.PhonePackage,
		VersionCode:       1,
		Token:             s.cfg.PhoneTokenInReply,
		SupportH264IFrame: true,
		SupportFunction:   info.SupportFunction,
		SupportConnect:    info.SupportConnect,
	}
	if s.key != nil {
		proof, err := protocol.SignHUID(s.key, info.HUID)
		if err != nil {
			return err
		}
		reply.PubKey = s.pubKey
		reply.EncryptedHUID = proof
		s.reporter.Logf(obs.Info, obs.TagPXC, "已用 RSA-1024 私钥加密 HUID 生成 encryptedHUID（%dB Base64）", len(proof))
	}
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if err := s.replyPXC(conn, protocol.PXCFrame{Command: protocol.CmdClientInfoReply, Reserved: frame.Reserved, Payload: body}, ""); err != nil {
		s.timeline.Fail(StepClientInfo, err.Error())
		return err
	}
	s.timeline.Done(StepClientInfo, "token="+strconv.FormatUint(uint64(reply.Token), 10))
	return nil
}

func (s *Simulator) replyPXC(conn net.Conn, frame protocol.PXCFrame, note string) error {
	raw := frame.Encode()
	if _, err := conn.Write(raw); err != nil {
		return fmt.Errorf("发送 %s 失败: %w", protocol.PXCCommandName(frame.Command), err)
	}
	s.reporter.Framef(obs.Info, obs.TagPXC, obs.DirTx, raw, "→ %s %dB%s",
		protocol.PXCCommandName(frame.Command), len(frame.Payload), note)
	return nil
}

func summarizeJSON(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	var probe any
	if err := json.Unmarshal(payload, &probe); err != nil {
		return ""
	}
	encoded, err := json.Marshal(probe)
	if err != nil {
		return ""
	}
	const limit = 200
	if len(encoded) > limit {
		return string(encoded[:limit]) + "…"
	}
	return string(encoded)
}
