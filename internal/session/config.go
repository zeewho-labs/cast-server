// Package session 定义车机/手机模拟器共用的配置与状态词汇表。
// 放在独立包里是为了让 engine / hu / phone 都能引用它而不产生循环依赖。
package session

import (
	"fmt"
	"net"
	"strings"

	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/protocol"
)

// Mode 是运行角色。
type Mode string

const (
	// ModeHU 只跑车机模拟器，连接真机手机客户端。
	ModeHU Mode = "hu"
	// ModePhone 只跑手机模拟器，等真车或另一台工具连进来。
	ModePhone Mode = "phone"
	// ModeLoopback 同机跑双角色，做端到端协议自测。
	ModeLoopback Mode = "loopback"
)

// PlaysVehicle 表示该角色下本进程自己在扮演车机（会 listen 探针口等别人来探）。
//
// 用来挡住「自己找自己」：扮演车机时再去探网关找车机没有意义，而且这台机器上
// 只要有 VPN 隧道被系统列成默认路由，探到的就是本进程自己的探针口。
func (m Mode) PlaysVehicle() bool { return m == ModeHU || m == ModeLoopback }

// Label 返回中文角色名。
func (m Mode) Label() string {
	switch m {
	case ModeHU:
		return "车机(HU)模拟器"
	case ModePhone:
		return "手机模拟器"
	case ModeLoopback:
		return "loopback 自测"
	default:
		return string(m)
	}
}

