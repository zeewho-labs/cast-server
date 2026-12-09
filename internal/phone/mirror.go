package phone

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync/atomic"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
)

// serveCtrl 处理 Mirror Ctrl 口。分发表对齐 easyconn-pi handle_control。
func (s *Simulator) serveCtrl(ctx context.Context, conn net.Conn) {
	s.timeline.Done(StepCtrlAccept, conn.RemoteAddr().String())
	codec := s.cfg.CtrlCodec()
	framer := protocol.NewCtrlFramer(codec)
	buf := make([]byte, 16<<10)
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
					s.reporter.Logf(obs.Error, obs.TagCtrl, "Ctrl 分帧失败: %v", ferr)
					return
				}
				if !ok {
					break
				}
				if err := s.handleCtrl(conn, codec, frame); err != nil {
					s.reporter.Logf(obs.Error, obs.TagCtrl, "%v", err)
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Simulator) handleCtrl(conn net.Conn, codec protocol.CtrlCodec, frame protocol.CtrlFrame) error {
	level := obs.Info
	if frame.Command == protocol.CtrlHeartbeat {
		level = obs.Debug
	}
	s.reporter.Framef(level, obs.TagCtrl, obs.DirRx, frame.Payload, "← %s %dB trailer=0x%08x",
		protocol.CtrlCommandName(frame.Command), len(frame.Payload), frame.Trailer)

	switch frame.Command {
	case protocol.CtrlConfigCapture:
		return s.replyConfigCapture(conn, codec, frame)
	case protocol.CtrlGetVersion:
		return s.replyCtrl(conn, codec, protocol.CtrlGetVersionReply, protocol.EncodeVersionReply(), "（5002 / 1）")
	case protocol.CtrlHeartbeat:
		return s.replyCtrl(conn, codec, protocol.CtrlHeartbeatReply, nil, "")
	case protocol.CtrlConfigExtend:
		body, err := json.Marshal(protocol.ConfigExtend{ViewAreaConfig: &protocol.ViewAreaConfig{State: 0}})
		if err != nil {
			return err
		}
		return s.replyCtrl(conn, codec, protocol.CtrlConfigExtendReply, body, "")
	case protocol.CtrlDataStart:
		s.timeline.Done(StepStart, "已 initCodec + startMirror（模拟）")
		s.setPhase("streaming", "已开流，等车机来拉")
		return s.replyCtrl(conn, codec, protocol.CtrlDataStartReply, nil, "")
	case protocol.CtrlScreenEvent:
		return s.handleScreenEvent(frame)
	case protocol.CtrlExecuteShell:
		return s.replyCtrl(conn, codec, protocol.CtrlExecuteShellReply, []byte("OK\x00"), "")
	default:
		// 与 Rust 实现一致：未知短命令回 RLY_UN_SUPPORT(32514)。
		return s.replyCtrl(conn, codec, protocol.CtrlReplyUnsupport, nil,
			fmt.Sprintf("（未支持 %s）", protocol.CtrlCommandName(frame.Command)))
	}
}

func (s *Simulator) replyConfigCapture(conn net.Conn, codec protocol.CtrlCodec, frame protocol.CtrlFrame) error {
	s.timeline.Begin(StepConfig)
	request, err := protocol.DecodeReqConfigCapture(frame.Payload)
	if err != nil {
		s.timeline.Fail(StepConfig, err.Error())
		_ = s.replyCtrl(conn, codec, protocol.CtrlReplyInvalidCfg, nil, "（32B 载荷不合法）")
		return err
	}
	// 与 easyconn-pi capture_reply 一致：encoder==0 视为 1。
	encoder := request.WantEncoder
	if encoder == 0 {
		encoder = protocol.DefaultWantEncoder
	}
	fps := request.WantFPS
	if fps == 0 {
		fps = protocol.DefaultWantFPS
	}
	bitrate := request.BitRate
	if bitrate == 0 {
		bitrate = protocol.DefaultBitRate
	}
	s.reporter.Logf(obs.Info, obs.TagCtrl,
		"车机采集配置 device=%dx%d fps=%d(生效 %d) encoder=%d(生效 %d) bitRate=%d(生效 %d) orientation=%d touchMode=0x%02x extend=%d huidTail=%dB",
		request.DeviceWidth, request.DeviceHeight, request.WantFPS, fps, request.WantEncoder, encoder,
		request.BitRate, bitrate, request.Orientation, request.TouchMode, request.SupportExtendProtocol,
		len(request.EncryptedHUID))

	// 手机端先把输出宽高按 16 向下对齐再应答（docs §5.6）。
	width := protocol.AlignDown16(int(request.DeviceWidth))
	height := protocol.AlignDown16(int(request.DeviceHeight))
	if width == 0 || height == 0 {
		width, height = s.captureW, s.captureH
	}
	s.mu.Lock()
	s.captureW, s.captureH = width, height
	s.mu.Unlock()

	reply := protocol.RlyConfigCapture{
		Encoder:       encoder,
		CaptureWidth:  uint16(width),
		CaptureHeight: uint16(height),
	}
	if request.SupportExtendProtocol != 0 {
		reply.HasExtend = true
		reply.ExtendFlag = 1
	}
	if err := s.replyCtrl(conn, codec, protocol.CtrlConfigCaptureReply, reply.Encode(),
		fmt.Sprintf("（capture=%dx%d encoder=%d）", width, height, encoder)); err != nil {
		s.timeline.Fail(StepConfig, err.Error())
		return err
	}
	s.timeline.Done(StepConfig, fmt.Sprintf("capture=%dx%d", width, height))
	return nil
}

