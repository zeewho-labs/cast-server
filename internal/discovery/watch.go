package discovery

import (
	"context"
	"time"
)

// DefaultWatchInterval 是网络快照轮询间隔。
const DefaultWatchInterval = 4 * time.Second

// Watcher 低频轮询网卡与默认网关快照，只在快照变化时回调。
//
// 跨平台监听网络变化事件要分别对接 SCNetworkReachability / NotifyIpInterfaceChange
// 这类平台 API（还得引 CGO 或 syscall 绑定），代价太大。这里退化成轮询指纹：
// 只有指纹真的变了才发探针，所以稳态下不会打网络，只是几秒一次读本地网卡表。
type Watcher struct {
	interval time.Duration
	onChange func(reason string)
}

// NewWatcher 创建网络变化观察器；interval <= 0 时用 DefaultWatchInterval。
func NewWatcher(interval time.Duration, onChange func(reason string)) *Watcher {
	if interval <= 0 {
		interval = DefaultWatchInterval
	}
	return &Watcher{interval: interval, onChange: onChange}
}

// Run 阻塞轮询直到 ctx 取消。第一次的指纹只做基线，不触发回调
// （启动时的首轮探测由调用方显式发起）。
func (w *Watcher) Run(ctx context.Context) {
	previous := NetFingerprint()
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		current := NetFingerprint()
		if current == previous {
			continue
		}
		previous = current
		if w.onChange != nil {
			w.onChange("网卡或默认网关发生变化")
		}
	}
}
