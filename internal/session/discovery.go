package session

// CandidateSource 标明一个探测候选是怎么来的，UI 上要显示，便于判断哪条路径生效。
type CandidateSource string

const (
	// SourceDefaultRoute 来自系统默认路由表（jackpal/gateway）。
	SourceDefaultRoute CandidateSource = "defaultRoute"
	// SourceSubnetGuess 是按活动网卡所在网段推断的 .1。
	SourceSubnetGuess CandidateSource = "subnetGuess"
	// SourceKnown 是文档里出现过的真机值（docs/projection-protocol.md §7.4 的 192.168.0.1）。
	SourceKnown CandidateSource = "known"
	// SourceManual 是配置里手填的地址。
	SourceManual CandidateSource = "manual"
)

// Label 返回中文来源标签。
func (s CandidateSource) Label() string {
	switch s {
	case SourceDefaultRoute:
		return "默认路由"
	case SourceSubnetGuess:
		return "网段推断"
	case SourceKnown:
		return "已知值"
	case SourceManual:
		return "手动填写"
	default:
		return string(s)
	}
}

// ProbeCandidate 是一个待探测的车机候选地址。
type ProbeCandidate struct {
	IP     string          `json:"ip"`
	Source CandidateSource `json:"source"`
	// Iface 是推断出该候选的网卡名（默认路由/手填时可能为空）。
	Iface string `json:"iface"`
}

// ProbeResult 是对单个候选地址的探测结论。
//
// 一个候选对应一条结果而不是十条：车机只会 bind 到 10930..10939 中的一个，
// 命中即停，未命中就把最后一次失败原因汇总进 Error。
type ProbeResult struct {
	IP     string          `json:"ip"`
	Source CandidateSource `json:"source"`
	Iface  string          `json:"iface"`
	// Hit 为真表示完成了 0x70000010 → 0x70000011 的探针握手，可判定为 EasyConn 车机。
	Hit bool `json:"hit"`
	// Port 是命中的探针端口；未命中时为 0。
	Port       int    `json:"port"`
	PortsTried int    `json:"portsTried"`
	RTTMs      int64  `json:"rttMs"`
	Status     string `json:"status"`
	Reserved   uint32 `json:"reserved"`
	// ACKPayload 是 ACK 帧的 body 原文，真机可能在这里带额外信息。
	ACKPayload string `json:"ackPayload"`
	Error      string `json:"error"`
	At         int64  `json:"at"`
	// Self 为真表示这个地址是本机某张非 loopback 网卡上的地址：握手确实完成了，
	// 但对面是本进程自己（扮演车机时会 listen 探针口），不能当成「发现了车机」。
	Self bool `json:"self"`
	// SelfIface 是命中本机时对应的网卡名，便于一眼看出是哪条隧道/网卡。
	SelfIface string `json:"selfIface"`
}

// SSIDState 描述当前 Wi-Fi 判定，用于在 UI 上提示「是否已在车机热点」。
type SSIDState string

const (
	// SSIDVehicleHotspot 表示 SSID 匹配 ZEEHO*，大概率已在车机热点上。
	SSIDVehicleHotspot SSIDState = "vehicleHotspot"
	// SSIDOther 表示读到了 SSID 但不像车机热点。
	SSIDOther SSIDState = "other"
	// SSIDUnavailable 表示本机拿不到 SSID（权限/平台限制），不代表出错。
	SSIDUnavailable SSIDState = "unavailable"
)

// GatewayScan 是一轮网关探针的完整结果，直接推给前端。
type GatewayScan struct {
	// Running 为真表示正在探测中。
	Running    bool  `json:"running"`
	At         int64 `json:"at"`
	DurationMs int64 `json:"durationMs"`
	// PortFrom/PortTo 是本轮探测覆盖的端口区间。
	PortFrom  int           `json:"portFrom"`
	PortTo    int           `json:"portTo"`
	TimeoutMs int           `json:"timeoutMs"`
	SSID      string        `json:"ssid"`
	SSIDState SSIDState     `json:"ssidState"`
	Results   []ProbeResult `json:"results"`
	Hits      int           `json:"hits"`
	// SelfHits 是「命中的其实是本机自己」的个数，UI 与提示要把它和真命中区分开。
	SelfHits int    `json:"selfHits"`
	Error    string `json:"error"`
	// Hint 是给用户的可操作提示；探不到时必须非空，不能静默失败。
	Hint string `json:"hint"`
	// Trigger 说明本轮是怎么触发的：startup / manual / netChange。
	Trigger string `json:"trigger"`
}

// FirstHit 返回第一个可以当成车机使用的命中结果。
//
// 命中本机自己的那些行不算：它们是本进程扮演车机时被自家探针口应答出来的，
// 拿它去启动手机模拟器只会自己连自己。
func (g GatewayScan) FirstHit() (ProbeResult, bool) {
	for _, result := range g.Results {
		if result.Hit && !result.Self {
			return result, true
		}
	}
	return ProbeResult{}, false
}
