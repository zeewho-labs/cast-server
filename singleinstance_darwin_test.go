package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// holdLock 用另一个 fd 占住锁。flock 是按「打开文件描述」算的，各自 open 一次就会互相
// 冲突，所以同进程也能真实地演出「已经有一份在跑」，不需要拉起子进程。
func holdLock(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatalf("打开锁文件失败: %v", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		t.Fatalf("占锁失败: %v", err)
	}
	return file
}

func TestProbeLockFileFreeThenHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe.lock")

	if got := probeLockFile(path); got.state != lockStateFree {
		t.Fatalf("没人占时应为 free，得到 %v（err=%v）", got.state, got.err)
	}
	// 预检自己不能把锁留下，否则 Wails 随后那次 flock 会被自己人挡住。
	if got := probeLockFile(path); got.state != lockStateFree {
		t.Fatalf("预检之后锁必须已经放掉，得到 %v", got.state)
	}

	held := holdLock(t, path)
	defer held.Close()
	if got := probeLockFile(path); got.state != lockStateHeld {
		t.Fatalf("有人占着时应为 held，得到 %v（err=%v）", got.state, got.err)
	}
}

// 这条是单实例锁最要命的失败模式的回归测试：如果锁会残留，用户 kill -9 一次之后
// 就再也起不来了。flock 挂在打开文件描述上，进程消失（正常退出 / kill -9 / 崩溃）
// 时内核统一回收，等价于这里的 Close —— 文件还在，锁没了。
func TestProbeLockFileNoStaleLockAfterHolderDies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stale.lock")

	held := holdLock(t, path)
	if got := probeLockFile(path); got.state != lockStateHeld {
		t.Fatalf("占锁期间应为 held，得到 %v", got.state)
	}
	held.Close()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("锁文件本身应当还在（Wails 从不删它）: %v", err)
	}
	if got := probeLockFile(path); got.state != lockStateFree {
		t.Fatalf("持锁者消失后必须能重新拿到锁，得到 %v（err=%v）", got.state, got.err)
	}
}

func TestProbeLockFileUnusable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-such-dir", "x.lock")
	got := probeLockFile(path)
	if got.state != lockStateUnusable {
		t.Fatalf("路径不可用时应为 unusable，得到 %v", got.state)
	}
	if got.err == nil || got.path != path {
		t.Fatalf("要把路径与原因带出去，得到 path=%q err=%v", got.path, got.err)
	}
}
