package protocol

// 端口常量（docs/01easyconn_cast/03-线协议速查.md §1，docs/projection-protocol.md §3.1）。
//
// 探针口在车机侧监听，其余三口都在手机侧监听、由车机主动 connect。
const (
	ProbePort uint16 = 10930 // 车 listen，一次性

	MediaProjectCtrlPort uint16 = 10921 // MediaProject 本机桥 ctrl
	MediaProjectDataPort uint16 = 10920 // MediaProject 本机桥 data
	PXCPort              uint16 = 10922 // PXC C2P + P2C

	RVCtrlPort uint16 = 10711 // Protocol.RV_CTRL_PORT
	RVDataPort uint16 = 10710 // Protocol.RV_DATA_PORT
)

// ProbeBindRetries 是车端 bind 探针口失败后的 +1 重试次数上限。
const ProbeBindRetries = 10

// PortVariant 选择两套端口变体之一。
type PortVariant string

const (
	// VariantMediaProject 是 03 速查里的默认组合 10921/10920。
	VariantMediaProject PortVariant = "mediaProject"
	// VariantRV 是 docs/projection-protocol.md §3.1 的 RV 组合 10711/10710。
	VariantRV PortVariant = "rv"
)

// PortSet 是一次会话用到的全部端口。
type PortSet struct {
	Variant  PortVariant
	Probe    uint16
	PXC      uint16
	Ctrl     uint16
	Data     uint16
	CtrlName string
	DataName string
}

// Ports 返回指定变体的端口组合；未知变体回落到 MediaProject。
func Ports(variant PortVariant) PortSet {
	if variant == VariantRV {
		return PortSet{
			Variant:  VariantRV,
			Probe:    ProbePort,
			PXC:      PXCPort,
			Ctrl:     RVCtrlPort,
			Data:     RVDataPort,
			CtrlName: "RV Ctrl",
			DataName: "RV Data",
		}
	}
	return PortSet{
		Variant:  VariantMediaProject,
		Probe:    ProbePort,
		PXC:      PXCPort,
		Ctrl:     MediaProjectCtrlPort,
		Data:     MediaProjectDataPort,
		CtrlName: "Mirror Ctrl",
		DataName: "Mirror Data",
	}
}

// ServiceType 是 mDNS 主路径服务类型（不是 _CarControl._tcp）。
const ServiceType = "_EasyConn._tcp"

// ServiceInstance 是 Android MDNSClient 唯一接受的服务名，允许尾缀 " (N)"。
const ServiceInstance = "EasyConn"
