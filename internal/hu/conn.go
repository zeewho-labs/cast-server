package hu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
)

// pxcConn 是车机侧到手机 10922 的 PXC 长连接。
//
// 单读协程 + 按命令注册等待者：车机既要发请求等应答，又要随时应答手机主动发来的
// 心跳。两件事不能串行做，否则一方等待时另一方超时。
type pxcConn struct {
	conn     net.Conn
	reporter *obs.Reporter

	writeMu sync.Mutex

	mu      sync.Mutex
	waiters map[uint32][]chan protocol.PXCFrame
	closed  bool
	err     error

	inbound func(protocol.PXCFrame)
	done    chan struct{}
}

func newPXCConn(conn net.Conn, reporter *obs.Reporter, inbound func(protocol.PXCFrame)) *pxcConn {
	c := &pxcConn{
		conn:     conn,
		reporter: reporter,
		waiters:  map[uint32][]chan protocol.PXCFrame{},
		inbound:  inbound,
		done:     make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *pxcConn) readLoop() {
	defer close(c.done)
	framer := protocol.NewPXCFramer(0)
	buf := make([]byte, 32<<10)
	for {
		n, err := c.conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			for {
				frame, ok, ferr := framer.Next()
				if ferr != nil {
					c.fail(ferr)
					return
				}
				if !ok {
					break
				}
				c.dispatch(frame)
			}
		}
		if err != nil {
			c.fail(err)
			return
		}
	}
}

func (c *pxcConn) dispatch(frame protocol.PXCFrame) {
	c.mu.Lock()
	list := c.waiters[frame.Command]
	if len(list) > 0 {
		waiter := list[0]
		c.waiters[frame.Command] = list[1:]
		c.mu.Unlock()
		waiter <- frame
		return
	}
	c.mu.Unlock()
	if c.inbound != nil {
		c.inbound(frame)
	}
}

func (c *pxcConn) fail(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	if err != nil && !errors.Is(err, io.EOF) {
		c.err = err
	}
	waiters := c.waiters
	c.waiters = map[uint32][]chan protocol.PXCFrame{}
	c.mu.Unlock()
	for _, list := range waiters {
		for _, ch := range list {
			close(ch)
		}
	}
}

// expect 预登记一个应答等待者，必须在发送请求之前调用，避免应答先到导致漏收。
func (c *pxcConn) expect(command uint32) (<-chan protocol.PXCFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, c.closeErr()
	}
	ch := make(chan protocol.PXCFrame, 1)
	c.waiters[command] = append(c.waiters[command], ch)
	return ch, nil
}

func (c *pxcConn) closeErr() error {
	if c.err != nil {
		return fmt.Errorf("PXC 连接已断开: %w", c.err)
	}
	return errors.New("PXC 连接已断开")
}

func (c *pxcConn) send(frame protocol.PXCFrame, tag, note string) error {
	raw := frame.Encode()
	c.writeMu.Lock()
	_, err := c.conn.Write(raw)
	c.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("发送 %s 失败: %w", protocol.PXCCommandName(frame.Command), err)
	}
	c.reporter.Framef(obs.Info, tag, obs.DirTx, raw, "→ %s %dB%s",
		protocol.PXCCommandName(frame.Command), len(frame.Payload), note)
	return nil
}

// request 发一帧并等待指定应答；timeout 到则报错。
func (c *pxcConn) request(ctx context.Context, frame protocol.PXCFrame, replyCmd uint32, timeout time.Duration, tag string) (protocol.PXCFrame, error) {
	ch, err := c.expect(replyCmd)
	if err != nil {
		return protocol.PXCFrame{}, err
	}
	if err := c.send(frame, tag, ""); err != nil {
		return protocol.PXCFrame{}, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case reply, ok := <-ch:
		if !ok {
			return protocol.PXCFrame{}, c.closeErr()
		}
		c.reporter.Framef(obs.Info, tag, obs.DirRx, reply.Payload, "← %s %dB",
			protocol.PXCCommandName(reply.Command), len(reply.Payload))
		return reply, nil
	case <-timer.C:
		return protocol.PXCFrame{}, fmt.Errorf("等待 %s 超时（%s）", protocol.PXCCommandName(replyCmd), timeout)
	case <-ctx.Done():
		return protocol.PXCFrame{}, ctx.Err()
	}
}

func (c *pxcConn) Close() { _ = c.conn.Close() }

// ctrlConn 是车机侧到手机 Mirror Ctrl 口的连接。
//
// 与 PXC 同构：读协程持续跑，等 Data 建链期间也能继续应答 64 心跳。
// 文档 03 §3 明确「手机等 Data 时必须继续答 Ctrl，否则死锁」，反向同理。
type ctrlConn struct {
	conn     net.Conn
	codec    protocol.CtrlCodec
	reporter *obs.Reporter

	writeMu sync.Mutex

	mu      sync.Mutex
	waiters map[uint16][]chan protocol.CtrlFrame
	closed  bool
	err     error

	inbound func(protocol.CtrlFrame)
	done    chan struct{}
}

