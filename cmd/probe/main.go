// Command probe 在无 UI 环境下跑一次网关探针，用来验证「自动发现真实车机」
// 这条路径在当前网络下的真实表现。
//
// 用法：
//
//	go run ./cmd/probe                       # 默认参数扫一轮
//	go run ./cmd/probe -timeout 800ms
//	go run ./cmd/probe -host 192.168.0.1     # 追加手填候选
//	go run ./cmd/probe -manual-only -host 127.0.0.1
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

func main() {
	timeout := flag.Duration("timeout", discovery.DefaultProbeTimeout, "单次探测超时")
	portFrom := flag.Int("port-from", int(protocol.ProbePort), "探针端口起点")
	portCount := flag.Int("port-count", protocol.ProbeBindRetries, "探针端口个数（车端 bind 失败会 +1，最多 10 次）")
	concurrency := flag.Int("concurrency", discovery.DefaultProbeConcurrency, "并发拨号上限")
	host := flag.String("host", "", "追加一个手填候选地址")
	manualOnly := flag.Bool("manual-only", false, "只探手填地址，不做默认路由/网段推断")
	includeKnown := flag.Bool("include-known", true, "是否加入文档里的真机地址 192.168.0.1")
	phoneType := flag.String("phone-type", "Android", "探针 body 里的 phoneType（Android / iOS）")
	flag.Parse()

	var manual []string
	if *host != "" {
		manual = append(manual, *host)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		fmt.Println("\n收到中断，取消探测")
		cancel()
	}()

	opts := discovery.ScanOptions{
		Candidates: discovery.CandidateOptions{
			Manual:       manual,
			IncludeKnown: *includeKnown,
			ManualOnly:   *manualOnly,
		},
		Probe: discovery.ProbeOptions{
			PhoneType:   *phoneType,
			PortFrom:    *portFrom,
			PortCount:   *portCount,
			Timeout:     *timeout,
			Concurrency: *concurrency,
		},
		Trigger: "cli",
	}

	fmt.Println("=== ZEEHO Cast Server 网关探针 ===")
	from, to := opts.Probe.PortRange()
	fmt.Printf("端口区间 %d..%d，单次超时 %s，并发 %d\n", from, to, *timeout, *concurrency)

	fmt.Println("\n--- 候选枚举 ---")
	candidates := discovery.GatewayCandidates(opts.Candidates)
	if len(candidates) == 0 {
		fmt.Println("  （没有候选）")
	}
	for i, candidate := range candidates {
		iface := candidate.Iface
		if iface == "" {
			iface = "-"
		}
		fmt.Printf("  %d. %-15s 来源=%-12s 网卡=%s\n", i+1, candidate.IP, candidate.Source.Label(), iface)
	}

	fmt.Println("\n--- 本机网卡 ---")
	for _, nic := range discovery.Interfaces() {
		up := "down"
		if nic.Up {
			up = "up"
		}
		fmt.Printf("  %-12s %-5s %v\n", nic.Name, up, nic.Addrs)
	}

	start := time.Now()
	scan := discovery.Scan(ctx, opts)

	fmt.Println("\n--- SSID 判定 ---")
	switch scan.SSIDState {
	case session.SSIDVehicleHotspot:
		fmt.Printf("  已在车机热点：%s\n", scan.SSID)
	case session.SSIDOther:
		fmt.Printf("  当前 Wi-Fi：%s（不像车机热点）\n", scan.SSID)
	default:
		fmt.Println("  读不到 SSID（macOS 新版本需要定位权限；已优雅降级，不影响探测）")
	}

	fmt.Println("\n--- 探测结果 ---")
	for _, result := range scan.Results {
		if result.Hit && result.Self {
			fmt.Printf("  [本机] %-15s %s:%d  RTT=%dms  应答者是本机网卡 %s 上的进程，不是车机\n",
				result.IP, result.IP, result.Port, result.RTTMs, result.SelfIface)
			continue
		}
		if result.Hit {
			fmt.Printf("  [命中] %-15s %s:%d  RTT=%dms  status=%q reserved=0x%08x ack=%s\n",
				result.IP, result.IP, result.Port, result.RTTMs, result.Status, result.Reserved, result.ACKPayload)
			continue
		}
		fmt.Printf("  [未命中] %-15s 来源=%-10s 试了 %d 个端口：%s\n",
			result.IP, result.Source.Label(), result.PortsTried, result.Error)
	}

	fmt.Printf("\n耗时 %s，命中 %d/%d\n", time.Since(start).Round(time.Millisecond), scan.Hits, len(scan.Results))
	fmt.Printf("提示：%s\n", scan.Hint)
	if scan.Error != "" {
		fmt.Printf("错误：%s\n", scan.Error)
	}
	if scan.Hits == 0 {
		// 探不到不是程序错误：当前网络里可能就没有车机。用退出码 1 让脚本能区分。
		os.Exit(1)
	}
}
