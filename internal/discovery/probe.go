package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// 默认探测参数。
const (
	// DefaultProbeTimeout 比车端自己的 3s 连接超时短得多：我们只是探活，
	// 不可达的候选没必要等满。
	DefaultProbeTimeout = 600 * time.Millisecond
	// DefaultProbeConcurrency 限制同时在飞的拨号数，避免一次打开几十个 socket。
	DefaultProbeConcurrency = 16
)

// ProbeOptions 控制一轮探针探测。
type ProbeOptions struct {
	// PhoneType 必须是车端认识的值（Android / iOS），否则车机会回 status=false。
	PhoneType   string
	PackageName string
	// PortFrom / PortCount 是探测的端口区间。车机 bind 探针口失败会 +1 重试、
	// 最多 10 次（docs/01easyconn_cast/03-线协议速查.md §1），所以默认要覆盖
	// 10930..10939，不能只探 10930。单测通过这两个字段注入自定义区间。
	PortFrom  int
	PortCount int
	Timeout   time.Duration
	// Concurrency 是候选×端口维度的并发上限。
	Concurrency int
}

func (o ProbeOptions) withDefaults() ProbeOptions {
	if o.PhoneType == "" {
		o.PhoneType = "Android"
	}
	if o.PackageName == "" {
		o.PackageName = "com.cfmoto"
	}
	if o.PortFrom <= 0 {
		o.PortFrom = int(protocol.ProbePort)
	}
	if o.PortCount <= 0 {
		o.PortCount = protocol.ProbeBindRetries
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultProbeTimeout
	}
	if o.Concurrency <= 0 {
		o.Concurrency = DefaultProbeConcurrency
	}
	return o
}

// PortRange 返回本轮覆盖的端口闭区间。
func (o ProbeOptions) PortRange() (int, int) {
	o = o.withDefaults()
	return o.PortFrom, o.PortFrom + o.PortCount - 1
}

// ProbeCandidates 并发探测一组候选地址，每个候选返回一条结论。
//
// 结果顺序与入参一致，方便 UI 稳定渲染。
func ProbeCandidates(ctx context.Context, candidates []session.ProbeCandidate, opts ProbeOptions) []session.ProbeResult {
	opts = opts.withDefaults()
	results := make([]session.ProbeResult, len(candidates))
	if len(candidates) == 0 {
		return results
	}

	// 令牌桶跨候选共享：候选少但端口多时也能并发起来。
	tokens := make(chan struct{}, opts.Concurrency)
	var wg sync.WaitGroup
	for i, candidate := range candidates {
		wg.Add(1)
		go func(index int, candidate session.ProbeCandidate) {
			defer wg.Done()
			results[index] = probeCandidate(ctx, candidate, opts, tokens)
		}(i, candidate)
	}
	wg.Wait()
	return results
}

// probeCandidate 并发试该候选的整个端口区间，返回其中一个命中。
//
// 为什么并发而不是顺序：顺序走完 10 个端口，一个不可达的候选要等 10×超时
// （600ms × 10 = 6s），而「打开 app 就自动发现」不能等这么久。同一台主机上并发
// 10 个 SYN 是很小的量，和「扫整个 /24 网段」不是一个量级，仍然只探候选网关。
//
// 一旦有命中就取消该候选剩余的探测。真车只 bind 区间里的一个端口，所以正常情况下
// 最多一个命中；多个端口同时应答时取已完成结果里端口号最小的那个。
func probeCandidate(ctx context.Context, candidate session.ProbeCandidate, opts ProbeOptions, tokens chan struct{}) session.ProbeResult {
	result := session.ProbeResult{
		IP:     candidate.IP,
		Source: candidate.Source,
		Iface:  candidate.Iface,
		At:     time.Now().UnixMilli(),
	}
	if ctx.Err() != nil {
		result.Error = "已取消"
		return result
	}

	candidateCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	outcomes := make([]outcome, 0, opts.PortCount)
	var mu sync.Mutex
	var wg sync.WaitGroup

	for offset := 0; offset < opts.PortCount; offset++ {
		port := opts.PortFrom + offset
		if port > 65535 {
			break
		}
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			select {
			case tokens <- struct{}{}:
			case <-candidateCtx.Done():
				return
			}
			defer func() { <-tokens }()
			if candidateCtx.Err() != nil {
				return
			}
			hit, err := probeOne(candidateCtx, candidate.IP, port, opts)
			mu.Lock()
			outcomes = append(outcomes, outcome{port: port, hit: hit, err: err})
			mu.Unlock()
			if err == nil {
				// 命中了就别让同候选的其它端口继续占网络。
				cancel()
			}
		}(port)
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	result.PortsTried = len(outcomes)

	best := -1
	var lastErr error
	for _, item := range outcomes {
		if item.err != nil {
			lastErr = item.err
			continue
		}
		if best < 0 || item.port < best {
			best = item.port
			result.Hit = true
			result.Port = item.port
			result.RTTMs = item.hit.rttMs
			result.Status = item.hit.status
			result.Reserved = item.hit.reserved
			result.ACKPayload = item.hit.payload
			result.At = time.Now().UnixMilli()
		}
	}
	if result.Hit {
		return result
	}
	if ctx.Err() != nil {
		result.Error = "已取消"
		return result
	}
	result.Error = summarizeFailures(outcomes, lastErr)
	return result
}

