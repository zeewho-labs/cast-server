package main

import (
	"fmt"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// 为什么这个工具必须是单实例：车机角色要 bind 探针口 10930，bind 不上时按协议自动
// +1 顺延最多 10 次。于是「上一份没退干净」或者「手滑点了两次图标」会让新的这份静默
// 跑到 10931 上，而手机还在按 10930 探 —— 现象是「明明起来了却连不上」，最难查的那种。
// 与其事后告警，不如从根上不让第二份跑起来。
const (
	// singleInstanceUniqueID 同时是 macOS 上的锁文件名与跨实例通知名、Windows 上的
	// 命名互斥量与隐藏消息窗口名。改它等于换一把锁：改完之后新旧两份互相看不见，
	// 会同时跑起来，所以这个常量不该跟着版本号动。
	singleInstanceUniqueID = "com.zeeho.cast-server.single-instance"

	// envAllowMulti 是逃生开关。留它是因为单实例保护本身也可能出故障（见
	// lockStateUnusable），不能让用户被自己的工具锁在门外；另外偶尔确实需要
	// 两份跑不同端口变体做对拍。
	envAllowMulti = "ZEEHO_CAST_ALLOW_MULTI"
)

// lockState 是交给 Wails 之前对锁做的一次预检结果。
//
// 预检不是为了自己实现互斥（互斥由 Wails 负责，它才是真正持锁的那个），而是为了
// 补上 Wails 缺的那句话：它的第二实例路径是 os.Exit(0) 静默退出，从终端里看就是
// 「敲了命令什么都没发生」；锁文件打不开时走的还是同一条路，用户会以为程序坏了。
type lockState int

const (
	// lockStateFree 没人占，本次就是第一份。
	lockStateFree lockState = iota
	// lockStateHeld 已经有一份活着的实例持着锁。
	lockStateHeld
	// lockStateUnusable 锁文件本身有问题（目录不可写、权限不对等），
	// 这种情况下 Wails 会把本次启动当成第二实例直接静默退出。
	lockStateUnusable
	// lockStateUnknown 本平台不做预检（Windows 走命名互斥量，没有可以旁观的对象）。
	lockStateUnknown
)

// lockProbe 是预检结果，带上路径与错误，好让提示能直接告诉用户去删哪个文件。
type lockProbe struct {
	state lockState
	path  string
	err   error
}

// singleInstancePlan 是预检之后的决定。
type singleInstancePlan struct {
	// enable 决定要不要把 SingleInstanceLock 交给 Wails。
	enable bool
	// notice 是要说给用户听的话，空 = 没什么可说的。
	notice string
	// inWindow 表示这句话除了 stderr 还要进 UI 日志。
	// 只有「这份实例会有窗口、而保护没生效」时才需要 —— 第二份实例马上就退了，
	// 往它自己的日志缓冲里写没人看得到。
	inWindow bool
}

// planSingleInstance 把预检结果与逃生开关翻译成「启不启用锁 + 说什么」。
//
// 三条原则：
//   - 用户显式说了要多开，就听他的，但要把顺延的后果讲清楚；
//   - 锁坏了宁可放行也不能把人挡在门外 —— 被静默挡住的人只会以为程序坏了，
//     而多开的后果至少是看得见、且有告警的；
//   - 已经有一份在跑时，本次必然静默退出，所以话得在退出之前说完。
func planSingleInstance(allowMulti string, probe lockProbe) singleInstancePlan {
	if envAllowsMulti(allowMulti) {
		return singleInstancePlan{
			enable:   false,
			inWindow: true,
			notice: fmt.Sprintf("已按 %s=%s 关闭单实例保护：如果已经有一份在跑，这一份的探针口会静默顺延（10930 → 10931），"+
				"而手机还在按 10930 探，会表现为「起来了却连不上」。自己确认同时只有一份在收。", envAllowMulti, allowMulti),
		}
	}
	switch probe.state {
	case lockStateUnusable:
		return singleInstancePlan{
			enable:   false,
			inWindow: true,
			notice: fmt.Sprintf("单实例锁文件 %s 用不了（%v）：本次不启用单实例保护，请自己确认没有第二份在跑。"+
				"删掉这个文件、或修好它所在目录的权限即可恢复。", probe.path, probe.err),
		}
	case lockStateHeld:
		return singleInstancePlan{
			enable: true,
			notice: fmt.Sprintf("已经有一份 ZEEHO Cast Server 在运行：本次启动不会再占用任何端口，"+
				"只把那个窗口切到前台。真要开第二份（不推荐）：%s=1。", envAllowMulti),
		}
	default:
		return singleInstancePlan{enable: true}
	}
}

// envAllowsMulti 判断逃生开关有没有被打开。
//
// 除了标准的 1/true/yes，任何写了内容的值都算打开：这个开关是给「已经被挡住、
// 正着急」的人用的，此刻拼错一个词就还是进不去，比误开一次的代价大得多。
func envAllowsMulti(value string) bool {
	switch value {
	case "", "0", "false", "FALSE", "False", "no", "NO", "off", "OFF":
		return false
	default:
		return true
	}
}

// newSingleInstanceLock 按决定构造给 Wails 的选项；不启用时返回 nil。
func (a *App) newSingleInstanceLock(plan singleInstancePlan) *options.SingleInstanceLock {
	if !plan.enable {
		return nil
	}
	return &options.SingleInstanceLock{
		UniqueId:               singleInstanceUniqueID,
		OnSecondInstanceLaunch: a.onSecondInstanceLaunch,
	}
}

// onSecondInstanceLaunch 由**第一份**实例在「用户又启动了一次」时收到。
//
// 必须给反馈：第二份实例是静默 os.Exit(0) 的，如果这边什么都不做，用户看到的就是
// 「点了图标没反应」，接着他会去点第三次、或者怀疑程序挂了。把窗口抢到前台是最直白的
// 回答，再补一行 warn 日志说明为什么只有一个窗口 —— 光是窗口跳出来，用户未必知道
// 是自己刚才那一下带出来的。
func (a *App) onSecondInstanceLaunch(data options.SecondInstanceData) {
	// 日志先记：ctx 还没就绪时（窗口刚起来那一瞬）也要留下痕迹，
	// reporter 会把它存进历史缓冲，前端首屏回填时照样看得到。
	a.warnf("检测到又启动了一次（来自 %s），已切回这个窗口：同一时间只允许一份实例，否则第二份会把探针口顺延到 10931 上去",
		data.WorkingDirectory)
	if a.ctx == nil {
		return
	}
	// 三步缺一不可：窗口可能是最小化的（Unminimise）、app 可能被 Cmd+H 藏了（Show），
	// 剩下的情况是被别的窗口盖住（WindowShow → makeKeyAndOrderFront + 激活 app）。
	runtime.WindowUnminimise(a.ctx)
	runtime.Show(a.ctx)
	runtime.WindowShow(a.ctx)
}