func (s *Simulator) handleScreenEvent(frame protocol.CtrlFrame) error {
	event, err := protocol.DecodeScreenEvent(frame.Payload)
	if err != nil {
		s.reporter.Logf(obs.Warn, obs.TagTouch, "触控载荷非法: %v", err)
		return nil
	}
	s.mu.Lock()
	width, height := s.captureW, s.captureH
	s.mu.Unlock()
	px, py := 0, 0
	if width > 0 && height > 0 {
		px = int(event.X) * width / 10_000
		py = int(event.Y) * height / 10_000
	}
	s.reporter.Logf(obs.Info, obs.TagTouch,
		"← 车机回注触控 type=%d 归一化(%d,%d) → 像素(%d,%d) slot=%d key=%d timespan=%v（SCREEN_EVENT 无应答）",
		event.EventType, event.X, event.Y, px, py, event.Slot, event.KeyValue, event.WithTimespan)
	return nil
}

func (s *Simulator) replyCtrl(conn net.Conn, codec protocol.CtrlCodec, cmd uint16, payload []byte, note string) error {
	raw, err := codec.EncodeReply(cmd, payload)
	if err != nil {
		return err
	}
	if _, err := conn.Write(raw); err != nil {
		return fmt.Errorf("发送 %s 失败: %w", protocol.CtrlCommandName(cmd), err)
	}
	level := obs.Info
	if cmd == protocol.CtrlHeartbeatReply {
		level = obs.Debug
	}
	s.reporter.Framef(level, obs.TagCtrl, obs.DirTx, raw, "→ %s %dB%s",
		protocol.CtrlCommandName(cmd), len(payload), note)
	return nil
}

// serveData 处理 Mirror Data 口：一次 114 换一帧，绝不回空包。
//
// docs/projection-protocol.md §7.4：车机没有 114 重试机制，空应答会让整场会话
// 报废（真机日志里表现为 11s 后 socket 断开）。easyconn-pi 的 handle_data 同样
// 保证 next_frame 永远有帧可发（无新帧时退回待机/上一个 IDR）。
func (s *Simulator) serveData(ctx context.Context, conn net.Conn) {
	s.timeline.Done(StepDataAccept, conn.RemoteAddr().String())
	// Mirror Data 口的 8 字节请求头后 4 字节是 **xorKey**，不是 token 也不是
	// (len ^ type) 校验位。所以这里必须关掉 trailer 校验，否则 lenXorType 策略
	// 下会把合法的 `114 + xorKey` 判成坏帧（xorKey=0 时 0 != 0^114）。
	codec := s.cfg.CtrlCodec()
	codec.StrictTrailer = false
	framer := protocol.NewCtrlFramer(codec)
	buf := make([]byte, 8<<10)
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
					s.reporter.Logf(obs.Error, obs.TagData, "Data 分帧失败: %v", ferr)
					return
				}
				if !ok {
					break
				}
				if frame.Command != protocol.CtrlDataNext {
					s.reporter.Logf(obs.Error, obs.TagData, "Mirror Data 仅接受 dataNext(114)，收到 %s，断开",
						protocol.CtrlCommandName(frame.Command))
					return
				}
				if err := s.sendAccessUnit(conn, frame.Trailer); err != nil {
					s.reporter.Logf(obs.Error, obs.TagData, "%v", err)
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Simulator) sendAccessUnit(conn net.Conn, xorKey uint32) error {
	count := atomic.AddUint64(&s.pullCount, 1)

	var au []byte
	switch {
	case count == 1 && s.cfg.PhoneStarveFirstPull:
		// 故障注入：复现文档 §7.5「no Access Unit yet」的失败模式，
		// 用来验证车机模拟器能把首帧缺失判成会话报废。
		s.reporter.Logf(obs.Warn, obs.TagData, "按配置对首个 114 回空应答（故障注入，复现真机首帧缺失）")
	case s.cfg.PhoneAdvanceFrames:
		au = s.source.Next()
	default:
		au = s.source.Last()
	}

	packet := protocol.EncodeDataFrame(au, xorKey)
	if _, err := conn.Write(packet); err != nil {
		return fmt.Errorf("回帧失败: %w", err)
	}
	if count == 1 {
		if len(au) > 0 {
			s.timeline.Done(StepFirstPull, fmt.Sprintf("%dB", len(au)))
		} else {
			s.timeline.Fail(StepFirstPull, "按配置注入了空应答")
		}
	}
	level := obs.Debug
	if count <= 3 {
		level = obs.Info
	}
	s.reporter.Framef(level, obs.TagData, obs.DirTx, packet[:min(len(packet), 16)],
		"→ 第 %d 次拉流应答：N=%d xorKey=0x%08x", count, len(au), xorKey)
	return nil
}
