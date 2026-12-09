package discovery

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// fakeVehicle 在本机随机端口上按协议应答探针，等价于真车的 10930。
// 用 internal/protocol 自己编解码，不引 hu 包，避免测试依赖角色实现。
type fakeVehicle struct {
	listener net.Listener
	// replyCommand 允许伪造成「端口开着但不回 0x70000011」的假目标。
	replyCommand uint32
	silent       bool
	garbage      bool
	delay        time.Duration
	wg           sync.WaitGroup
}

func startFakeVehicle(t *testing.T, tweak func(*fakeVehicle)) *fakeVehicle {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("起假车机失败: %v", err)
	}
	vehicle := &fakeVehicle{listener: listener, replyCommand: protocol.CmdProbeReply}
	if tweak != nil {
		tweak(vehicle)
	}
	vehicle.wg.Add(1)
	go vehicle.serve()
	t.Cleanup(func() {
		_ = listener.Close()
		vehicle.wg.Wait()
	})
	return vehicle
}

func (v *fakeVehicle) port() int { return v.listener.Addr().(*net.TCPAddr).Port }

func (v *fakeVehicle) serve() {
	defer v.wg.Done()
	for {
		conn, err := v.listener.Accept()
		if err != nil {
			return
		}
		v.wg.Add(1)
		go func() {
			defer v.wg.Done()
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			framer := protocol.NewPXCFramer(64 << 10)
			buf := make([]byte, 1024)
			for {
				n, err := conn.Read(buf)
				if n > 0 {
					framer.Feed(buf[:n])
					frame, ok, ferr := framer.Next()
					if ferr != nil || !ok {
						if ferr != nil {
							return
						}
						continue
					}
					if v.delay > 0 {
						time.Sleep(v.delay)
					}
					if v.silent {
						// 端口开着、收下探针但什么都不回：模拟被防火墙吞掉应答的中间设备。
						continue
					}
					if v.garbage {
						_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
						return
					}
					reply, _ := protocol.NewPXCJSON(v.replyCommand, frame.Reserved,
						protocol.ProbeReply{Status: "true"})
					_, _ = conn.Write(reply.Encode())
					return
				}
				if err != nil {
					return
				}
			}
		}()
	}
}

// singlePortOpts 把探测区间收窄到假车机那一个端口。
// 真机要探 10930..10939（车端 bind 失败会 +1 最多 10 次），单测靠注入区间避免打真端口。
func singlePortOpts(port int) ProbeOptions {
	return ProbeOptions{
		PortFrom:    port,
		PortCount:   1,
		Timeout:     500 * time.Millisecond,
		Concurrency: 4,
	}
}

func loopbackCandidate() session.ProbeCandidate {
	return session.ProbeCandidate{IP: "127.0.0.1", Source: session.SourceManual}
}

func TestProbeHitsVehicleThatCompletesHandshake(t *testing.T) {
	vehicle := startFakeVehicle(t, nil)

	results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()},
		singlePortOpts(vehicle.port()))
	if len(results) != 1 {
		t.Fatalf("应返回 1 条结果，实际 %d", len(results))
	}
	result := results[0]
	if !result.Hit {
		t.Fatalf("应命中，实际未命中：%s", result.Error)
	}
	if result.Port != vehicle.port() {
		t.Fatalf("命中端口 %d，期望 %d", result.Port, vehicle.port())
	}
	if result.Status != "true" {
		t.Fatalf("status 应为 true，实际 %q", result.Status)
	}
	if result.ACKPayload == "" {
		t.Fatal("应记录 ACK 原文，供真机带额外信息时排查")
	}
	if result.PortsTried != 1 {
		t.Fatalf("只该试 1 个端口，实际 %d", result.PortsTried)
	}
	if result.RTTMs < 0 {
		t.Fatalf("RTT 不该为负: %d", result.RTTMs)
	}
}

// 判定必须基于探针握手而不是端口开放，否则路由器管理端口之类的会被误判成车机。
func TestProbeRejectsOpenPortWithoutProbeAck(t *testing.T) {
	cases := map[string]func(*fakeVehicle){
		"回错命令字":   func(v *fakeVehicle) { v.replyCommand = protocol.CmdHeartbeatReply },
		"收下但不回":   func(v *fakeVehicle) { v.silent = true },
		"回非PXC字节": func(v *fakeVehicle) { v.garbage = true },
	}
	for name, tweak := range cases {
		t.Run(name, func(t *testing.T) {
			vehicle := startFakeVehicle(t, tweak)
			results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()},
				singlePortOpts(vehicle.port()))
			if results[0].Hit {
				t.Fatalf("端口开放但没完成探针握手，不能算命中: %+v", results[0])
			}
			if results[0].Error == "" {
				t.Fatal("未命中必须带原因，UI 要显示")
			}
		})
	}
}