// Config 是全部可调参数，直接与前端表单一一对应。
type Config struct {
	Mode        Mode                 `json:"mode"`
	PortVariant protocol.PortVariant `json:"portVariant"`

	// PhoneHost 是手填的手机地址；留空时完全依赖探针自动学习。
	PhoneHost string `json:"phoneHost"`
	// PhoneAddrPolicy 决定自动学习与手填地址的优先级，默认 learnFirst。
	PhoneAddrPolicy PhoneAddrPolicy `json:"phoneAddrPolicy"`
	// AllowSelfProbe 允许从本机非虚拟局域网网卡（如 en0/en1）入站探针学习手机地址，
	// 用于同一台 Mac 上跑 iOS Simulator（共享宿主局域网 IP）联调；
	// 虚拟/隧道网卡（utun* 等）仍会被拒绝。默认 false 保持严格防自探。
	AllowSelfProbe bool `json:"allowSelfProbe"`
	// ProbeBindHost 是车机探针监听地址，可填 IP 或网卡名（en0）；0.0.0.0 = 所有网卡。
	ProbeBindHost string `json:"probeBindHost"`
	// DialBindHost 是车机回连手机三口时绑定的本地源地址，同样可填 IP 或网卡名。
	//
	// 留空 = 由系统路由表挑。本机跑着 Clash TUN 之类的隧道时那一挑经常挑错：默认路由
	// 指向 utun，内核给出隧道里的源地址，回连手机的包有去无回。把它钉在真实局域网卡
	// 上（dialBindHost=en0）就绕开了这一步。
	DialBindHost string `json:"dialBindHost"`
	ProbePort    int    `json:"probePort"`
	PXCPort      int    `json:"pxcPort"`
	CtrlPort     int    `json:"ctrlPort"`
	DataPort     int    `json:"dataPort"`

	// 采集配置（Mirror Ctrl config(16) 的 32B 载荷）。
	Width         int  `json:"width"`
	Height        int  `json:"height"`
	FPS           int  `json:"fps"`
	BitRate       int  `json:"bitRate"`
	Encoder       int  `json:"encoder"`
	Orientation   int  `json:"orientation"`
	TouchMode     int  `json:"touchMode"`
	SupportExtend bool `json:"supportExtend"`
	// SendConfigExtend 控制是否发可选的 configExtend(96)。
	SendConfigExtend bool `json:"sendConfigExtend"`
	// SendGetVersion 控制是否在 config 之前发 getVersion(48)。
	SendGetVersion bool `json:"sendGetVersion"`

	// 线协议策略。
	XorKey        uint32 `json:"xorKey"`
	TrailerPolicy string `json:"trailerPolicy"` // token | lenXorType
	RequestToken  uint32 `json:"requestToken"`
	ReplyToken    uint32 `json:"replyToken"`
	StrictTrailer bool   `json:"strictTrailer"`
	// SendConnectType 控制是否先发 0x10000 ConnectType bootstrap。
	SendConnectType bool `json:"sendConnectType"`
	// SendExtraBandwidth 控制是否在 clientInfo 之后发 0x10690。
	// iOS 客户端收到它才会取消 P2C bootstrap 超时，默认必须开。
	SendExtraBandwidth bool `json:"sendExtraBandwidth"`

	// 车机身份（ClientInfo 0x10010 与 mDNS TXT）。
	HUID              string `json:"huid"`
	HUName            string `json:"huName"`
	UUID              string `json:"uuid"`
	Package           string `json:"package"`
	Channel           string `json:"channel"`
	Flavor            int    `json:"flavor"`
	CarBrand          string `json:"carBrand"`
	CarModel          string `json:"carModel"`
	SupportFunction   int    `json:"supportFunction"`
	SupportConnect    int    `json:"supportConnect"`
	TransportType     int    `json:"transportType"`
	VerifyHUID        bool   `json:"verifyHuid"`
	ConfigCarriesHUID bool   `json:"configCarriesHuid"`

	// mDNS。
	AdvertiseMDNS   bool   `json:"advertiseMdns"`
	ServiceInstance string `json:"serviceInstance"`
	MDNSHostname    string `json:"mdnsHostname"`

	// 网关探针（自动发现真实车机的主路径）。
	AutoProbeGateway        bool `json:"autoProbeGateway"`
	GatewayProbeTimeoutMs   int  `json:"gatewayProbeTimeoutMs"`
	GatewayProbeConcurrency int  `json:"gatewayProbeConcurrency"`
	GatewayWatchIntervalMs  int  `json:"gatewayWatchIntervalMs"`
	// GatewayIncludeKnown 控制是否把文档里的真机地址 192.168.0.1 也探一遍。
	GatewayIncludeKnown bool `json:"gatewayIncludeKnown"`
	// PhoneProbeGateway 让手机模拟器启动时先做一轮网关探测来找真车；
	// loopback 自测下不生效，那里用固定的 PhoneProbeHost 保证确定性。
	PhoneProbeGateway bool `json:"phoneProbeGateway"`

	// 超时与节奏（毫秒）。
	ConnectTimeoutMs int `json:"connectTimeoutMs"`
	// DialAttempts 是车机回连手机某一个口的最大尝试次数（含第一次）；1 = 不重试。
	// 只有瞬时可恢复的失败才会用掉重试次数，见 internal/hu 的 isTransientDialError。
	DialAttempts int `json:"dialAttempts"`
	// DialRetryDelayMs 是两次尝试之间的间隔。取值要小到「比用户重新点一次探测更快」，
	// 又要大到足够让一次 ARP 请求跑完一个来回。
	DialRetryDelayMs int `json:"dialRetryDelayMs"`
	// AuthResultTimeoutMs 是建 Mirror Ctrl 之前等 P2C 通道上 authResult 的上限。
	// 等不到不算致命（手机可能在等用户确认 HUID），超时只告警并继续往下试。
	AuthResultTimeoutMs int  `json:"authResultTimeoutMs"`
	CtrlTimeoutMs       int  `json:"ctrlTimeoutMs"`
	PXCTimeoutMs        int  `json:"pxcTimeoutMs"`
	HeartbeatMs         int  `json:"heartbeatMs"`
	CtrlHeartbeatMs     int  `json:"ctrlHeartbeatMs"`
	PullIntervalMs      int  `json:"pullIntervalMs"`
	PullTimeoutMs       int  `json:"pullTimeoutMs"`
	AutoReconnect       bool `json:"autoReconnect"`
	ReconnectDelayMs    int  `json:"reconnectDelayMs"`

	// 码流落盘。
	RecordStream bool   `json:"recordStream"`
	OutputDir    string `json:"outputDir"`
	// MaxStreamMB 是单个码流文件的上限，写满就停止录制并告警。
	// 0 表示不限，但强烈不建议：回环上一秒能拉上万帧，几分钟就能写满磁盘。
	MaxStreamMB int `json:"maxStreamMb"`

	// 手机模拟器。
	PhoneAutoProbe       bool   `json:"phoneAutoProbe"`
	PhoneProbeHost       string `json:"phoneProbeHost"`
	PhoneType            string `json:"phoneType"`
	PhonePackage         string `json:"phonePackage"`
	PhoneSourcePath      string `json:"phoneSourcePath"`
	PhoneAdvanceFrames   bool   `json:"phoneAdvanceFrames"`
	PhoneListenHost      string `json:"phoneListenHost"`
	PhoneTokenInReply    uint32 `json:"phoneTokenInReply"`
	PhoneEmitHUIDProof   bool   `json:"phoneEmitHuidProof"`
	PhoneCaptureWidth    int    `json:"phoneCaptureWidth"`
	PhoneCaptureHeight   int    `json:"phoneCaptureHeight"`
	PhoneStarveFirstPull bool   `json:"phoneStarveFirstPull"`

	LogLevel string `json:"logLevel"`
}

