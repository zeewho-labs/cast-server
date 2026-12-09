package hu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/session"
)

// dialErr 造一个与真实 dial 失败同形的错误：net.OpError 包 os.SyscallError 包 errno。
func dialErr(errno error) error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)}
}

func TestIsTransientDialError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"EHOSTUNREACH（ARP 没解出来，秒失败）", dialErr(syscall.EHOSTUNREACH), true},
		{"ENETUNREACH", dialErr(syscall.ENETUNREACH), true},
		{"ECONNREFUSED（对端还没起监听）", dialErr(syscall.ECONNREFUSED), true},
		{"ETIMEDOUT", dialErr(syscall.ETIMEDOUT), true},
		{"dialer 超时（os.ErrDeadlineExceeded，没有 errno）",
			&net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}, true},
		{"ctx 取消：退出信号，不是网络抖动",
			&net.OpError{Op: "dial", Net: "tcp", Err: context.Canceled}, false},
		{"ctx 超时：同样不重试", fmt.Errorf("dial: %w", context.DeadlineExceeded), false},
		{"EINVAL 之类的配置错，重试只是再拿一遍同一个错", dialErr(syscall.EINVAL), false},
		{"普通错误", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientDialError(tc.err); got != tc.want {
				t.Fatalf("isTransientDialError(%v) = %v，期望 %v", tc.err, got, tc.want)
			}
		})
	}
}

// 建议语必须能区分「手机睡着了」和「手机在线但没监听」——这两种情况用户要做的事不一样。
func TestDialAdviceDistinguishesCauses(t *testing.T) {
	unreachable := dialAdvice(dialErr(syscall.EHOSTUNREACH))
	refused := dialAdvice(dialErr(syscall.ECONNREFUSED))
	if unreachable == "" || refused == "" {
		t.Fatalf("不可达/被拒都该给出可照做的建议: %q / %q", unreachable, refused)
	}
	if unreachable == refused {
		t.Fatalf("两种原因的建议不该一样: %q", unreachable)
	}
	if got := dialAdvice(errors.New("boom")); got != "" {
		t.Fatalf("说不出所以然时就别硬给建议: %q", got)
	}
}

func newDialSimulator(t *testing.T, sink *logSink, mutate func(*session.Config)) *Simulator {
	t.Helper()
	reporter := obs.New("sys")
	reporter.OnLog = sink.log
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.PhoneHost = ""
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg, Deps{Reporter: reporter})
}

// 「先拒绝、稍后才起监听」正是手机比车机晚一步醒过来的样子：dial 必须自己扛过去，
// 而不是把整场会话退回等探针、让用户再去手机上点一次。
func TestDialRetriesUntilPeerStartsListening(t *testing.T) {
	sink := &logSink{}
	sim := newDialSimulator(t, sink, func(cfg *session.Config) {
		cfg.DialAttempts = 4
		cfg.DialRetryDelayMs = 300
		cfg.ConnectTimeoutMs = 500
	})

	// 端口让系统分配（:0），绝不占用 10920–10939 那几个业务口。
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("借端口失败: %v", err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	type late struct {
		listener net.Listener
		err      error
	}
	ready := make(chan late, 1)
	go func() {
		// 等第一次失败的重试日志出现再补上监听，确保真的走过了重试分支。
		for i := 0; i < 400; i++ {
			if sink.find(obs.Warn, "后重试") {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		ready <- late{listener, err}
	}()

	conn, err := sim.dial(t.Context(), "127.0.0.1", port, "PXC")
	appeared := <-ready
	if appeared.listener != nil {
		defer appeared.listener.Close()
	}
	if appeared.err != nil {
		t.Skipf("端口 %d 被别的进程抢走，跳过: %v", port, appeared.err)
	}
	if err != nil {
		t.Fatalf("对端起来之后应该连上，实际 %v\n%s", err, sink.dump())
	}
	_ = conn.Close()

	if !sink.find(obs.Warn, "后重试") {
		t.Fatalf("重试要有日志说清第几次、什么错、还剩几次\n%s", sink.dump())
	}
	if !sink.find(obs.Info, "次尝试连上") {
		t.Fatalf("重试成功也要留一条，否则用户看不出中间发生过什么\n%s", sink.dump())
	}
}

// 停止会话时 ctx 一取消就得立刻返回：重试不能吞掉退出信号。
func TestDialReturnsImmediatelyWhenContextCanceled(t *testing.T) {
	sink := &logSink{}
	sim := newDialSimulator(t, sink, func(cfg *session.Config) {
		cfg.DialAttempts = 5
		cfg.DialRetryDelayMs = 5000
	})
	// 一个没人监听的端口：不取消 ctx 的话这里会重试 5 次、每次隔 5s。
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("借端口失败: %v", err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if _, err := sim.dial(ctx, "127.0.0.1", port, "PXC"); !errors.Is(err, context.Canceled) {
		t.Fatalf("应直接回 context.Canceled，实际 %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("取消后不该还在重试，耗时 %s", elapsed)
	}
	if sink.find(obs.Warn, "后重试") {
		t.Fatalf("取消后不该再打重试日志\n%s", sink.dump())
	}
}