func TestProbeReportsTimeoutOnClosedPort(t *testing.T) {
	// 先占一个端口再放掉，拿到一个大概率没人监听的端口号。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占端口失败: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	start := time.Now()
	results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()},
		singlePortOpts(port))
	if results[0].Hit {
		t.Fatal("没人监听的端口不该命中")
	}
	if results[0].Error == "" {
		t.Fatal("应记录失败原因")
	}
	// 回环上的拒绝是立刻返回的，不该等满超时。
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("单个候选花了 %s，超时控制失效", elapsed)
	}
}

// 慢目标必须被超时切断，否则一轮扫描会被一个黑洞地址拖住。
func TestProbeTimesOutOnSlowTarget(t *testing.T) {
	vehicle := startFakeVehicle(t, func(v *fakeVehicle) { v.delay = 2 * time.Second })
	opts := singlePortOpts(vehicle.port())
	opts.Timeout = 200 * time.Millisecond

	start := time.Now()
	results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()}, opts)
	elapsed := time.Since(start)
	if results[0].Hit {
		t.Fatal("超时的目标不该命中")
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("超时未生效，耗时 %s", elapsed)
	}
	if !strings.Contains(results[0].Error, "超时") {
		t.Fatalf("错误应说明是超时，实际 %q", results[0].Error)
	}
}

func TestProbeIsCancellable(t *testing.T) {
	vehicle := startFakeVehicle(t, func(v *fakeVehicle) { v.delay = 3 * time.Second })
	opts := singlePortOpts(vehicle.port())
	opts.Timeout = 3 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	results := ProbeCandidates(ctx, []session.ProbeCandidate{loopbackCandidate()}, opts)
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("取消未及时生效，耗时 %s", elapsed)
	}
	if results[0].Hit {
		t.Fatal("被取消时不该命中")
	}
}

// 车机 bind 10930 失败会顺延，所以必须覆盖整个区间；同时一个候选的
// 10 个端口要并发探完，不能退化成 10×超时。
func TestProbeCoversWholePortRangeQuickly(t *testing.T) {
	vehicle := startFakeVehicle(t, nil)
	opts := ProbeOptions{
		// 把车机放在区间末尾：前 9 个端口都要落空，仍必须探到它。
		PortFrom:    vehicle.port() - protocol.ProbeBindRetries + 1,
		PortCount:   protocol.ProbeBindRetries,
		Timeout:     400 * time.Millisecond,
		Concurrency: DefaultProbeConcurrency,
	}
	start := time.Now()
	results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()}, opts)
	elapsed := time.Since(start)

	if !results[0].Hit {
		t.Fatalf("顺延到区间末尾的车机也要能探到：%s", results[0].Error)
	}
	if results[0].Port != vehicle.port() {
		t.Fatalf("命中端口 %d，期望 %d", results[0].Port, vehicle.port())
	}
	// 并发探测下总耗时应接近单次超时，而不是 10 倍。
	if elapsed > 4*opts.Timeout {
		t.Fatalf("一个候选耗时 %s，退化成顺序探测了", elapsed)
	}
}

// 区间里有多个端口都应答时，返回其中之一即可。
//
// 真车只会 bind 到区间里的一个端口，所以「多个命中」是构造出来的场景；
// 首个命中会取消同候选剩余探测，谁先返回就用谁，不保证一定是最小端口。
// 这里只锁定「必须命中，且命中的是确实在监听的端口」。
func TestProbeWithMultipleListenersReturnsOneOfThem(t *testing.T) {
	first := startFakeVehicle(t, nil)
	second := startFakeVehicle(t, nil)
	low, high := first.port(), second.port()
	if low > high {
		low, high = high, low
	}
	opts := ProbeOptions{
		PortFrom:    low,
		PortCount:   high - low + 1,
		Timeout:     400 * time.Millisecond,
		Concurrency: DefaultProbeConcurrency,
	}
	results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()}, opts)
	if !results[0].Hit {
		t.Fatalf("应命中：%s", results[0].Error)
	}
	if results[0].Port != first.port() && results[0].Port != second.port() {
		t.Fatalf("命中端口 %d 不属于任何一个假车机（%d / %d）",
			results[0].Port, first.port(), second.port())
	}
}

func TestProbeCandidatesPreservesOrderAndHandlesEmpty(t *testing.T) {
	if got := ProbeCandidates(context.Background(), nil, ProbeOptions{}); len(got) != 0 {
		t.Fatalf("空候选应返回空结果，实际 %d 条", len(got))
	}

	vehicle := startFakeVehicle(t, nil)
	candidates := []session.ProbeCandidate{
		{IP: "127.0.0.1", Source: session.SourceDefaultRoute},
		{IP: "127.0.0.1", Source: session.SourceSubnetGuess, Iface: "en0"},
	}
	results := ProbeCandidates(context.Background(), candidates, singlePortOpts(vehicle.port()))
	if len(results) != 2 {
		t.Fatalf("结果条数应与候选一致，实际 %d", len(results))
	}
	// 顺序要稳定，否则 UI 每轮重排会闪。
	if results[0].Source != session.SourceDefaultRoute || results[1].Source != session.SourceSubnetGuess {
		t.Fatalf("结果顺序与入参不一致: %+v", results)
	}
	if results[1].Iface != "en0" {
		t.Fatalf("候选的网卡名应带回结果: %+v", results[1])
	}
}

