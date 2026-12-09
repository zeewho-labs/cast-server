package hu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
)

// runMirror 驱动 Mirror Ctrl 握手，然后建 Mirror Data 并进入拉流循环。
//
// 顺序来自 03 速查 §3「config（±Extend）→ start → 再连 Data」，
// 以及 §7.4 真机日志「112 之后车机才建数据连接」。
func (s *Simulator) runMirror(ctx context.Context, host string) error {
	s.setPhase("ctrlConnect", "连接 Mirror Ctrl")
	s.timeline.Begin(StepCtrl)
	conn, err := s.dial(ctx, host, s.cfg.CtrlPort, "Mirror Ctrl")
	if err != nil {
		s.timeline.Fail(StepCtrl, err.Error())
		return err
	}
	link := newCtrlConn(conn, s.cfg.CtrlCodec(), s.reporter, s.handleInboundCtrl)
	s.mu.Lock()
	s.ctrlLink = link
	s.mu.Unlock()
	defer func() {
		link.Close()
		s.mu.Lock()
		s.ctrlLink = nil
		s.mu.Unlock()
		s.dropPeer("Mirror Ctrl")
	}()
	s.timeline.Done(StepCtrl, conn.RemoteAddr().String())

	timeout := time.Duration(s.cfg.CtrlTimeoutMs) * time.Millisecond

	if s.cfg.SendGetVersion {
		if reply, err := link.request(ctx, protocol.CtrlGetVersion, nil, protocol.CtrlGetVersionReply, timeout, ""); err != nil {
			// 版本查询不是必经步骤，失败只告警。
			s.reporter.Logf(obs.Warn, obs.TagCtrl, "getVersion(48) 失败（继续走 config）: %v", err)
		} else if len(reply.Payload) >= 8 {
			s.reporter.Logf(obs.Info, obs.TagCtrl, "手机 RV 版本载荷 %s", obs.HexPreview(reply.Payload))
		}
	}

	if err := s.negotiateConfig(ctx, link, timeout); err != nil {
		return err
	}
	if err := s.negotiateConfigExtend(ctx, link, timeout); err != nil {
		return err
	}

	s.setPhase("dataStart", "请求开流")
	s.timeline.Begin(StepStart)
	if _, err := link.request(ctx, protocol.CtrlDataStart, nil, protocol.CtrlDataStartReply, timeout, ""); err != nil {
		s.timeline.Fail(StepStart, err.Error())
		return err
	}
	s.timeline.Done(StepStart, "手机已 initCodec + startMirror")

	// Ctrl 心跳与触控回注在后台跑：拉流期间 Ctrl 必须保持活跃。
	go s.ctrlHeartbeatLoop(ctx, link, timeout)
	go s.touchLoop(ctx, link)

	return s.runData(ctx, host)
}

func (s *Simulator) negotiateConfig(ctx context.Context, link *ctrlConn, timeout time.Duration) error {
	s.setPhase("config", "下发采集配置")
	s.timeline.Begin(StepConfig)
	request := protocol.ReqConfigCapture{
		DeviceWidth:  int16(s.cfg.Width),
		DeviceHeight: int16(s.cfg.Height),
		WantFPS:      uint32(s.cfg.FPS),
		WantEncoder:  uint32(s.cfg.Encoder),
		SupportCodec: protocol.H264Codec,
		MinQuality:   0,
		MaxQuality:   0,
		BitRate:      uint32(s.cfg.BitRate),
		TouchMode:    uint8(s.cfg.TouchMode),
		Orientation:  uint8(s.cfg.Orientation),
	}
	if s.cfg.SupportExtend {
		request.SupportExtendProtocol = 1
	}
	if s.cfg.ConfigCarriesHUID {
		// 16 号命令可带 encryptedHUID 尾串让手机做 checkHUID；
		// 车机自己没有手机私钥，只能把上次收到的证明原样带回去。
		request.EncryptedHUID = s.cfg.HUID
	}
	reply, err := link.request(ctx, protocol.CtrlConfigCapture, request.Encode(), protocol.CtrlConfigCaptureReply, timeout,
		fmt.Sprintf("（%dx%d@%dfps %dbps encoder=%d）", s.cfg.Width, s.cfg.Height, s.cfg.FPS, s.cfg.BitRate, s.cfg.Encoder))
	if err != nil {
		s.timeline.Fail(StepConfig, err.Error())
		return err
	}
	config, err := protocol.DecodeRlyConfigCapture(reply.Payload)
	if err != nil {
		s.timeline.Fail(StepConfig, err.Error())
		return err
	}
	s.mu.Lock()
	s.captureW, s.captureH = int(config.CaptureWidth), int(config.CaptureHeight)
	s.mu.Unlock()
	detail := fmt.Sprintf("encoder=%d capture=%dx%d", config.Encoder, config.CaptureWidth, config.CaptureHeight)
	if config.HasExtend {
		detail += fmt.Sprintf(" extend=%d", config.ExtendFlag)
	}
	s.timeline.Done(StepConfig, detail)
	s.reporter.Logf(obs.Info, obs.TagCtrl, "手机确认采集参数 %s", detail)
	return nil
}

