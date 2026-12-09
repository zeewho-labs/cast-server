package session

import (
	"strings"
	"testing"

	"zeeho-cast-server/internal/protocol"
)

func TestDefaultConfigIsLoopbackReady(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("默认配置应直接合法: %v", err)
	}
	if cfg.Mode != ModeLoopback {
		t.Fatalf("默认模式 %s，期望 loopback", cfg.Mode)
	}
	if cfg.ProbePort != 10930 || cfg.PXCPort != 10922 || cfg.CtrlPort != 10921 || cfg.DataPort != 10920 {
		t.Fatalf("默认端口不是 03 速查里的组合: %+v", cfg)
	}
	// 0x10690 默认必须开：iOS 客户端靠它取消 P2C bootstrap 超时。
	if !cfg.SendExtraBandwidth {
		t.Fatal("SendExtraBandwidth 默认必须为 true")
	}
	if cfg.TrailerPolicy != protocol.TrailerToken.String() {
		t.Fatalf("默认 trailer 策略应为 token，实际 %s", cfg.TrailerPolicy)
	}
	// 默认必须配速：回环上不配速会跑到上万 fps，几分钟写满磁盘（GUI 上真实发生过）。
	if cfg.PullIntervalMs <= 0 {
		t.Fatalf("默认拉流间隔必须为正，实际 %d", cfg.PullIntervalMs)
	}
	if cfg.MaxStreamMB <= 0 {
		t.Fatalf("默认必须有码流文件上限，实际 %d", cfg.MaxStreamMB)
	}
}

func TestNormalizeRestoresPacingAndStreamLimit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PullIntervalMs = -1
	cfg.MaxStreamMB = -5
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("归一化应成功: %v", err)
	}
	if cfg.PullIntervalMs != 33 {
		t.Fatalf("非法拉流间隔应回落到 33ms，实际 %d", cfg.PullIntervalMs)
	}
	if cfg.MaxStreamMB != 512 {
		t.Fatalf("非法上限应回落到 512MB，实际 %d", cfg.MaxStreamMB)
	}

	// 0 是合法的「不限速 / 不限大小」，压测时要能显式选它。
	cfg.PullIntervalMs = 0
	cfg.MaxStreamMB = 0
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("归一化应成功: %v", err)
	}
	if cfg.PullIntervalMs != 0 || cfg.MaxStreamMB != 0 {
		t.Fatalf("显式的 0 应被保留: interval=%d limit=%d", cfg.PullIntervalMs, cfg.MaxStreamMB)
	}
}

func TestApplyVariantSwitchesBusinessPorts(t *testing.T) {
	cfg := DefaultConfig().ApplyVariant(protocol.VariantRV)
	if cfg.CtrlPort != 10711 || cfg.DataPort != 10710 {
		t.Fatalf("RV 变体端口不对: ctrl=%d data=%d", cfg.CtrlPort, cfg.DataPort)
	}
	// 探针与 PXC 在两套变体里是同一个口。
	if cfg.ProbePort != 10930 || cfg.PXCPort != 10922 {
		t.Fatalf("RV 变体不应改探针/PXC 口: %+v", cfg)
	}
	back := cfg.ApplyVariant(protocol.VariantMediaProject)
	if back.CtrlPort != 10921 || back.DataPort != 10920 {
		t.Fatalf("切回 MediaProject 失败: ctrl=%d data=%d", back.CtrlPort, back.DataPort)
	}
}

func TestNormalizeRejectsUnknownMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = "car"
	if err := cfg.Normalize(); err == nil {
		t.Fatal("未知模式应被拒绝")
	}
}

func TestNormalizeRejectsUnknownPhoneType(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PhoneType = "Symbian"
	err := cfg.Normalize()
	if err == nil || !strings.Contains(err.Error(), "phoneType") {
		t.Fatalf("车端只认 Android/iOS，应报 phoneType 错误，实际 %v", err)
	}
}

// 车机只能从探针入站连接学到手机地址，所以「不填手机 IP」是常态而不是错误；
// 只有「仅手填」策略却没填地址才是配置错误。
func TestNormalizeAllowsEmptyPhoneHostForHUMode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = ModeHU
	cfg.PhoneHost = ""
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("默认自动学习策略下允许不填手机 IP: %v", err)
	}
	if cfg.PhoneAddrPolicy != PolicyLearnFirst {
		t.Fatalf("默认策略应是自动学习优先，实际 %s", cfg.PhoneAddrPolicy)
	}

	cfg.PhoneAddrPolicy = PolicyManualOnly
	err := cfg.Normalize()
	if err == nil {
		t.Fatal("仅手填策略却没填地址应报错")
	}
	if !strings.Contains(err.Error(), "仅手填") {
		t.Fatalf("错误应说明是策略与地址矛盾，实际 %v", err)
	}

	cfg.PhoneHost = "192.168.1.20"
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("补上地址后应合法: %v", err)
	}
}

