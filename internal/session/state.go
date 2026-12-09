package session

import (
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
)

// RoleState 是单个角色的运行快照。
type RoleState struct {
	Role    string     `json:"role"`
	Running bool       `json:"running"`
	Phase   string     `json:"phase"`
	Detail  string     `json:"detail"`
	Steps   []obs.Step `json:"steps"`
	// Listening 列出该角色实际监听成功的端口。
	Listening []ListenInfo `json:"listening"`
	// Peers 记录当前活跃连接。
	Peers []PeerInfo `json:"peers"`
	Error string     `json:"error"`
}

// ListenInfo 描述一个监听端口。
type ListenInfo struct {
	Label string `json:"label"`
	Addr  string `json:"addr"`
}

// PeerInfo 描述一条已建立的 TCP 通道。
type PeerInfo struct {
	Label  string `json:"label"`
	Local  string `json:"local"`
	Remote string `json:"remote"`
}

// Snapshot 是推给前端的整体状态。
type Snapshot struct {
	Running   bool         `json:"running"`
	Mode      Mode         `json:"mode"`
	StartedAt int64        `json:"startedAt"`
	HU        *RoleState   `json:"hu"`
	Phone     *RoleState   `json:"phone"`
	Stats     media.Stats  `json:"stats"`
	Ports     PortsInfo    `json:"ports"`
	LastError string       `json:"lastError"`
	Discovery []MDNSRecord `json:"discovery"`
	// Gateway 是网关探针（主发现路径）的最近一轮结果。
	Gateway GatewayScan `json:"gateway"`
	// PhoneAddr 是车机模拟器当前生效的手机地址及其来源。
	PhoneAddr PhoneAddrState `json:"phoneAddr"`
}

// PortsInfo 是当前生效的端口组合，前端直接展示。
type PortsInfo struct {
	Variant string `json:"variant"`
	// Probe 是配置里要求的探针口。
	Probe int `json:"probe"`
	// ProbeActual 是探针口实际 bind 到的端口；没在监听时等于 Probe。
	ProbeActual int `json:"probeActual"`
	// ProbeShifted 表示实际端口被顺延过 —— 手机侧必须改填 ProbeActual。
	ProbeShifted bool   `json:"probeShifted"`
	PXC          int    `json:"pxc"`
	Ctrl         int    `json:"ctrl"`
	Data         int    `json:"data"`
	CtrlName     string `json:"ctrlName"`
	DataName     string `json:"dataName"`
}

// ProbePortStatus 比较探针口的「配置值」与「实际 bind 到的值」。
//
// 车端 bind 探针口失败会 +1 顺延最多 10 次（docs/01easyconn_cast/03-线协议速查.md §1），
// 本工具照做。顺延本身是对的，**静默**顺延才害人：一个残留进程占着 10930，这次就跑到
// 10931 上，而手机那边还在按 10930 探 —— 现象是「明明起来了却连不上」，而界面上偏偏
// 还写着「生效端口 10930」。所以生效端口一律以实际 bind 结果示人，并且要能标出被顺延过。
//
// bound <= 0 表示还没开始监听，这时只有配置值可谈，不算顺延。
func ProbePortStatus(configured, bound int) (actual int, shifted bool) {
	if bound <= 0 {
		return configured, false
	}
	return bound, bound != configured
}

// MDNSRecord 是一条 mDNS 浏览结果。
type MDNSRecord struct {
	Instance string   `json:"instance"`
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Addrs    []string `json:"addrs"`
	TXT      []string `json:"txt"`
	SeenAt   int64    `json:"seenAt"`
}

// NetInterface 是一张本机网卡，用于提示用户该填哪个 IP。
type NetInterface struct {
	Name  string   `json:"name"`
	Up    bool     `json:"up"`
	Addrs []string `json:"addrs"`
}
