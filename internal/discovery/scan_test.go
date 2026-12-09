package discovery

import (
	"context"
	"strings"
	"testing"
	"time"

	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

func TestScanHitsFakeVehicleAndProducesActionableHint(t *testing.T) {
	vehicle := startFakeVehicle(t, nil)

	scan := Scan(context.Background(), ScanOptions{
		Candidates: CandidateOptions{Manual: []string{"127.0.0.1"}},
		Probe:      singlePortOpts(vehicle.port()),
		Trigger:    "unittest",
		SkipSSID:   true,
	})
	if scan.Hits != 1 {
		t.Fatalf("应命中 1 个，实际 %d（hint=%s）", scan.Hits, scan.Hint)
	}
	hit, ok := scan.FirstHit()
	if !ok || hit.Port != vehicle.port() {
		t.Fatalf("FirstHit 不对: %+v", hit)
	}
	if scan.Trigger != "unittest" {
		t.Fatalf("触发来源应原样带回，实际 %q", scan.Trigger)
	}
	if scan.PortFrom != vehicle.port() || scan.PortTo != vehicle.port() {
		t.Fatalf("端口区间应回显实际探测范围: %d..%d", scan.PortFrom, scan.PortTo)
	}
	if !strings.Contains(scan.Hint, "已发现车机") {
		t.Fatalf("命中时提示应说明发现了车机，实际 %q", scan.Hint)
	}
	if scan.DurationMs < 0 {
		t.Fatalf("耗时不该为负: %d", scan.DurationMs)
	}
}

// 探不到时必须给可操作提示，不能静默失败。
func TestScanWithoutHitAlwaysExplainsWhatToDo(t *testing.T) {
	scan := Scan(context.Background(), ScanOptions{
		Candidates: CandidateOptions{Manual: []string{"203.0.113.7"}}, // TEST-NET-3，保证不可达
		Probe: ProbeOptions{
			PortFrom:  10930,
			PortCount: 1,
			Timeout:   150 * time.Millisecond,
		},
		SkipSSID: true,
	})
	if scan.Hits != 0 {
		t.Fatalf("不可达地址不该命中: %+v", scan.Results)
	}
	if scan.Hint == "" {
		t.Fatal("未命中必须给提示")
	}
	if !strings.Contains(scan.Hint, "ZEEHO") {
		t.Fatalf("提示应引导用户去连车机热点，实际 %q", scan.Hint)
	}
	if scan.Results[0].Error == "" {
		t.Fatal("每个未命中的候选都要有原因")
	}
}

func TestScanReportsNoCandidates(t *testing.T) {
	// ManualOnly + 全是非法地址 → 候选为空，验证「没得探」这条分支。
	scan := Scan(context.Background(), ScanOptions{
		Candidates: CandidateOptions{Manual: []string{"nonsense", ""}, ManualOnly: true},
		Probe:      ProbeOptions{PortFrom: 10930, PortCount: 1, Timeout: 50 * time.Millisecond},
		SkipSSID:   true,
	})
	if len(scan.Results) != 0 {
		t.Fatalf("非法地址不该产生候选: %+v", scan.Results)
	}
	if scan.Error == "" || scan.Hint == "" {
		t.Fatalf("没有候选时要同时给错误与提示: %+v", scan)
	}
	if !strings.Contains(scan.Hint, "ZEEHO") {
		t.Fatalf("提示应引导用户连车机热点，实际 %q", scan.Hint)
	}
}

func TestManualOnlySkipsAutoSources(t *testing.T) {
	candidates := GatewayCandidates(CandidateOptions{
		Manual:       []string{"192.168.9.1"},
		ManualOnly:   true,
		IncludeKnown: true,
	})
	if len(candidates) != 1 || candidates[0].Source != session.SourceManual {
		t.Fatalf("ManualOnly 只该保留手填地址: %+v", candidates)
	}
}

func TestScanIsCancellable(t *testing.T) {
	vehicle := startFakeVehicle(t, func(v *fakeVehicle) { v.delay = 3 * time.Second })
	opts := ScanOptions{
		Candidates: CandidateOptions{Manual: []string{"127.0.0.1"}},
		Probe:      singlePortOpts(vehicle.port()),
		SkipSSID:   true,
	}
	opts.Probe.Timeout = 3 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	scan := Scan(ctx, opts)
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("取消未及时生效，耗时 %s", elapsed)
	}
	if scan.Error == "" {
		t.Fatal("取消后应记录错误")
	}
}

func TestScanOptionsForUsesConfiguredProbePortAndTenPortWindow(t *testing.T) {
	cfg := session.DefaultConfig()
	cfg.ProbePort = 20930
	cfg.GatewayProbeTimeoutMs = 250
	cfg.GatewayProbeConcurrency = 5
	cfg.PhoneProbeHost = "192.168.7.1"
	cfg.PhoneHost = "192.168.7.2"
	cfg.PhoneType = "iOS"
	cfg.PhonePackage = "com.zeeho.test"

	opts := ScanOptionsFor(cfg, "startup")
	from, to := opts.Probe.PortRange()
	if from != 20930 || to != 20930+protocol.ProbeBindRetries-1 {
		t.Fatalf("端口区间应从配置口起算 10 个，实际 %d..%d", from, to)
	}
	if opts.Probe.Timeout != 250*time.Millisecond || opts.Probe.Concurrency != 5 {
		t.Fatalf("超时/并发未取配置: %+v", opts.Probe)
	}
	if opts.Probe.PhoneType != "iOS" || opts.Probe.PackageName != "com.zeeho.test" {
		t.Fatalf("探针身份未取配置: %+v", opts.Probe)
	}
	// 两个手填地址都要进候选，且排在自动推断之前。
	if len(opts.Candidates.Manual) != 2 || opts.Candidates.Manual[0] != "192.168.7.1" {
		t.Fatalf("手填候选不对: %v", opts.Candidates.Manual)
	}
	if opts.Trigger != "startup" {
		t.Fatalf("触发来源不对: %q", opts.Trigger)
	}
}

func TestHintMentionsHotspotStateWhenKnown(t *testing.T) {
	onHotspot := session.GatewayScan{
		SSID: "ZEEHO-TEST", SSIDState: session.SSIDVehicleHotspot,
		PortFrom: 10930, PortTo: 10939,
	}
	if hint := hintFor(onHotspot); !strings.Contains(hint, "已在车机热点") {
		t.Fatalf("在车机热点上却探不到时，提示应指向车机侧，实际 %q", hint)
	}
	onOther := session.GatewayScan{SSID: "office", SSIDState: session.SSIDOther}
	if hint := hintFor(onOther); !strings.Contains(hint, "不像车机热点") {
		t.Fatalf("不在车机热点时应提示换网络，实际 %q", hint)
	}
}