func (s *Simulator) negotiateConfigExtend(ctx context.Context, link *ctrlConn, timeout time.Duration) error {
	if !s.cfg.SendConfigExtend {
		s.timeline.Skip(StepExtend, "配置里关闭了 configExtend")
		return nil
	}
	s.timeline.Begin(StepExtend)
	body, err := marshalConfigExtend()
	if err != nil {
		s.timeline.Fail(StepExtend, err.Error())
		return err
	}
	reply, err := link.request(ctx, protocol.CtrlConfigExtend, body, protocol.CtrlConfigExtendReply, timeout, "")
	if err != nil {
		// configExtend 是可选步骤；不支持的手机会回 0x7F02，不该让整场会话失败。
		s.timeline.Fail(StepExtend, err.Error())
		s.reporter.Logf(obs.Warn, obs.TagCtrl, "configExtend(96) 未被接受，按可选步骤继续: %v", err)
		return nil
	}
	s.timeline.Done(StepExtend, prettyJSON(reply.Payload))
	return nil
}

func (s *Simulator) ctrlHeartbeatLoop(ctx context.Context, link *ctrlConn, timeout time.Duration) {
	ticker := time.NewTicker(time.Duration(s.cfg.CtrlHeartbeatMs) * time.Millisecond)
	defer ticker.Stop()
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
		first = false
		if _, err := link.request(ctx, protocol.CtrlHeartbeat, nil, protocol.CtrlHeartbeatReply, timeout, ""); err != nil {
			if ctx.Err() == nil {
				s.reporter.Logf(obs.Warn, obs.TagCtrl, "Mirror Ctrl 心跳失败: %v", err)
			}
			return
		}
	}
}

func (s *Simulator) touchLoop(ctx context.Context, link *ctrlConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-link.done:
			return
		case event := <-s.touchCh:
			payload := event.Encode()
			note := fmt.Sprintf("（type=%d x=%d y=%d key=%d，整帧 %dB）",
				event.EventType, event.X, event.Y, event.KeyValue, protocol.CtrlHeaderLen+len(payload))
			if err := link.sendRequest(protocol.CtrlScreenEvent, payload, note); err != nil {
				s.reporter.Logf(obs.Warn, obs.TagTouch, "回注触控失败: %v", err)
				return
			}
		}
	}
}

// handleInboundCtrl 应答手机主动发来的 Ctrl 帧。等 Data 建链期间这条路径必须活着。
func (s *Simulator) handleInboundCtrl(frame protocol.CtrlFrame) {
	link := s.currentCtrl()
	switch frame.Command {
	case protocol.CtrlHeartbeat:
		s.reporter.Framef(obs.Debug, obs.TagCtrl, obs.DirRx, frame.Payload, "← %s（手机主动心跳）",
			protocol.CtrlCommandName(frame.Command))
		if link != nil {
			_ = link.sendReply(protocol.CtrlHeartbeatReply, nil, "（心跳 ACK）")
		}
	case protocol.CtrlHeartbeatReply:
		s.reporter.Logf(obs.Debug, obs.TagCtrl, "← %s", protocol.CtrlCommandName(frame.Command))
	case protocol.CtrlScreenEvent:
		if event, err := protocol.DecodeScreenEvent(frame.Payload); err == nil {
			s.reporter.Logf(obs.Info, obs.TagTouch, "← 手机上报事件 type=%d x=%d y=%d key=%d",
				event.EventType, event.X, event.Y, event.KeyValue)
		}
	default:
		if protocol.IsCtrlError(frame.Command) {
			s.reporter.Framef(obs.Error, obs.TagCtrl, obs.DirRx, frame.Payload, "← 手机返回错误 %s",
				protocol.CtrlCommandName(frame.Command))
			return
		}
		s.reporter.Framef(obs.Warn, obs.TagCtrl, obs.DirRx, frame.Payload, "← 未处理的 Ctrl 帧 %s %dB",
			protocol.CtrlCommandName(frame.Command), len(frame.Payload))
	}
}

