// Command loopback 在无 UI 环境下跑「车机模拟器 ↔ 手机模拟器」端到端自测，
// 把完整握手时序与帧统计打到 stdout，作为协议实现正确性的可复现证据。
//
// 用法：
//
//	go run ./cmd/loopback                       # 默认端口，跑 5 秒
//	go run ./cmd/loopback -duration 8s -level info
//	go run ./cmd/loopback -variant rv           # 切 10711/10710
//	go run ./cmd/loopback -starve-first-pull    # 故障注入：复现真机首帧缺失
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

func main() {
	duration := flag.Duration("duration", 5*time.Second, "自测持续时间")
	level := flag.String("level", "debug", "日志级别 debug|info|warn|error")
	variant := flag.String("variant", "mediaProject", "端口变体 mediaProject|rv")
	basePort := flag.Int("base-port", 0, "非 0 时把探针/PXC/Ctrl/Data 依次改到 base..base+3，避免与真机口冲突")
	xorKey := flag.Uint("xor-key", 0, "Mirror Data xorKey")
	trailer := flag.String("trailer", "token", "Mirror Ctrl 短头后 4 字节策略 token|lenXorType")
	pullInterval := flag.Duration("pull-interval", 20*time.Millisecond, "两次 114 之间的间隔")
	starve := flag.Bool("starve-first-pull", false, "手机模拟器对首个 114 回空应答（故障注入）")
	outDir := flag.String("out", "", "码流落盘目录，默认用系统默认路径")
	quiet := flag.Bool("quiet", false, "只打摘要，不打逐帧日志")
	flag.Parse()

	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeLoopback
	cfg = cfg.ApplyVariant(protocol.PortVariant(*variant))
	if *basePort > 0 {
		cfg.ProbePort = *basePort
		cfg.PXCPort = *basePort + 1
		cfg.CtrlPort = *basePort + 2
		cfg.DataPort = *basePort + 3
	}
	cfg.LogLevel = *level
	cfg.XorKey = uint32(*xorKey)
	cfg.TrailerPolicy = *trailer
	cfg.PullIntervalMs = int(pullInterval.Milliseconds())
	cfg.PhoneStarveFirstPull = *starve
	// loopback 全在本机回环，没必要占用 5353 去广告。
	cfg.AdvertiseMDNS = false
	cfg.PhoneHost = "127.0.0.1"
	cfg.PhoneProbeHost = "127.0.0.1"
	// 回环上手填与学到的地址都是 127.0.0.1，策略取哪个结果都一样；
	// 显式写死 learnFirst 是为了让自测走的就是默认路径。
	cfg.PhoneAddrPolicy = session.PolicyLearnFirst
	if *outDir != "" {
		cfg.OutputDir = *outDir
	}

	// 相对时间戳：短跑更关心「第几毫秒发生了什么」。
	console := obs.NewConsole(os.Stdout, false)
	console.SetQuiet(*quiet)
	reporter := obs.New("sys")
	reporter.OnLog = console.Log

	eng := engine.New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		fatal("配置非法: %v", err)
	}

	fmt.Println("=== ZEEHO Cast Server loopback 自测 ===")
	fmt.Printf("端口变体 %s：探针 %d / PXC %d / %s %d / %s %d\n",
		cfg.PortVariant, cfg.ProbePort, cfg.PXCPort,
		protocol.Ports(cfg.PortVariant).CtrlName, cfg.CtrlPort,
		protocol.Ports(cfg.PortVariant).DataName, cfg.DataPort)
	fmt.Printf("xorKey=0x%08x trailer=%s pullInterval=%s starveFirstPull=%v\n\n",
		cfg.XorKey, cfg.TrailerPolicy, *pullInterval, cfg.PhoneStarveFirstPull)

	if err := eng.Start(); err != nil {
		fatal("启动失败: %v", err)
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case <-time.After(*duration):
	case <-signals:
		fmt.Println("\n收到中断信号，提前收尾")
	}

	snapshot := eng.Snapshot()
	_ = eng.Stop()
	final := eng.Snapshot()
	if final.Stats.Frames > snapshot.Stats.Frames {
		snapshot = final
	}

	fmt.Println()
	printTimelines(snapshot)
	printStats(snapshot)
	if code := verdict(snapshot); code != 0 {
		os.Exit(code)
	}
}

