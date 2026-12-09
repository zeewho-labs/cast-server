//go:build !windows

package hu

import "syscall"

// POSIX 平台的瞬时 dial 错误。按组分开是因为给用户的建议不同：不可达要去唤醒手机，
// 被拒是对端没监听。
var (
	hostUnreachableErrnos = []syscall.Errno{syscall.EHOSTUNREACH, syscall.ENETUNREACH}
	connRefusedErrnos     = []syscall.Errno{syscall.ECONNREFUSED}
	timedOutErrnos        = []syscall.Errno{syscall.ETIMEDOUT}
)