func TestNormalizeFallsBackOnUnknownPolicy(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PhoneAddrPolicy = "whatever"
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("未知策略应回落而不是报错: %v", err)
	}
	if cfg.PhoneAddrPolicy != PolicyLearnFirst {
		t.Fatalf("未知策略应回落到 learnFirst，实际 %s", cfg.PhoneAddrPolicy)
	}
}

func TestNormalizeClampsTimeoutsAndFillsDefaults(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Width, cfg.Height, cfg.FPS, cfg.BitRate, cfg.Encoder = 0, 0, 0, 0, 0
	cfg.CtrlTimeoutMs = 1
	cfg.PullTimeoutMs = 999_999
	cfg.PullIntervalMs = -5
	cfg.LogLevel = "TRACE"
	cfg.ProbePort = 70000
	cfg.HUID = ""
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("归一化应成功: %v", err)
	}
	if cfg.Width != 1024 || cfg.Height != 600 {
		t.Fatalf("宽高未回落: %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.FPS != int(protocol.DefaultWantFPS) || cfg.BitRate != int(protocol.DefaultBitRate) {
		t.Fatalf("fps/bitrate 未回落到 Android 默认值: fps=%d bitrate=%d", cfg.FPS, cfg.BitRate)
	}
	if cfg.Encoder != int(protocol.DefaultWantEncoder) {
		t.Fatalf("encoder 未回落: %d", cfg.Encoder)
	}
	if cfg.CtrlTimeoutMs != 500 {
		t.Fatalf("过小的超时应被钳到下限，实际 %d", cfg.CtrlTimeoutMs)
	}
	if cfg.PullTimeoutMs != 60_000 {
		t.Fatalf("过大的超时应被钳到上限，实际 %d", cfg.PullTimeoutMs)
	}
	if cfg.PullIntervalMs != 33 {
		t.Fatalf("负的拉流间隔应回落到默认配速，实际 %d", cfg.PullIntervalMs)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("非法日志级别应回落 debug，实际 %s", cfg.LogLevel)
	}
	if cfg.ProbePort != 10930 {
		t.Fatalf("越界端口应回落，实际 %d", cfg.ProbePort)
	}
	if cfg.HUID == "" {
		t.Fatal("HUID 不能为空：iOS 客户端缺 HUID 会直接拒绝 clientInfo")
	}
}

// 地址字段的常见手滑要在配置这一层挡下来：拼进 net.JoinHostPort 之后只剩一句
// 「拨号失败」，用户会去查网络而不是查自己填的值。
func TestNormalizeHost(t *testing.T) {
	ok := []struct{ in, want string }{
		{"", ""},
		{" 192.168.1.20 ", "192.168.1.20"},
		{"0.0.0.0", "0.0.0.0"},
		{"::", "::"},
		{"fe80::1", "fe80::1"},
		{"en0", "en0"},
		{"my-mac.local", "my-mac.local"},
	}
	for _, tc := range ok {
		got, err := NormalizeHost("phoneHost", tc.in)
		if err != nil {
			t.Fatalf("%q 应合法: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q → %q，期望 %q", tc.in, got, tc.want)
		}
	}

	bad := map[string]string{
		"192.168.1.20:10922": "端口",
		"[::1]:10922":        "端口",
		"http://1.2.3.4":     "地址本身",
		"192.168.1.20 备用":    "地址本身",
		"1.2.3.4:5:6":        "主机名",
	}
	for in, want := range bad {
		err := func() error {
			_, err := NormalizeHost("phoneHost", in)
			return err
		}()
		if err == nil {
			t.Fatalf("%q 应被拒绝", in)
		}
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q 的错误应提到 %q，实际 %v", in, want, err)
		}
	}
}

func TestNormalizeRejectsPhoneHostWithPort(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PhoneHost = "192.168.1.20:10922"
	err := cfg.Normalize()
	if err == nil || !strings.Contains(err.Error(), "端口") {
		t.Fatalf("带端口的手机地址应被拒绝，实际 %v", err)
	}
}

// 绑定地址允许填网卡名，归一化不能把它当成非法值冲掉。
func TestNormalizeKeepsIfaceNamesForBindHosts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = ModeHU
	cfg.ProbeBindHost = " en0 "
	cfg.DialBindHost = " en0 "
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("网卡名应被接受: %v", err)
	}
	if cfg.ProbeBindHost != "en0" || cfg.DialBindHost != "en0" {
		t.Fatalf("网卡名应被保留并去空白: probe=%q dial=%q", cfg.ProbeBindHost, cfg.DialBindHost)
	}
}

func TestCtrlCodecFollowsTrailerPolicy(t *testing.T) {
	cfg := DefaultConfig()
	if codec := cfg.CtrlCodec(); codec.Policy != protocol.TrailerToken || codec.RequestToken != 2015 || codec.ReplyToken != 0 {
		t.Fatalf("默认编解码器不对: %+v", codec)
	}
	cfg.TrailerPolicy = "lenXorType"
	if codec := cfg.CtrlCodec(); codec.Policy != protocol.TrailerLenXorType {
		t.Fatalf("lenXorType 策略未生效: %+v", codec)
	}
}