func printTimelines(snapshot session.Snapshot) {
	roles := []struct {
		title string
		state *session.RoleState
	}{
		{"车机(HU)模拟器时序", snapshot.HU},
		{"手机模拟器时序", snapshot.Phone},
	}
	for _, role := range roles {
		if role.state == nil {
			continue
		}
		fmt.Printf("--- %s（phase=%s）---\n", role.title, role.state.Phase)
		for i, step := range role.state.Steps {
			mark := map[obs.StepStatus]string{
				obs.StepOK:      "OK  ",
				obs.StepFail:    "FAIL",
				obs.StepSkipped: "SKIP",
				obs.StepActive:  "RUN ",
				obs.StepPending: "--  ",
			}[step.Status]
			duration := ""
			if step.DurationMs > 0 {
				duration = fmt.Sprintf("%5dms", step.DurationMs)
			} else {
				duration = "       "
			}
			fmt.Printf("  %2d. [%s] %s  %-52s %s\n", i+1, mark, duration, step.Label, step.Detail)
		}
		if role.state.Error != "" {
			fmt.Printf("  错误: %s\n", role.state.Error)
		}
		fmt.Println()
	}
}

func printStats(snapshot session.Snapshot) {
	s := snapshot.Stats
	fmt.Println("--- 码流统计 ---")
	fmt.Printf("  114 拉流次数     %d\n", s.Pulls)
	fmt.Printf("  收到 Access Unit %d 帧 / %d 字节\n", s.Frames, s.Bytes)
	fmt.Printf("  首帧延迟         %d ms\n", s.FirstFrameMs)
	fmt.Printf("  瞬时/平均码率    %.1f / %.1f kbps\n", s.BitrateKbps, s.AvgBitrateKbps)
	fmt.Printf("  实测 fps         %.1f\n", s.FPS)
	fmt.Printf("  帧大小 末/最大   %d / %d 字节\n", s.LastFrameBytes, s.MaxFrameBytes)
	fmt.Printf("  SPS/PPS/IDR      %v / %v / %v （计数 %d/%d/%d）\n",
		s.SawSPS, s.SawPPS, s.SawIDR, s.SPSCount, s.PPSCount, s.IDRCount)
	fmt.Printf("  异常             空应答 %d / 超时 %d / 非 Annex-B %d\n",
		s.EmptyResponses, s.Timeouts, s.NonAnnexB)
	parts := make([]string, 0, len(s.NALTypes))
	for _, nal := range s.NALTypes {
		parts = append(parts, fmt.Sprintf("%d:%s×%d", nal.Type, nal.Name, nal.Count))
	}
	fmt.Printf("  NAL 分布         %s\n", strings.Join(parts, "  "))
	if s.StreamPath != "" {
		abs, err := filepath.Abs(s.StreamPath)
		if err != nil {
			abs = s.StreamPath
		}
		fmt.Printf("  码流文件         %s（%d 字节）\n", abs, s.StreamBytes)
		fmt.Printf("  复现命令         ffplay -f h264 %s\n", abs)
	}
	fmt.Println()
}

func verdict(snapshot session.Snapshot) int {
	s := snapshot.Stats
	fmt.Println("--- 判定 ---")
	checks := []struct {
		name string
		ok   bool
		hint string
	}{
		{"探针 → ClientInfo → 心跳 → config → start 全部完成", allStepsPassed(snapshot.HU), "看上面 HU 时序里 FAIL 的那一步"},
		{"至少收到 1 个 Access Unit", s.Frames > 0, "手机模拟器没回帧或车机没发 114"},
		{"码流是 Annex-B 且含 SPS/PPS/IDR", s.SawSPS && s.SawPPS && s.SawIDR, "码流源不含参数集，车机会解不出画面"},
		{"没有空应答", s.EmptyResponses == 0, "空应答会让真车停止发 114"},
		{"没有拉流超时", s.Timeouts == 0, "车机侧无 114 重试机制"},
	}
	failed := 0
	for _, check := range checks {
		if check.ok {
			fmt.Printf("  [PASS] %s\n", check.name)
			continue
		}
		failed++
		fmt.Printf("  [FAIL] %s —— %s\n", check.name, check.hint)
	}
	if failed == 0 {
		fmt.Println("\nloopback 自测通过。")
		return 0
	}
	fmt.Printf("\nloopback 自测失败：%d 项未通过。\n", failed)
	return 1
}

func allStepsPassed(state *session.RoleState) bool {
	if state == nil {
		return false
	}
	for _, step := range state.Steps {
		if step.Status == obs.StepFail {
			return false
		}
	}
	return true
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(2)
}