// DefaultConfig 返回一份可直接跑 loopback 自测的默认配置。
func DefaultConfig() Config {
	ports := protocol.Ports(protocol.VariantMediaProject)
	return Config{
		Mode:            ModeLoopback,
		PortVariant:     protocol.VariantMediaProject,
		PhoneHost:       "127.0.0.1",
		PhoneAddrPolicy: PolicyLearnFirst,
		ProbeBindHost:   "0.0.0.0",
		ProbePort:       int(ports.Probe),
		PXCPort:         int(ports.PXC),
		CtrlPort:        int(ports.Ctrl),
		DataPort:        int(ports.Data),

		Width:            1024,
		Height:           600,
		FPS:              30,
		BitRate:          int(protocol.DefaultBitRate),
		Encoder:          int(protocol.H264Codec),
		Orientation:      0,
		TouchMode:        1,
		SupportExtend:    true,
		SendConfigExtend: true,
		SendGetVersion:   true,

		XorKey:             0,
		TrailerPolicy:      protocol.TrailerToken.String(),
		RequestToken:       protocol.DefaultRequestToken,
		ReplyToken:         protocol.DefaultReplyToken,
		StrictTrailer:      false,
		SendConnectType:    true,
		SendExtraBandwidth: true,

		HUID:              "HU-ZEEHO-SIM-0001",
		HUName:            "ZEEHO-SIM",
		UUID:              "00000000-0000-4000-8000-000000000001",
		Package:           "com.cfmoto",
		Channel:           "default",
		Flavor:            65537,
		CarBrand:          "ZEEHO",
		CarModel:          "AE5-SIM",
		SupportFunction:   128,
		SupportConnect:    8,
		TransportType:     protocol.TransportAndroid,
		VerifyHUID:        true,
		ConfigCarriesHUID: false,

		AdvertiseMDNS:   true,
		ServiceInstance: protocol.ServiceInstance,

		AutoProbeGateway:        true,
		GatewayProbeTimeoutMs:   600,
		GatewayProbeConcurrency: 16,
		GatewayWatchIntervalMs:  4000,
		GatewayIncludeKnown:     true,
		PhoneProbeGateway:       true,

		ConnectTimeoutMs: 3000,
		// 手机刚从 Wi-Fi 省电态醒来时第一次 dial 会被系统立刻判成 no route to host
		// （ARP 还没解出 MAC），再试一次通常就通了。3 次 × 400ms 最坏多花 0.8s，
		// 远小于让用户回到手机上重新探一次的代价。
		DialAttempts:        3,
		DialRetryDelayMs:    400,
		AuthResultTimeoutMs: 5000,
		CtrlTimeoutMs:       5000,
		PXCTimeoutMs:        5000,
		HeartbeatMs:         2000,
		CtrlHeartbeatMs:     2000,
		// 按请求帧率配速。真车按显示刷新拉流，不会「能拉多快拉多快」；
		// 回环上不配速会跑到上万 fps，几分钟就能写满磁盘。0 = 不限速，仅压测用。
		PullIntervalMs:   33,
		PullTimeoutMs:    3000,
		AutoReconnect:    false,
		ReconnectDelayMs: 2000,

		RecordStream: true,
		OutputDir:    media.DefaultOutputDir(),
		MaxStreamMB:  512,

		PhoneAutoProbe:     true,
		PhoneProbeHost:     "127.0.0.1",
		PhoneType:          "Android",
		PhonePackage:       "com.cfmoto",
		PhoneAdvanceFrames: true,
		PhoneListenHost:    "0.0.0.0",
		PhoneTokenInReply:  0,
		PhoneEmitHUIDProof: true,
		PhoneCaptureWidth:  1024,
		PhoneCaptureHeight: 600,

		LogLevel: "debug",
	}
}