// summarizeFailures 把一堆端口的失败原因压成一句确定的话。
//
// 并发探测下「最后一个错误」是随机的（取决于哪个 goroutine 先返回），直接展示会让
// UI 每轮显示不同的端口号。这里按原因归类、取最多的那类，结果稳定且更有信息量。
func summarizeFailures(outcomes []outcome, fallback error) string {
	if len(outcomes) == 0 {
		if fallback != nil {
			return fallback.Error()
		}
		return "未命中"
	}
	counts := map[string]int{}
	for _, item := range outcomes {
		if item.err == nil {
			continue
		}
		counts[classifyFailure(item.err)]++
	}
	if len(counts) == 0 {
		return "未命中"
	}
	// 按「出现次数降序、名称升序」取头一个，保证同样的输入总给同样的输出。
	kinds := make([]string, 0, len(counts))
	for kind := range counts {
		kinds = append(kinds, kind)
	}
	sort.Slice(kinds, func(i, j int) bool {
		if counts[kinds[i]] != counts[kinds[j]] {
			return counts[kinds[i]] > counts[kinds[j]]
		}
		return kinds[i] < kinds[j]
	})
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, fmt.Sprintf("%s×%d", kind, counts[kind]))
	}
	return strings.Join(parts, " / ")
}

func classifyFailure(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "已取消"):
		return "已取消"
	case strings.Contains(text, "超时"):
		return "超时"
	case strings.Contains(text, "refused"):
		return "端口关闭"
	case strings.Contains(text, "no route"), strings.Contains(text, "unreachable"):
		return "网络不可达"
	case strings.Contains(text, "不是合法 PXC 帧"):
		return "回包不是 PXC 帧"
	case strings.Contains(text, "而不是探针 ACK"):
		return "命令字不对"
	default:
		return "其它错误"
	}
}

type probeHit struct {
	rttMs    int64
	status   string
	reserved uint32
	payload  string
}

type outcome struct {
	port int
	hit  probeHit
	err  error
}

// probeOne 对单个 ip:port 做完整的探针握手。
//
// 判定标准是**握手成功**而不是端口开放：必须收到命令字 0x70000011、且 16 字节头的
// magic（type ^ length）校验通过的 PXC 帧。只看 TCP 连得上会把路由器管理端口、
// 代理、随便一个监听服务都误判成车机。
func probeOne(ctx context.Context, ip string, port int, opts ProbeOptions) (probeHit, error) {
	addr := net.JoinHostPort(ip, strconv.Itoa(port))
	start := time.Now()

	dialer := net.Dialer{Timeout: opts.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return probeHit{}, fmt.Errorf("%s 连接失败: %w", addr, unwrapNetError(err))
	}
	defer conn.Close()
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	// 整个握手（含读应答）共用一个截止时间：探活不值得为单个候选等两倍超时。
	deadline := start.Add(opts.Timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	// DialContext 之后 ctx 不再管 Read；取消时把 deadline 拨到过去，
	// 让阻塞中的 Read 立刻返回，否则用户点停止要等满一个超时。
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-finished:
		}
	}()

	frame, err := protocol.NewPXCJSON(protocol.CmdProbe, 0, protocol.ProbeRequest{
		PhoneType:   opts.PhoneType,
		PackageName: opts.PackageName,
	})
	if err != nil {
		return probeHit{}, err
	}
	if _, err := conn.Write(frame.Encode()); err != nil {
		return probeHit{}, fmt.Errorf("%s 发探针失败: %w", addr, unwrapNetError(err))
	}

	framer := protocol.NewPXCFramer(64 << 10)
	buf := make([]byte, 2048)
	for {
		n, readErr := conn.Read(buf)
		if n > 0 {
			framer.Feed(buf[:n])
			for {
				reply, ok, ferr := framer.Next()
				if ferr != nil {
					// 能连上但吐的不是合法 PXC 帧：这不是车机。
					return probeHit{}, fmt.Errorf("%s 回包不是合法 PXC 帧: %w", addr, ferr)
				}
				if !ok {
					break
				}
				if reply.Command != protocol.CmdProbeReply {
					return probeHit{}, fmt.Errorf("%s 回了 %s 而不是探针 ACK",
						addr, protocol.PXCCommandName(reply.Command))
				}
				hit := probeHit{
					rttMs:    time.Since(start).Milliseconds(),
					reserved: reply.Reserved,
					payload:  string(reply.Payload),
				}
				var status protocol.ProbeReply
				if err := reply.DecodeJSON(&status); err == nil {
					hit.status = status.Status
				}
				return hit, nil
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return probeHit{}, fmt.Errorf("%s 探测已取消", addr)
			}
			return probeHit{}, fmt.Errorf("%s 未收到探针 ACK: %w", addr, unwrapNetError(readErr))
		}
	}
}

// unwrapNetError 把 net 包冗长的错误压成一句人能读的话。
func unwrapNetError(err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return errors.New("超时")
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Err != nil {
		return opErr.Err
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("已取消")
	}
	return err
}
