//go:build !darwin

package main

// probeSingleInstance 在非 macOS 平台上不做预检。
//
// Windows 版 Wails 用的是命名互斥量（CreateMutex）+ 一个隐藏消息窗口，互斥量没有
// 「只看不占」的检查方式，而且它那条路径本身是 fail-open 的：互斥量已存在但找不到
// 那个消息窗口时，Wails 会照常启动新实例，不存在把人挡在门外的情况，也就没什么
// 需要预检来兜底的。Linux 走 session dbus，同样是失败即放行。
func probeSingleInstance(string) lockProbe {
	return lockProbe{state: lockStateUnknown}
}
