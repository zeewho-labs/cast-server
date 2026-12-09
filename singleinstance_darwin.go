package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// probeSingleInstance 复刻 Wails 在 macOS 上的锁实现，先旁观一眼再把活交给它。
//
// Wails 的做法（internal/frontend/desktop/darwin/single_instance.go）是在临时目录里
// 建 <UniqueId>.lock 并 flock(LOCK_EX|LOCK_NB)；拿不到锁就发一条 NSDistributedNotification
// 给第一份实例，然后 os.Exit(0)。问题在于**打不开文件**（权限、目录不可写…）走的是
// 同一条分支：也会静默退出，用户只看到「点了没反应」。所以这里先自己开一次、锁一次、
// 立刻放掉，把「有人占着」和「锁本身坏了」区分开，再决定要不要把锁交给 Wails。
//
// 这段预检不承担互斥职责，真正持锁到进程结束的是 Wails —— 它 flock 成功后把 *os.File
// 一直存在 Frontend 上，从不主动 Close。所以这里的开-锁-关是安全的，中间那点空窗期
// 也无所谓：谁在这段时间抢先启动，最终仍由 Wails 那次 flock 裁决。
func probeSingleInstance(uniqueID string) lockProbe {
	// Wails 用的是 NSTemporaryDirectory()，非沙箱进程下它等于 confstr(_CS_DARWIN_USER_TEMP_DIR)，
	// 也就是 launchd 给每个用户设的 $TMPDIR —— 与 Go 的 os.TempDir() 同一个目录
	// （已实测 `getconf DARWIN_USER_TEMP_DIR` == $TMPDIR）。万一将来对不上，最坏结果
	// 只是这里的提示语不准，互斥本身不受影响。
	return probeLockFile(filepath.Join(os.TempDir(), uniqueID+".lock"))
}

func probeLockFile(path string) lockProbe {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return lockProbe{state: lockStateUnusable, path: path, err: err}
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		// EWOULDBLOCK 才是「有人正占着」，别的错（比如文件系统不支持 flock）
		// 说明这把锁靠不住，按坏了处理，否则会把用户挡在门外。
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return lockProbe{state: lockStateHeld, path: path}
		}
		return lockProbe{state: lockStateUnusable, path: path, err: err}
	}
	return lockProbe{state: lockStateFree, path: path}
}
