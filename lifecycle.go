package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// 退出路径的两个时限。
const (
	// gracefulStopTimeout 是「停引擎」这一步的硬上限。
	//
	// 正常情况下收尾是毫秒级的（listener 关掉、连接主动 Close、码流 flush），
	// 但它毕竟要等角色协程收工：hu.Stop 等 <-finished、phone.Stop 等 wg.Wait，
	// 一条读阻塞就能让进程永远退不掉、端口永远不放。宁可超时强退，也不能赖着端口 ——
	// 残留进程的代价见 README §5.4：下一次启动会被自己顶到 10931 上去。
	//
	// Windows 上 OnBeforeClose 跑在窗口消息线程上，这段时间窗口是不响应的，
	// 所以上限不能定得太宽松。
	gracefulStopTimeout = 5 * time.Second
	// exitGrace 是收尾干净之后，还允许 Wails 自己走完退出流程的时间。见 exitAfter。
	exitGrace = 3 * time.Second
)

// 强制退出用的退出码，便于事后从日志/shell 里分辨是哪条路径退的。
const (
	exitCodeStuckTeardown = 3   // 收尾自己超时了，端口可能还没全放
	exitCodeStuckLoop     = 0   // 收尾干净，只是 Wails 主循环没按时返回
	exitCodeSignalRepeat  = 130 // 用户连按两次 Ctrl+C，不等收尾了
)

// lifecycle 把四条退出路径（关窗口 / Cmd+Q / SIGINT / SIGTERM）收敛成同一次收尾。
//
// 为什么要收敛：Wails 的 OnBeforeClose 与 OnShutdown 在同一次退出里可能都会被调到，
// 而收尾动作里有 close(chan) 这种只能做一次的操作，跑第二遍直接 panic。
type lifecycle struct {
	// stop 是真正的收尾动作，只会被执行一次。
	stop    func()
	timeout time.Duration
	// exit 与 logf 由宿主注入，测试里换成假的，这样超时/强退这两条分支也能测。
	exit func(code int)
	logf func(format string, args ...any)

	once sync.Once
	done chan struct{}
}

func newLifecycle(stop func(), timeout time.Duration, exit func(int), logf func(string, ...any)) *lifecycle {
	return &lifecycle{stop: stop, timeout: timeout, exit: exit, logf: logf, done: make(chan struct{})}
}

// shutdown 触发收尾并等它结束，最多等 timeout。返回 true 表示在时限内干净收尾。
//
// 并发/重复调用都只会真的收尾一次，后来的调用等的是同一个结果 —— 关窗口那条路径
// 会先进 OnBeforeClose、再进 OnShutdown，两次都得能安全地调。
func (l *lifecycle) shutdown() bool {
	l.once.Do(func() {
		go func() {
			defer close(l.done)
			l.stop()
		}()
	})
	timer := time.NewTimer(l.timeout)
	defer timer.Stop()
	select {
	case <-l.done:
		return true
	case <-timer.C:
		l.logf("收尾超过 %s 还没结束（很可能是某条连接读阻塞），强制退出进程以释放监听端口", l.timeout)
		l.exit(exitCodeStuckTeardown)
		return false
	}
}

// exitAfter 给 Wails 一点时间自己走完退出流程，超时就自己退。
//
// macOS 上关窗口最终落到 [NSApp stop:]，而 Cocoa 只在**处理完下一个事件之后**才检查
// 这个停止标志：窗口已经关了、app 又在后台时可能一个事件都不来，[NSApp run] 就迟迟
// 不返回，进程连着 Dock 图标一起赖在那里。收尾已经做完（端口都放了），剩下这个空壳没
// 有任何价值，只会让下一次「是不是还有残留进程」的排查更费劲。
func (l *lifecycle) exitAfter(d time.Duration) {
	time.AfterFunc(d, func() {
		l.logf("收尾已完成但主循环 %s 没有退出（Cocoa 的 [NSApp stop:] 在等下一个事件），直接退出进程", d)
		l.exit(exitCodeStuckLoop)
	})
}

// watchSignals 让 SIGINT/SIGTERM 走与关窗口完全相同的收尾路径。
//
// Wails 自己也 hook 了这两个信号，但它只是请 Cocoa/WinAPI 退出（frontend.Quit），
// 引擎停不停要看主循环什么时候真的返回。监听端口是本进程自己开的，得自己确定性地关掉
// 再退 —— cmd/serve 的 Ctrl+C 就是这个语义，两个前端保持一致。
func (l *lifecycle) watchSignals() {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-signals
		l.logf("收到信号 %s，正在停止会话并释放监听端口…", sig)
		// 再按一次就别等了：收尾最多 5s，但用户按第二次的意思就是「立刻」。
		go func() {
			<-signals
			l.exit(exitCodeSignalRepeat)
		}()
		l.shutdown()
		l.exit(0)
	}()
}
