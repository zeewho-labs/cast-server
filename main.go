package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	// 终端里 Ctrl+C / kill 也要走同一条收尾路径，见 lifecycle.watchSignals。
	app.life.watchSignals()

	// 单实例决策必须赶在 wails.Run 之前：拿不到锁的那份实例是在 Run 里静默退出的
	// （darwin: os.Exit(0)），之后再想说什么都来不及。见 singleinstance.go。
	plan := planSingleInstance(os.Getenv(envAllowMulti), probeSingleInstance(singleInstanceUniqueID))
	if plan.notice != "" {
		if plan.inWindow {
			// 保护没生效却照常启动：这句话得同时留在窗口里，双击 .app 启动的人看不到终端。
			app.warnf("%s", plan.notice)
		} else {
			// 这份实例马上就要被 Wails 静默 os.Exit(0) 掉，窗口都不会有，只剩 stderr。
			fmt.Fprintln(os.Stderr, "[zeeho-cast-server] "+plan.notice)
		}
	}

	err := wails.Run(&options.App{
		Title:     "ZEEHO Cast Server — EasyConnection 投屏协议测试台",
		Width:     1440,
		Height:    960,
		MinWidth:  1120,
		MinHeight: 720,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 9, G: 11, B: 15, A: 1},
		// 关窗口 = 退出。这个工具的全部价值是那几个监听端口，留一个没有窗口的进程
		// 在后台占着 10930 是最坏的结果：下一次启动会静默顺延到 10931，而手机还在
		// 按 10930 探。macOS 上 Wails 默认就是 false，这里写出来是因为它是这个
		// 工具的正确性前提，不该被后来人当成一个可以随手打开的开关。
		HideWindowOnClose: false,
		OnStartup:         app.startup,
		// OnBeforeClose 排在主循环退出之前，是「关窗口一定释放端口」的保证；
		// OnShutdown 只是正常路径的兜底。两者都调 lifecycle，只会收尾一次。
		OnBeforeClose: app.beforeClose,
		OnShutdown:    app.shutdown,
		// 锁的释放不需要与 lifecycle 的收尾配合：macOS 上锁是 flock，内核在进程消失时
		// 自动放（kill -9、崩溃都算，已实测）；Windows 上是命名互斥量，句柄随进程一起
		// 关。也就是说不存在「退出了但锁还在」，反过来也不能靠提前解锁来抢时间。
		SingleInstanceLock: app.newSingleInstanceLock(plan),
		Bind: []any{
			app,
		},
		Mac: &mac.Options{
			TitleBar: mac.TitleBarHiddenInset(),
			About: &mac.AboutInfo{
				Title:   "ZEEHO Cast Server",
				Message: "EasyConnection / ZEEHO 投屏协议测试服务端（车机模拟器）",
			},
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
		},
	})
	if err != nil {
		println("启动失败:", err.Error())
	}
}