// runData 建 Mirror Data 连接并进入「一次 114 换一帧」的请求-应答循环。
//
// docs/projection-protocol.md §7.4 用真机日志钉死：车机是拉方，整场会话只会发
// 一次 114，手机不应答就没有下一次；首帧缺失等于会话报废。所以这里收到一帧就
// 立刻发下一个 114，且把空应答/超时都当成致命信号记账并上报。
func (s *Simulator) runData(ctx context.Context, host string) error {
	s.setPhase("dataConnect", "连接 Mirror Data")
	s.timeline.Begin(StepData)
	conn, err := s.dial(ctx, host, s.cfg.DataPort, "Mirror Data")
	if err != nil {
		s.timeline.Fail(StepData, err.Error())
		return err
	}
	s.mu.Lock()
	s.dataConn = conn
	s.mu.Unlock()
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		s.dataConn = nil
		s.mu.Unlock()
		s.dropPeer("Mirror Data")
	}()
	s.timeline.Done(StepData, conn.RemoteAddr().String())
	if s.deps.OnStreamStart != nil {
		s.deps.OnStreamStart()
	}
	defer func() {
		if s.deps.OnStreamEnd != nil {
			s.deps.OnStreamEnd()
		}
	}()

	xorKey := s.cfg.XorKey
	framer := protocol.NewDataFramer(xorKey, 0)
	pullTimeout := time.Duration(s.cfg.PullTimeoutMs) * time.Millisecond
	pullInterval := time.Duration(s.cfg.PullIntervalMs) * time.Millisecond

	s.setPhase("pulling", "114 拉流中")
	s.timeline.Begin(StepFirstFrame)
	s.deps.Collector.MarkPullStart()

	buf := make([]byte, 64<<10)
	pull := protocol.EncodeDataPull(xorKey)
	paceTimer := time.NewTimer(0)
	paceTimer.Stop()
	defer paceTimer.Stop()

	const minEmptyBackoff = 16 * time.Millisecond
	nextPull := time.Now()
	firstFrame := true
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := conn.Write(pull); err != nil {
			return fmt.Errorf("发送 dataNext(114) 失败: %w", err)
		}
		s.deps.Collector.CountPull()
		s.reporter.Framef(obs.Debug, obs.TagData, obs.DirTx, pull, "→ dataNext(114) xorKey=0x%08x", xorKey)

		au, err := s.readAccessUnit(ctx, conn, framer, buf, pullTimeout)
		if err != nil {
			s.timeline.Fail(StepFirstFrame, err.Error())
			return err
		}
		if len(au) == 0 {
			// 手机绝不该回空包；真出现了就按文档 §7.5 的「媒体面空转」记账。
			s.deps.Collector.CountEmpty()
			s.reporter.Logf(obs.Error, obs.TagData, "手机回了 N=0 空应答：真车在这里会停止发 114 并在约 10s 后拆链")
			if firstFrame {
				err := errors.New("首帧为空应答，会话按协议已报废")
				s.timeline.Fail(StepFirstFrame, err.Error())
				return err
			}
			// 空应答退避，防止低 pullInterval 下空转占满 CPU。
			emptyWait := pullInterval
			if emptyWait < minEmptyBackoff {
				emptyWait = minEmptyBackoff
			}
			if err := sleepTimer(ctx, paceTimer, emptyWait); err != nil {
				return err
			}
			nextPull = time.Now()
			continue
		}

		hasIDR := s.deps.Collector.AddAccessUnit(au)
		if s.deps.OnFrame != nil {
			s.deps.OnFrame(au, time.Now().UnixMicro(), hasIDR)
		}
		rec := s.currentRecorder()
		if err := rec.Write(au); err != nil {
			s.reporter.Logf(obs.Warn, obs.TagMedia, "%v", err)
		}
		if firstFrame {
			stats := s.deps.Collector.Snapshot()
			detail := fmt.Sprintf("%dB 首帧延迟 %dms", len(au), stats.FirstFrameMs)
			s.timeline.Done(StepFirstFrame, detail)
			s.setPhase("streaming", "已出画")
			s.reporter.Logf(obs.Info, obs.TagMedia, "首个 Access Unit %dB IDR=%v NAL=%s",
				len(au), hasIDR, describeNALs(au))
			firstFrame = false
		} else {
			s.reporter.Logf(obs.Debug, obs.TagData, "← Access Unit %dB IDR=%v", len(au), hasIDR)
		}
		if rec != nil {
			rec.Flush()
			s.deps.Collector.SetStream(rec.Path(), rec.Written())
		}
		s.notify()

		if pullInterval > 0 {
			nextPull = nextPull.Add(pullInterval)
			now := time.Now()
			if wait := nextPull.Sub(now); wait > 0 {
				if err := sleepTimer(ctx, paceTimer, wait); err != nil {
					return err
				}
			} else if now.Sub(nextPull) > pullInterval {
				// 上一帧耗时超过配速周期（如真机按自身编码帧率阻塞应答），
				// 直接对齐到当前时刻，不额外睡眠也不累积突发欠债。
				nextPull = now
			}
		}
	}
}

func sleepTimer(ctx context.Context, t *time.Timer, d time.Duration) error {
	t.Reset(d)
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		t.Stop()
		return ctx.Err()
	}
}

func (s *Simulator) readAccessUnit(ctx context.Context, conn net.Conn, framer *protocol.DataFramer, buf []byte, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	for {
		if au, ok, err := framer.Next(); err != nil {
			return nil, err
		} else if ok {
			return au, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		_ = conn.SetReadDeadline(deadline)
		n, err := conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
		}
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				s.deps.Collector.CountTimeout()
				return nil, fmt.Errorf("等待 114 应答超时（%s）：车机侧无重试机制，会话终止", timeout)
			}
			return nil, fmt.Errorf("读 Mirror Data 失败: %w", err)
		}
	}
}

func describeNALs(au []byte) string {
	nals := media.SplitNALs(au)
	out := ""
	for i, nal := range nals {
		if i > 0 {
			out += "+"
		}
		out += fmt.Sprintf("%d(%s)", nal.Type, media.NALTypeName(nal.Type))
	}
	if out == "" {
		return "无（不是 Annex-B）"
	}
	return out
}
