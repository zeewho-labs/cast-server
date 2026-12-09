package discovery

import (
	"context"
	"fmt"
	"time"

	"zeeho-cast-server/internal/session"
)

// ScanOptionsFor 按会话配置构造一轮扫描参数。
//
// 端口区间取 cfg.ProbePort 起连续 protocol.ProbeBindRetries 个：车机 bind 探针口
// 失败会 +1 重试最多 10 次，只探第一个端口会漏掉顺延的情况。
func ScanOptionsFor(cfg session.Config, trigger string) ScanOptions {
	manual := []string{}
	// 手填地址优先探：用户明确指定时不该被自动推断盖过去。
	for _, host := range []string{cfg.PhoneProbeHost, cfg.PhoneHost} {
		if host != "" {
			manual = append(manual, host)
		}
	}
	return ScanOptions{
		Candidates: CandidateOptions{
			Manual:       manual,
			IncludeKnown: cfg.GatewayIncludeKnown,
		},
		Probe: ProbeOptions{
			PhoneType:   cfg.PhoneType,
			PackageName: cfg.PhonePackage,
			PortFrom:    cfg.ProbePort,
			Timeout:     time.Duration(cfg.GatewayProbeTimeoutMs) * time.Millisecond,
			Concurrency: cfg.GatewayProbeConcurrency,
		},
		Trigger: trigger,
	}
}

// ScanOptions 是一轮完整网关扫描的输入。
type ScanOptions struct {
	Candidates CandidateOptions
	Probe      ProbeOptions
	// Trigger 说明触发来源：startup / manual / netChange，会原样带进结果。
	Trigger string
	// SkipSSID 为真时不读 SSID（单测里避免调系统命令）。
	SkipSSID bool
}

// Scan 枚举候选、读 SSID、并发探针，返回一轮完整结果。
//
// 这是「打开 app 就能自动发现真车」的主路径：车机连上后就是 DHCP 网关，
// 且对外只开探针口，所以探网关的 10930..10939 比 mDNS 更硬
// （mDNS 在刚切热点时有缓存与多网卡串扰，见 docs/projection-protocol.md §3.3）。
func Scan(ctx context.Context, opts ScanOptions) session.GatewayScan {
	start := time.Now()
	from, to := opts.Probe.PortRange()
	probe := opts.Probe.withDefaults()

	scan := session.GatewayScan{
		At:        start.UnixMilli(),
		PortFrom:  from,
		PortTo:    to,
		TimeoutMs: int(probe.Timeout.Milliseconds()),
		Trigger:   opts.Trigger,
		SSIDState: session.SSIDUnavailable,
	}
	if !opts.SkipSSID {
		scan.SSID, scan.SSIDState = CurrentSSID(ctx)
	}

	candidates := GatewayCandidates(opts.Candidates)
	if len(candidates) == 0 {
		scan.DurationMs = time.Since(start).Milliseconds()
		scan.Error = "没有可探测的候选网关"
		scan.Hint = "本机没有拿到默认网关，也推断不出网段。请确认已连上 ZEEHO-* 热点或车机所在网络。"
		return scan
	}

	scan.Results = ProbeCandidates(ctx, candidates, probe)
	// 标出「这条其实是本机自己」。多默认路由（VPN 隧道）+ 本进程正在扮演车机时，
	// 探针会跟自家探针口握手成功，不点破的话 UI 上就是一条绿色的「已发现车机」。
	locals := LocalAddrs()
	for i := range scan.Results {
		if iface, self := selfInterface(scan.Results[i].IP, locals); self {
			scan.Results[i].Self = true
			scan.Results[i].SelfIface = iface
		}
		if !scan.Results[i].Hit {
			continue
		}
		if scan.Results[i].Self {
			scan.SelfHits++
			continue
		}
		scan.Hits++
	}
	scan.DurationMs = time.Since(start).Milliseconds()
	if ctx.Err() != nil {
		scan.Error = "探测已取消"
	}
	scan.Hint = hintFor(scan)
	return scan
}

// hintFor 生成给用户的可操作提示。探不到时必须说清下一步做什么，不能静默失败。
func hintFor(scan session.GatewayScan) string {
	// 命中只说明「这个网络里有车在应答探针」。别把它写成「点一下就能联调」：
	// GUI 固定扮演车机，连真车得让本机扮演手机，那只有 CLI 有入口。
	if hit, ok := scan.FirstHit(); ok {
		return fmt.Sprintf("已发现车机 %s:%d（%s，RTT %dms）。要拿本机扮演手机连它："+
			"zeeho-serve -role phone -gateway-scan。",
			hit.IP, hit.Port, hit.Source.Label(), hit.RTTMs)
	}
	// 只探到自己必须说破：这条链路的失败模式就是「看起来发现了车机，其实是本机」。
	if scan.SelfHits > 0 {
		return fmt.Sprintf("%d 个命中全都是本机自己的地址（本进程在扮演车机，探到了自家探针口 %d..%d），"+
			"不是发现了车机。真车不会出现在本机网卡上，请连上 ZEEHO-* 热点后重探。",
			scan.SelfHits, scan.PortFrom, scan.PortTo)
	}
	switch scan.SSIDState {
	case session.SSIDVehicleHotspot:
		return fmt.Sprintf("已在车机热点 %s 上，但 %d..%d 没有响应探针：车机可能没进投屏页面，或 EasyConnect 服务未起。",
			scan.SSID, scan.PortFrom, scan.PortTo)
	case session.SSIDOther:
		return fmt.Sprintf("当前 Wi-Fi 是 %s，不像车机热点。请连接 ZEEHO-* 热点后重探。", scan.SSID)
	default:
		return fmt.Sprintf("未发现车机：请确认已连接 ZEEHO-* 热点（本机读不到 SSID，无法进一步判断）。"+
			"已探 %d 个候选地址的 %d..%d 端口。", len(scan.Results), scan.PortFrom, scan.PortTo)
	}
}