// ApplyVariant 按端口变体重置三个业务口，保留其它字段。
func (c Config) ApplyVariant(variant protocol.PortVariant) Config {
	ports := protocol.Ports(variant)
	c.PortVariant = ports.Variant
	c.PXCPort = int(ports.PXC)
	c.CtrlPort = int(ports.Ctrl)
	c.DataPort = int(ports.Data)
	c.ProbePort = int(ports.Probe)
	return c
}

// Normalize 补齐空值并做范围钳位，返回校验错误。
func (c *Config) Normalize() error {
	switch c.Mode {
	case ModeHU, ModePhone, ModeLoopback:
	default:
		return fmt.Errorf("session: 未知运行角色 %q", c.Mode)
	}
	if c.PortVariant != protocol.VariantRV {
		c.PortVariant = protocol.VariantMediaProject
	}
	// 地址类字段先清洗一遍：带端口、带空格的值拼进 net.JoinHostPort 之后只会得到
	// 一句「拨号失败」，把手滑伪装成网络问题。
	for _, item := range []struct {
		name string
		ptr  *string
	}{
		{"phoneHost", &c.PhoneHost},
		{"phoneProbeHost", &c.PhoneProbeHost},
		{"probeBindHost", &c.ProbeBindHost},
		{"dialBindHost", &c.DialBindHost},
		{"phoneListenHost", &c.PhoneListenHost},
	} {
		clean, err := NormalizeHost(item.name, *item.ptr)
		if err != nil {
			return fmt.Errorf("session: %w", err)
		}
		*item.ptr = clean
	}
	fallback := protocol.Ports(c.PortVariant)
	if c.ProbePort <= 0 || c.ProbePort > 65535 {
		c.ProbePort = int(fallback.Probe)
	}
	if c.PXCPort <= 0 || c.PXCPort > 65535 {
		c.PXCPort = int(fallback.PXC)
	}
	if c.CtrlPort <= 0 || c.CtrlPort > 65535 {
		c.CtrlPort = int(fallback.Ctrl)
	}
	if c.DataPort <= 0 || c.DataPort > 65535 {
		c.DataPort = int(fallback.Data)
	}
	if c.ProbeBindHost == "" {
		c.ProbeBindHost = "0.0.0.0"
	}
	if c.PhoneListenHost == "" {
		c.PhoneListenHost = "0.0.0.0"
	}
	if !c.PhoneAddrPolicy.Valid() {
		c.PhoneAddrPolicy = PolicyLearnFirst
	}
	if c.Mode != ModeHU && c.PhoneHost == "" {
		c.PhoneHost = "127.0.0.1"
	}
	// 只认手填却没填，这条链路根本走不通，早点报错比等超时好。
	if c.Mode == ModeHU && c.PhoneHost == "" && c.PhoneAddrPolicy == PolicyManualOnly {
		return fmt.Errorf("session: 策略是「仅手填」但没填手机 IP；改成自动学习或补上地址")
	}
	if c.PhoneProbeHost == "" {
		c.PhoneProbeHost = "127.0.0.1"
	}
	if c.Width <= 0 {
		c.Width = 1024
	}
	if c.Height <= 0 {
		c.Height = 600
	}
	if c.FPS <= 0 {
		c.FPS = int(protocol.DefaultWantFPS)
	}
	if c.BitRate <= 0 {
		c.BitRate = int(protocol.DefaultBitRate)
	}
	if c.Encoder <= 0 {
		c.Encoder = int(protocol.DefaultWantEncoder)
	}
	if c.PhoneCaptureWidth <= 0 {
		c.PhoneCaptureWidth = c.Width
	}
	if c.PhoneCaptureHeight <= 0 {
		c.PhoneCaptureHeight = c.Height
	}
	if c.HUID == "" {
		c.HUID = "HU-ZEEHO-SIM-0001"
	}
	if c.Package == "" {
		c.Package = "com.cfmoto"
	}
	if c.PhoneType == "" {
		c.PhoneType = "Android"
	}
	if c.PhonePackage == "" {
		c.PhonePackage = c.Package
	}
	if c.ServiceInstance == "" {
		c.ServiceInstance = protocol.ServiceInstance
	}
	if c.OutputDir == "" {
		c.OutputDir = media.DefaultOutputDir()
	}
	clampMs(&c.ConnectTimeoutMs, 500, 60_000, 3000)
	// 上限压到 10：这条路径是「等手机醒过来」，重试再多也不如让手机重新探一次；
	// 无限重试反而会把「连不上」这件事从日志里藏起来。
	if c.DialAttempts <= 0 || c.DialAttempts > 10 {
		c.DialAttempts = 3
	}
	clampMs(&c.DialRetryDelayMs, 50, 5_000, 400)
	clampMs(&c.AuthResultTimeoutMs, 500, 60_000, 5000)
	clampMs(&c.CtrlTimeoutMs, 500, 60_000, 5000)
	clampMs(&c.PXCTimeoutMs, 500, 60_000, 5000)
	clampMs(&c.HeartbeatMs, 200, 60_000, 2000)
	clampMs(&c.CtrlHeartbeatMs, 200, 60_000, 2000)
	clampMs(&c.PullTimeoutMs, 200, 60_000, 3000)
	clampMs(&c.ReconnectDelayMs, 200, 60_000, 2000)
	// 探针探活不需要等满车端那 3s；上限也别太大，否则一轮扫描要拖很久。
	clampMs(&c.GatewayProbeTimeoutMs, 100, 5_000, 600)
	clampMs(&c.GatewayWatchIntervalMs, 1_000, 60_000, 4000)
	if c.GatewayProbeConcurrency <= 0 || c.GatewayProbeConcurrency > 128 {
		c.GatewayProbeConcurrency = 16
	}
	if c.PullIntervalMs < 0 || c.PullIntervalMs > 10_000 {
		c.PullIntervalMs = 33
	}
	if c.MaxStreamMB < 0 || c.MaxStreamMB > 100_000 {
		c.MaxStreamMB = 512
	}
	if _, ok := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}[strings.ToLower(c.LogLevel)]; !ok {
		c.LogLevel = "debug"
	} else {
		c.LogLevel = strings.ToLower(c.LogLevel)
	}
	if _, ok := protocol.TransportTypeForPhone(c.PhoneType); !ok {
		return fmt.Errorf("session: phoneType=%q 不被车端识别（只接受 Android / iOS）", c.PhoneType)
	}
	return nil
}

