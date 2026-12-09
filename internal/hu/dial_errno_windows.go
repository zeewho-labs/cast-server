package hu

import "syscall"

// Winsock 的错误码另有一套编号，而 Windows 上的 syscall 包只导出了少数几个
// WSAE*（WSAEACCES / WSAENOPROTOOPT / WSAECONNABORTED / WSAECONNRESET），
// 没有 WSAEHOSTUNREACH、WSAECONNREFUSED，所以这里按 Winsock 官方编号自己声明。
// 注意 syscall.EHOSTUNREACH 在 Windows 上虽然编译得过，但它是 APPLICATION_ERROR
// 那套占位值，socket 返回的从来不是它 —— 只认它等于在 Windows 上白重试。
const (
	wsaeNetUnreach  syscall.Errno = 10051 // WSAENETUNREACH
	wsaeTimedOut    syscall.Errno = 10060 // WSAETIMEDOUT
	wsaeConnRefused syscall.Errno = 10061 // WSAECONNREFUSED
	wsaeHostUnreach syscall.Errno = 10065 // WSAEHOSTUNREACH
)

// 两套都列上：WSA 的是 socket 实际返回的，POSIX 名的那几个留给 Go 运行时已经
// 映射过的路径，多认一个不会误伤。
var (
	hostUnreachableErrnos = []syscall.Errno{
		wsaeHostUnreach, wsaeNetUnreach, syscall.EHOSTUNREACH, syscall.ENETUNREACH,
	}
	connRefusedErrnos = []syscall.Errno{wsaeConnRefused, syscall.ECONNREFUSED}
	timedOutErrnos    = []syscall.Errno{wsaeTimedOut, syscall.ETIMEDOUT}
)
