package main

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 关窗口那条路径会先进 OnBeforeClose、再进 OnShutdown，SIGTERM 时 Wails 自己也会
// 再触一次 frontend.Quit。收尾里有 close(chan) 这种只能做一次的动作，跑第二遍就是
// panic，所以「无论被调几次、几个协程同时调，都只收尾一次」是硬要求。
func TestShutdownRunsTeardownOnceAcrossPaths(t *testing.T) {
	var calls atomic.Int32
	life := newLifecycle(func() { calls.Add(1) }, time.Second, func(int) {
		t.Fatal("干净收尾不该走强制退出")
	}, func(string, ...any) {})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !life.shutdown() {
				t.Error("收尾很快，shutdown 应该返回 true")
			}
		}()
	}
	wg.Wait()
	// 串行再来一次：OnShutdown 总是排在 OnBeforeClose 之后。
	if !life.shutdown() {
		t.Fatal("第二次 shutdown 也该报告干净收尾")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("收尾执行了 %d 次，只该执行 1 次", got)
	}
}

// 一条读阻塞的连接不能让进程永远退不掉：那意味着 10930 这些口一直被占着，
// 下一次启动会静默顺延到 10931，而手机还在按 10930 探。
func TestShutdownForceExitsWhenTeardownHangs(t *testing.T) {
	release := make(chan struct{})
	defer close(release)

	var codes []int
	var mu sync.Mutex
	var logged int
	life := newLifecycle(func() { <-release }, 20*time.Millisecond, func(code int) {
		mu.Lock()
		codes = append(codes, code)
		mu.Unlock()
	}, func(string, ...any) {
		mu.Lock()
		logged++
		mu.Unlock()
	})

	if life.shutdown() {
		t.Fatal("收尾没结束，shutdown 不该报告干净收尾")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(codes) != 1 || codes[0] != exitCodeStuckTeardown {
		t.Fatalf("强制退出码 = %v，期望 [%d]", codes, exitCodeStuckTeardown)
	}
	if logged == 0 {
		t.Fatal("强制退出必须留下一行说明，否则用户只看到进程凭空消失")
	}
}

// 收尾干净但主循环没返回时也得退：macOS 的 [NSApp stop:] 要等下一个事件才生效，
// 关掉窗口后可能一个事件都不来。
func TestExitAfterQuitsWhenMainLoopStays(t *testing.T) {
	done := make(chan int, 1)
	life := newLifecycle(func() {}, time.Second, func(code int) { done <- code }, func(string, ...any) {})

	life.exitAfter(5 * time.Millisecond)
	select {
	case code := <-done:
		if code != exitCodeStuckLoop {
			t.Fatalf("退出码 = %d，期望 %d", code, exitCodeStuckLoop)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("主循环没退出时 exitAfter 必须自己结束进程")
	}
}