func newCtrlConn(conn net.Conn, codec protocol.CtrlCodec, reporter *obs.Reporter, inbound func(protocol.CtrlFrame)) *ctrlConn {
	c := &ctrlConn{
		conn:     conn,
		codec:    codec,
		reporter: reporter,
		waiters:  map[uint16][]chan protocol.CtrlFrame{},
		inbound:  inbound,
		done:     make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *ctrlConn) readLoop() {
	defer close(c.done)
	framer := protocol.NewCtrlFramer(c.codec)
	buf := make([]byte, 16<<10)
	for {
		n, err := c.conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			for {
				frame, ok, ferr := framer.Next()
				if ferr != nil {
					c.fail(ferr)
					return
				}
				if !ok {
					break
				}
				c.dispatch(frame)
			}
		}
		if err != nil {
			c.fail(err)
			return
		}
	}
}

func (c *ctrlConn) dispatch(frame protocol.CtrlFrame) {
	c.mu.Lock()
	list := c.waiters[frame.Command]
	if len(list) > 0 {
		waiter := list[0]
		c.waiters[frame.Command] = list[1:]
		c.mu.Unlock()
		waiter <- frame
		return
	}
	// 错误码族要能打断任何一个在等的请求，否则只会等到超时。
	if protocol.IsCtrlError(frame.Command) {
		for cmd, pending := range c.waiters {
			if len(pending) == 0 {
				continue
			}
			waiter := pending[0]
			c.waiters[cmd] = pending[1:]
			c.mu.Unlock()
			waiter <- frame
			return
		}
	}
	c.mu.Unlock()
	if c.inbound != nil {
		c.inbound(frame)
	}
}

func (c *ctrlConn) fail(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	if err != nil && !errors.Is(err, io.EOF) {
		c.err = err
	}
	waiters := c.waiters
	c.waiters = map[uint16][]chan protocol.CtrlFrame{}
	c.mu.Unlock()
	for _, list := range waiters {
		for _, ch := range list {
			close(ch)
		}
	}
}

func (c *ctrlConn) closeErr() error {
	if c.err != nil {
		return fmt.Errorf("Mirror Ctrl 连接已断开: %w", c.err)
	}
	return errors.New("Mirror Ctrl 连接已断开")
}

func (c *ctrlConn) expect(command uint16) (<-chan protocol.CtrlFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, c.closeErr()
	}
	ch := make(chan protocol.CtrlFrame, 1)
	c.waiters[command] = append(c.waiters[command], ch)
	return ch, nil
}

func (c *ctrlConn) sendRequest(cmd uint16, payload []byte, note string) error {
	raw, err := c.codec.EncodeRequest(cmd, payload)
	if err != nil {
		return err
	}
	return c.write(raw, cmd, len(payload), note)
}

func (c *ctrlConn) sendReply(cmd uint16, payload []byte, note string) error {
	raw, err := c.codec.EncodeReply(cmd, payload)
	if err != nil {
		return err
	}
	return c.write(raw, cmd, len(payload), note)
}

func (c *ctrlConn) write(raw []byte, cmd uint16, payloadLen int, note string) error {
	c.writeMu.Lock()
	_, err := c.conn.Write(raw)
	c.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("发送 %s 失败: %w", protocol.CtrlCommandName(cmd), err)
	}
	c.reporter.Framef(obs.Info, obs.TagCtrl, obs.DirTx, raw, "→ %s %dB%s",
		protocol.CtrlCommandName(cmd), payloadLen, note)
	return nil
}

func (c *ctrlConn) request(ctx context.Context, cmd uint16, payload []byte, replyCmd uint16, timeout time.Duration, note string) (protocol.CtrlFrame, error) {
	ch, err := c.expect(replyCmd)
	if err != nil {
		return protocol.CtrlFrame{}, err
	}
	if err := c.sendRequest(cmd, payload, note); err != nil {
		return protocol.CtrlFrame{}, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case reply, ok := <-ch:
		if !ok {
			return protocol.CtrlFrame{}, c.closeErr()
		}
		if protocol.IsCtrlError(reply.Command) {
			return reply, fmt.Errorf("手机端拒绝 %s：%s", protocol.CtrlCommandName(cmd), protocol.CtrlCommandName(reply.Command))
		}
		c.reporter.Framef(obs.Info, obs.TagCtrl, obs.DirRx, reply.Payload, "← %s %dB",
			protocol.CtrlCommandName(reply.Command), len(reply.Payload))
		return reply, nil
	case <-timer.C:
		return protocol.CtrlFrame{}, fmt.Errorf("等待 %s 超时（%s）", protocol.CtrlCommandName(replyCmd), timeout)
	case <-ctx.Done():
		return protocol.CtrlFrame{}, ctx.Err()
	}
}

func (c *ctrlConn) Close() { _ = c.conn.Close() }