// NormalizeHost 清洗一个「地址」类配置项：去掉两端空白，挡住带端口、带路径这两种手滑。
//
// 刻意不强制必须是 IP 字面量：探针监听地址与回连源地址还接受网卡名（en0），
// 手机地址在 hosts 里配了别名时也有人直接填主机名。但带端口的值一定是错的 ——
// 端口有自己的配置项，混进来只会拼出 192.168.1.20:10930:10922 这种东西。
func NormalizeHost(field, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if strings.ContainsAny(value, " \t/\\") {
		return "", fmt.Errorf("%s %q 只填地址本身，不要带空格或路径", field, value)
	}
	if net.ParseIP(value) != nil {
		return value, nil
	}
	if host, port, err := net.SplitHostPort(value); err == nil && port != "" {
		return "", fmt.Errorf("%s %q 不要带端口（端口是单独的配置项），填 %s 就行", field, value, host)
	}
	if strings.Contains(value, ":") {
		return "", fmt.Errorf("%s %q 既不是合法 IP 也不像主机名或网卡名", field, value)
	}
	return value, nil
}

func clampMs(value *int, lo, hi, fallback int) {
	if *value == 0 {
		*value = fallback
		return
	}
	if *value < lo {
		*value = lo
	}
	if *value > hi {
		*value = hi
	}
}

// CtrlCodec 按配置构造 Mirror Ctrl 编解码器。
func (c Config) CtrlCodec() protocol.CtrlCodec {
	return protocol.CtrlCodec{
		Policy:        protocol.ParseTrailerPolicy(c.TrailerPolicy),
		RequestToken:  c.RequestToken,
		ReplyToken:    c.ReplyToken,
		StrictTrailer: c.StrictTrailer,
	}
}