func TestProbeOptionsDefaultsCoverTenPorts(t *testing.T) {
	from, to := ProbeOptions{}.PortRange()
	// 车机 bind 10930 失败会 +1 最多 10 次，所以默认必须覆盖 10930..10939。
	if from != int(protocol.ProbePort) || to != int(protocol.ProbePort)+protocol.ProbeBindRetries-1 {
		t.Fatalf("默认端口区间 %d..%d，期望 %d..%d", from, to,
			protocol.ProbePort, int(protocol.ProbePort)+protocol.ProbeBindRetries-1)
	}
	opts := ProbeOptions{}.withDefaults()
	if opts.Timeout != DefaultProbeTimeout || opts.Concurrency != DefaultProbeConcurrency {
		t.Fatalf("默认超时/并发不对: %+v", opts)
	}
	if _, ok := protocol.TransportTypeForPhone(opts.PhoneType); !ok {
		t.Fatalf("默认 phoneType=%q 车端不认识，探针会被拒", opts.PhoneType)
	}
}

// 并发探测下「最后一个错误」是随机的，未命中原因必须归类汇总后才稳定。
func TestSummarizeFailuresIsDeterministicAndGrouped(t *testing.T) {
	outcomes := []outcome{
		{port: 10930, err: errors.New("10930 连接失败: 超时")},
		{port: 10931, err: errors.New("10931 连接失败: connect: connection refused")},
		{port: 10932, err: errors.New("10932 连接失败: 超时")},
		{port: 10933, err: errors.New("10933 连接失败: 超时")},
	}
	first := summarizeFailures(outcomes, nil)
	if first != "超时×3 / 端口关闭×1" {
		t.Fatalf("汇总结果不对: %q", first)
	}
	// 打乱顺序后结论必须一致，否则 UI 每轮都在变。
	shuffled := []outcome{outcomes[2], outcomes[0], outcomes[3], outcomes[1]}
	if second := summarizeFailures(shuffled, nil); second != first {
		t.Fatalf("汇总不稳定：%q vs %q", first, second)
	}
	if got := summarizeFailures(nil, errors.New("boom")); got != "boom" {
		t.Fatalf("没有 outcome 时应用兜底错误，实际 %q", got)
	}
	if got := summarizeFailures(nil, nil); got != "未命中" {
		t.Fatalf("什么都没有时应说未命中，实际 %q", got)
	}
}

func TestClassifyFailureCoversCommonCases(t *testing.T) {
	cases := map[string]string{
		"1.1.1.1:10930 连接失败: 超时":                          "超时",
		"1.1.1.1:10930 连接失败: connect: connection refused": "端口关闭",
		"1.1.1.1:10930 连接失败: no route to host":            "网络不可达",
		"1.1.1.1:10930 回包不是合法 PXC 帧: bad magic":           "回包不是 PXC 帧",
		"1.1.1.1:10930 回了 heartbeatAck 而不是探针 ACK":         "命令字不对",
		"1.1.1.1:10930 探测已取消":                             "已取消",
		"某种没见过的错误":                                        "其它错误",
	}
	for text, want := range cases {
		if got := classifyFailure(errors.New(text)); got != want {
			t.Fatalf("%q 归类为 %q，期望 %q", text, got, want)
		}
	}
}

func TestProbeMissReportsGroupedReason(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占端口失败: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	opts := ProbeOptions{PortFrom: port, PortCount: 3, Timeout: 200 * time.Millisecond}
	results := ProbeCandidates(context.Background(), []session.ProbeCandidate{loopbackCandidate()}, opts)
	if results[0].Hit {
		t.Fatal("没人监听不该命中")
	}
	// 回环上是 refused 而不是超时，原因里应体现这一点且带计数。
	if !strings.Contains(results[0].Error, "×") {
		t.Fatalf("未命中原因应带计数，实际 %q", results[0].Error)
	}
	if results[0].PortsTried != 3 {
		t.Fatalf("应试完 3 个端口，实际 %d", results[0].PortsTried)
	}
}

func TestUnwrapNetErrorCompressesTimeout(t *testing.T) {
	timeoutErr := &net.OpError{Op: "dial", Err: &timeoutError{}}
	if got := unwrapNetError(timeoutErr); got.Error() != "超时" {
		t.Fatalf("超时错误应压成「超时」，实际 %q", got)
	}
	if got := unwrapNetError(context.Canceled); got.Error() != "已取消" {
		t.Fatalf("取消错误应压成「已取消」，实际 %q", got)
	}
	plain := errors.New("boom")
	if got := unwrapNetError(plain); got != plain {
		t.Fatalf("普通错误应原样返回，实际 %v", got)
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }
