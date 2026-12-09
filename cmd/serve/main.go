// Command serve 是常驻的无 UI 接收端，用来把车机模拟器（或手机模拟器）挂在标准端口上
// 等真机连过来。GUI 只是同一个 engine 的另一个前端，这里不重复实现任何协议逻辑。
//
// 典型用法（Mac 当车机、iPhone 来连）：
//
//	go run ./cmd/serve -role hu
//	# 或用编译好的二进制
//	go build -o bin/zeeho-serve ./cmd/serve && ./bin/zeeho-serve -role hu
//
// 然后在 iPhone 客户端里填这台 Mac 的 IP + 端口 10930，车机会从探针入站连接学到
// 手机地址并回连它的 10922/10921/10920。
//
// 常用参数：
//
//	-role hu|phone            角色（默认 hu）
//	-variant mediaProject|rv  端口变体（rv = 10711/10710）
//	-probe-port 10930         探针口；被占用会 +1 顺延最多 10 次
//	-phone-policy learnFirst  手机地址来源策略
//	-phone-host 192.168.1.20  手填手机地址（留空则完全靠探针学习）
//	-probe-bind en0           探针口监听地址，可填 IP 或网卡名
//	-dial-bind en0            回连手机时的本地源地址，可填 IP 或网卡名
//	-level info               日志级别 debug|info|warn|error
//
// 本机开着 Clash TUN 之类的隧道时，后两个参数（或对应的环境变量，见 session.EnvDialBind）
// 用来把地址钉死在真实局域网卡上，绕开被隧道抢走的默认路由。
// 优先级：显式给出的命令行参数 > 环境变量 > 出厂默认。
package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

func main() {
	role := flag.String("role", string(session.ModeHU), "角色 hu|phone|loopback")
	variant := flag.String("variant", string(protocol.VariantMediaProject), "端口变体 mediaProject|rv")
	probeBind := flag.String("probe-bind", "0.0.0.0", "探针口监听地址，可填 IP 或网卡名（en0）")
	dialBind := flag.String("dial-bind", "", "回连手机时的本地源地址，可填 IP 或网卡名（en0）；留空由系统路由表决定")
	probePort := flag.Int("probe-port", 0, "探针口，默认 10930")
	pxcPort := flag.Int("pxc-port", 0, "PXC 口，默认按变体")
	ctrlPort := flag.Int("ctrl-port", 0, "Mirror Ctrl 口，默认按变体")
	dataPort := flag.Int("data-port", 0, "Mirror Data 口，默认按变体")
	phoneListen := flag.String("phone-listen", "0.0.0.0", "手机模拟器三口的监听地址")

	phoneHost := flag.String("phone-host", "", "手填手机地址；留空则靠探针自动学习")
	phonePolicy := flag.String("phone-policy", string(session.PolicyLearnFirst),
		"手机地址来源策略 learnFirst|manualFirst|learnOnly|manualOnly")

	width := flag.Int("width", 1024, "请求采集宽度")
	height := flag.Int("height", 600, "请求采集高度")
	fps := flag.Int("fps", 30, "请求帧率")
	bitrate := flag.Int("bitrate", int(protocol.DefaultBitRate), "请求码率 bps")
	xorKey := flag.Uint("xor-key", 0, "Mirror Data xorKey")
	trailer := flag.String("trailer", "token", "Mirror Ctrl 短头 trailer 策略 token|lenXorType")
	pullInterval := flag.Duration("pull-interval", 33*time.Millisecond, "两次 114 之间的间隔")

	source := flag.String("source", "", "手机模拟器回帧用的 .h264；留空用内置待机码流")
	record := flag.Bool("record", true, "车机侧是否把码流落盘")
	outDir := flag.String("out", "", "码流目录，默认用系统默认路径")

	mdns := flag.Bool("mdns", false, "车机角色是否广播 mDNS _EasyConn._tcp")
	gatewayScan := flag.Bool("gateway-scan", false, "手机角色启动时是否探网关找真车")
	autoReconnect := flag.Bool("auto-reconnect", true, "会话结束后是否自动重连")
	level := flag.String("level", "info", "日志级别 debug|info|warn|error")
	flag.Parse()

	// 地址类参数不能无条件覆盖：它们的默认值与出厂配置一样，照抄一遍会把环境变量
	// 里的覆盖悄悄抹掉。只有用户真的敲了这个参数才算数。
	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })

	console := obs.NewConsole(os.Stdout, true)

	cfg := session.DefaultConfig()
	cfg.Mode = session.Mode(*role)
	cfg = cfg.ApplyVariant(protocol.PortVariant(*variant))
	if *probePort > 0 {
		cfg.ProbePort = *probePort
	}
	if *pxcPort > 0 {
		cfg.PXCPort = *pxcPort
	}
	if *ctrlPort > 0 {
		cfg.CtrlPort = *ctrlPort
	}
	if *dataPort > 0 {
		cfg.DataPort = *dataPort
	}
	cfg.PhoneListenHost = *phoneListen
	overrides, envErr := cfg.ApplyEnv(os.LookupEnv)
	if given["probe-bind"] {
		cfg.ProbeBindHost = *probeBind
	}
	if given["dial-bind"] {
		cfg.DialBindHost = *dialBind
	}
	if given["phone-policy"] {
		cfg.PhoneAddrPolicy = session.PhoneAddrPolicy(*phonePolicy)
	}
	if given["phone-host"] {
		cfg.PhoneHost = *phoneHost
		// 与环境变量入口同一条规则：点名了手机 IP 却没说策略，就让这个地址真的生效。
		// 默认的 learnFirst 下探针学到的地址会把它盖掉，等于白填。
		if !given["phone-policy"] {
			cfg.PhoneAddrPolicy = session.PolicyManualFirst
		}
	}
	cfg.Width, cfg.Height, cfg.FPS, cfg.BitRate = *width, *height, *fps, *bitrate
	cfg.XorKey = uint32(*xorKey)
	cfg.TrailerPolicy = *trailer
	cfg.PullIntervalMs = int(pullInterval.Milliseconds())
	cfg.PhoneSourcePath = *source
	cfg.RecordStream = *record
	if *outDir != "" {
		cfg.OutputDir = *outDir
	}
	cfg.AdvertiseMDNS = *mdns
	cfg.PhoneProbeGateway = *gatewayScan
	// app 级的网关自动探测属于 GUI 便利功能，常驻服务里由 -gateway-scan 控制角色内探测。
	cfg.AutoProbeGateway = false
	cfg.AutoReconnect = *autoReconnect
	cfg.LogLevel = *level

	for _, override := range overrides {
		console.Printf("环境变量生效：%s", override)
	}
	if envErr != nil {
		console.Printf("环境变量非法：%v", envErr)
		os.Exit(2)
	}

	if err := cfg.Normalize(); err != nil {
		console.Printf("配置非法：%v", err)
		os.Exit(2)
	}

	reporter := obs.New("sys")
	reporter.OnLog = console.Log
	eng := engine.New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		console.Printf("配置非法：%v", err)
		os.Exit(2)
	}

	printBanner(console, cfg)

	if err := eng.Start(); err != nil {
		console.Printf("")
		console.Printf("启动失败：%v", err)
		printBindHelp(console, cfg, err)
		os.Exit(1)
	}

	printListening(console, eng, cfg)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	sig := <-signals
	console.Printf("")
	console.Printf("收到信号 %s，正在停止并释放端口…", sig)

	if err := eng.Stop(); err != nil {
		console.Printf("停止时出错：%v", err)
	}
	printFinalStats(console, eng)
	console.Printf("已退出，端口已释放。")
}

func printBanner(console *obs.Console, cfg session.Config) {
	ports := protocol.Ports(cfg.PortVariant)
	console.Printf("=== ZEEHO Cast Server（常驻，无 UI）===")
	console.Printf("角色       %s", roleLabel(cfg.Mode))
	console.Printf("端口变体   %s", cfg.PortVariant)
	switch cfg.Mode {
	case session.ModeHU:
		// 印解析后的地址：配置里允许写网卡名，照抄原文的话用户对不上下面那行监听结果。
		console.Printf("本进程监听 探针 %s:%d", bindLabel(cfg.ProbeBindHost, "0.0.0.0"), cfg.ProbePort)
		console.Printf("将主动连接 手机 %s:%d / %s:%d / %s:%d",
			"<手机地址>", cfg.PXCPort, "<手机地址>", cfg.CtrlPort, "<手机地址>", cfg.DataPort)
		console.Printf("手机地址   策略=%s 手填=%s",
			cfg.PhoneAddrPolicy.Label(), orDash(cfg.PhoneHost))
		console.Printf("回连源地址 %s", bindLabel(cfg.DialBindHost, "（未指定，由系统路由表决定）"))
	case session.ModePhone:
		console.Printf("本进程监听 PXC %s:%d / %s %s:%d / %s %s:%d",
			cfg.PhoneListenHost, cfg.PXCPort,
			ports.CtrlName, cfg.PhoneListenHost, cfg.CtrlPort,
			ports.DataName, cfg.PhoneListenHost, cfg.DataPort)
	default:
		console.Printf("本进程监听 探针 %d + 手机三口 %d/%d/%d（同进程双角色）",
			cfg.ProbePort, cfg.PXCPort, cfg.CtrlPort, cfg.DataPort)
	}
	console.Printf("采集请求   %dx%d@%dfps %d bps  xorKey=0x%08x trailer=%s",
		cfg.Width, cfg.Height, cfg.FPS, cfg.BitRate, cfg.XorKey, cfg.TrailerPolicy)
	console.Printf("Ctrl+C 退出")
	console.Printf("")
}

func printListening(console *obs.Console, eng *engine.Engine, cfg session.Config) {
	snapshot := eng.Snapshot()
	// 探针口报实际 bind 到的那个：下面这段是用户照着往 iPhone 里输的地址，
	// 印一个被顺延掉的端口号等于直接把人送进「起来了却连不上」的坑。
	probePort := snapshot.Ports.ProbeActual
	if probePort <= 0 {
		probePort = cfg.ProbePort
	}
	var listening []session.ListenInfo
	if snapshot.HU != nil {
		listening = append(listening, snapshot.HU.Listening...)
	}
	if snapshot.Phone != nil {
		listening = append(listening, snapshot.Phone.Listening...)
	}
	console.Printf("")
	if len(listening) == 0 {
		console.Printf("警告：没有任何端口进入监听状态，这不正常。")
		return
	}
	console.Printf("已在监听：")
	for _, item := range listening {
		console.Printf("  %-16s %s", item.Label, item.Addr)
	}
	if snapshot.Ports.ProbeShifted {
		console.Printf("")
		console.Printf("注意：探针口 %d 被占用，已顺延到 %d —— 手机侧要填 %d，不是 %d。",
			cfg.ProbePort, probePort, probePort, cfg.ProbePort)
		console.Printf("  lsof -nP -iTCP:%d -sTCP:LISTEN     # 看是谁占着（常见是上一个没退干净的进程）",
			cfg.ProbePort)
	}
	console.Printf("")
	console.Printf("用下面这条命令从另一个终端确认端口真的处于 LISTEN：")
	console.Printf("  lsof -nP -iTCP -sTCP:LISTEN | grep -E '%s'", portPattern(listening))

	if cfg.Mode == session.ModeHU {
		console.Printf("")
		console.Printf("iPhone 侧要填的地址（本机在各网卡上的 IPv4）：")
		tunnels := false
		for _, addr := range localAddrs() {
			note := ""
			if addr.tunnel {
				// 隧道卡上的地址手机根本到不了，标出来省得用户照着它填。
				note = "   ← 隧道网卡（Clash/VPN 的 TUN），手机连不到这里"
				tunnels = true
			}
			console.Printf("  %-16s → %s:%d%s", addr.iface, addr.ip, probePort, note)
		}
		console.Printf("车机只能从探针入站连接得知手机 IP，所以先等手机来探 %d。", probePort)
		console.Printf("要跳过这一步、直接点名手机：-phone-host 192.168.1.20（或 %s=192.168.1.20）。",
			session.EnvPhoneHost)
		if tunnels && cfg.DialBindHost == "" {
			console.Printf("本机开着隧道网卡：回连手机若一直超时，用 -dial-bind en0（或 %s=en0）"+
				"把源地址钉在真实网卡上。", session.EnvDialBind)
		}
	}
	console.Printf("")
}

func printFinalStats(console *obs.Console, eng *engine.Engine) {
	stats := eng.Snapshot().Stats
	if stats.Pulls == 0 && stats.Frames == 0 {
		return
	}
	console.Printf("本次会话：114 拉流 %d 次，收到 %d 帧 / %d 字节，SPS/PPS/IDR=%v/%v/%v，异常 空%d 超时%d",
		stats.Pulls, stats.Frames, stats.Bytes, stats.SawSPS, stats.SawPPS, stats.SawIDR,
		stats.EmptyResponses, stats.Timeouts)
	if stats.StreamPath != "" {
		console.Printf("码流文件：%s（%d 字节）", stats.StreamPath, stats.StreamBytes)
	}
}

// printBindHelp 在启动失败时给出能直接照做的排查步骤。
func printBindHelp(console *obs.Console, cfg session.Config, err error) {
	var ports []int
	switch cfg.Mode {
	case session.ModeHU:
		ports = []int{cfg.ProbePort}
	case session.ModePhone:
		ports = []int{cfg.PXCPort, cfg.CtrlPort, cfg.DataPort}
	default:
		ports = []int{cfg.ProbePort, cfg.PXCPort, cfg.CtrlPort, cfg.DataPort}
	}
	if !isAddrInUse(err) {
		return
	}
	console.Printf("")
	console.Printf("看起来是端口被占用。排查：")
	for _, port := range ports {
		console.Printf("  lsof -nP -iTCP:%d -sTCP:LISTEN      # 看是谁占着 %d", port, port)
	}
	console.Printf("常见原因：")
	console.Printf("  1. 已经有一个 zeeho-cast-server（GUI 或 serve）在跑 —— pgrep -fl zeeho")
	console.Printf("  2. 本机同时开了手机模拟器与真机客户端，抢同一组业务口")
	console.Printf("换端口跑：-probe-port 20930 -pxc-port 20922 -ctrl-port 20921 -data-port 20920")
	if runtime.GOOS == "windows" {
		console.Printf("Windows 上还要确认防火墙允许「专用网络」，否则手机连不进来。")
	}
}

func isAddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "address already in use") || strings.Contains(text, "Only one usage")
}

func roleLabel(mode session.Mode) string {
	switch mode {
	case session.ModeHU:
		return "车机(HU)模拟器 —— 等手机来探，然后回连手机三口"
	case session.ModePhone:
		return "手机模拟器 —— 监听三口，等车机连进来"
	default:
		return "loopback 同进程双角色"
	}
}

func orDash(value string) string {
	if value == "" {
		return "（未填）"
	}
	return value
}

// bindLabel 把绑定配置渲染成「最终地址（原文）」，解析不了就原样印 —— 真正的报错
// 由引擎在 Start 时给出，这里只负责别让 banner 和后面的监听结果对不上。
func bindLabel(spec, empty string) string {
	if spec == "" {
		return empty
	}
	target, err := discovery.ResolveBindHost(spec)
	if err != nil || !target.Pinned() || target.Addr.String() == spec {
		return spec
	}
	return fmt.Sprintf("%s（%s）", target.Addr, spec)
}

func portPattern(listening []session.ListenInfo) string {
	seen := map[string]bool{}
	var parts []string
	for _, item := range listening {
		_, port, err := net.SplitHostPort(item.Addr)
		if err != nil || seen[port] {
			continue
		}
		seen[port] = true
		parts = append(parts, port)
	}
	return strings.Join(parts, "|")
}

type ifaceAddr struct {
	iface string
	ip    string
	// tunnel 表示这是 TUN/VPN 虚拟卡上的地址。
	tunnel bool
}

func localAddrs() []ifaceAddr {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []ifaceAddr
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip := ipNet.IP.To4(); ip != nil && !ip.IsLinkLocalUnicast() {
				out = append(out, ifaceAddr{
					iface:  iface.Name,
					ip:     ip.String(),
					tunnel: discovery.IsVirtualIface(iface.Name),
				})
			}
		}
	}
	return out
}
