package hu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"syscall"
	"time"

	"zeeho-cast-server/internal/obs"
)

// dial 连手机的某一个口，遇到**瞬时**失败时按配置重试几次。
//
// 为什么要重试：真机联调里最常见的一次失败是 EHOSTUNREACH（no route to host）。
// 本机实测过：出错前后 ping 全通、arp -n 解得出 MAC、route 走 en1 直连，连续 21 秒
// 每秒 nc 一次 10922 有 20/20 成功；但设备空闲一段时间后的**第一次**连接会立刻拿到
// EHOSTUNREACH —— 秒失败、根本没进 TCP 重传。原因是 iPhone 在 Wi-Fi 省电模式下不一定
// 及时应答 ARP，macOS 解不出 MAC 就直接返回错误；而这第一个 ARP 请求本身会触发解析，
// 紧接着再试一次通常就通了。真车环境下手机同样可能刚从省电态醒来，所以这不是本机特例。
func (s *Simulator) dial(ctx context.Context, host string, port int, label string) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: time.Duration(s.cfg.ConnectTimeoutMs) * time.Millisecond}
	// 显式钉住源地址（dialBindHost）时不让内核按路由表挑：Clash TUN 抢了默认路由的
	// 机器上，那一挑给出的是隧道地址，包发出去就回不来。见 bind.go。
	dialer.LocalAddr = s.dialLocalAddr(host)
	attempts := s.cfg.DialAttempts
	if attempts < 1 {
		attempts = 1
	}
	delay := time.Duration(s.cfg.DialRetryDelayMs) * time.Millisecond

	var lastErr error
	for attempt := 1; ; attempt++ {
		// ctx 取消是退出信号，必须立刻回，不能被重试吞掉。
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetNoDelay(true)
			}
			if attempt > 1 {
				s.reporter.Logf(obs.Info, obs.TagSys, "%s 第 %d 次尝试连上 %s（前 %d 次是瞬时错误）",
					label, attempt, addr, attempt-1)
			}
			s.reporter.Logf(obs.Info, obs.TagSys, "%s 已连接 %s（本地 %s）", label, addr, conn.LocalAddr())
			s.addPeer(label, conn)
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt >= attempts || !isTransientDialError(err) {
			break
		}
		s.reporter.Logf(obs.Warn, obs.TagSys, "连接 %s %s 第 %d 次失败: %v；%s 后重试（还剩 %d 次）",
			label, addr, attempt, err, delay, attempts-attempt)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// 重试耗尽后给一句能照做的话：光说「连不上手机」对用户没有指导价值。
	if advice := dialAdvice(lastErr); advice != "" {
		s.reporter.Logf(obs.Warn, obs.TagProbe, "连 %s 试了 %d 次都没通 —— %s", addr, attempts, advice)
	}
	return nil, unreachableError{host: host, err: fmt.Errorf("连接 %s %s 失败: %w", label, addr, lastErr)}
}

// isTransientDialError 判断一次 dial 失败值不值得马上再试一次。
//
// 只认三类：目标暂时不可达（ARP 还没解出来）、对端还没起监听（App 刚重启）、以及
// 连接超时。其余（配置错、地址非法、DNS 失败之类）重试只是把同一个错误再拿一遍。
// 判定一律用 errors.Is + 类型化的 errno / net.Error，不匹配错误字符串。
func isTransientDialError(err error) bool {
	if err == nil {
		return false
	}
	// ctx 取消/超时是「别再试了」的指令，不是网络抖动。注意它也满足 net.Error.Timeout()，
	// 所以必须排在下面的超时判定之前。
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if matchErrno(err, hostUnreachableErrnos) ||
		matchErrno(err, connRefusedErrnos) ||
		matchErrno(err, timedOutErrnos) {
		return true
	}
	// net.Dialer.Timeout 到点返回的是 os.ErrDeadlineExceeded 而不是 ETIMEDOUT，
	// 底层可能压根没有 errno，只能靠 net.Error 的通用判定。
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// dialAdvice 把一类 dial 失败翻成一句用户能照做的话，空串表示没什么可建议的。
func dialAdvice(err error) string {
	switch {
	case err == nil:
		return ""
	case matchErrno(err, hostUnreachableErrnos):
		return "系统连 MAC 地址都没解出来（ARP 无应答就立刻报 no route to host）：" +
			"手机很可能已锁屏或进了 Wi-Fi 省电。把 App 切回前台、屏幕保持点亮，再让它重新探一次探针口"
	case matchErrno(err, connRefusedErrnos):
		return "手机在线但这个口上没人监听：确认 App 在前台且投屏功能已打开（它退到后台会关掉监听），再重新探一次"
	case isTransientDialError(err):
		return "一直没有回应：确认手机和本机在同一个二层网络（同一 Wi-Fi / 车机热点、没开 AP 隔离），路由器的客户端隔离会让包有去无回"
	default:
		return ""
	}
}

// matchErrno 按类型比对 errno，避免匹配错误字符串（错误串还会被系统语言影响）。
func matchErrno(err error, errnos []syscall.Errno) bool {
	for _, errno := range errnos {
		if errors.Is(err, errno) {
			return true
		}
	}
	return false
}
