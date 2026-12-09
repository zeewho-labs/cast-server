package protocol

import "fmt"

// PXC / CmdBase 命令字（docs/01easyconn_cast/03-线协议速查.md §2；easyconn-pi/src/protocol.rs）。
const (
	CmdProbe      uint32 = 0x7000_0010 // 探针（手机→车），body {"phoneType","packageName"}
	CmdProbeReply uint32 = 0x7000_0011 // 探针 ACK（车→手机），body {"status":"true"}；ACK 后车关 fd

	CmdHeartbeat      uint32 = 0x7000_0000
	CmdHeartbeatReply uint32 = 0x7000_0001 // C2P 必须回 ACK type，禁止 echo 0x70000000
	CmdAuthPending    uint32 = 0x7000_0020 // 勿回；车端 Auth -7
	CmdAuthFail       uint32 = 0x8000_0030

	CmdConnectType      uint32 = 0x0001_0000 // C2P bootstrap
	CmdConnectTypeReply uint32 = 0x0001_0001
	CmdP2CConnect       uint32 = 0x0002_0000
	CmdP2CConnectReply  uint32 = 0x0002_0001

	CmdClientInfo      uint32 = 0x0001_0010
	CmdClientInfoReply uint32 = 0x0001_0011

	// 车机在 clientInfo reply 之后主动发 0x10690，手机必须回 0x10691 空 body，
	// 否则车端判定握手未完成。载荷 {"usbSpeed":n,"wifiSpeed":n}。
	CmdExtraBandwidth      uint32 = 0x0001_0690
	CmdExtraBandwidthReply uint32 = 0x0001_0691

	CmdAuthResult uint32 = 0x0002_0010 // 手机→车 {"authOk":true}，只在 P2C 通道下发
	CmdPXCError   uint32 = 0x8000_0020 // 载荷为错误串
	CmdDisconnect uint32 = 0x0002_0150

	// 手机在 P2C 通道上单向通知的状态（Android ECP_P2C_APPSTATUS_*）。
	// iOS 侧 authResult 发完就紧跟这两组（EasyConnCoordinator.sendCurrentPhoneAppStatus /
	// sendCurrentPhoneScreenLockStatus），车机只需记录，不回包。
	CmdAppStatusForeground uint32 = 0x0002_0020
	CmdAppStatusBackground uint32 = 0x0002_0030
	CmdScreenLocked        uint32 = 0x0002_0040
	CmdScreenUnlocked      uint32 = 0x0002_0050

	CmdMirrorControl uint32 = 0x0002_0590 // iOS 侧 {"control":0|1}，数值枚举真机未钉死
	CmdMirrorState   uint32 = 0x0002_0430
)

// Mirror Ctrl 命令字（u16，docs/01easyconn_cast/03-线协议速查.md §3）。
const (
	CtrlConfigCapture      uint16 = 16
	CtrlConfigCaptureReply uint16 = 17
	CtrlScreenEvent        uint16 = 32 // 触控/按键回注
	CtrlGetVersion         uint16 = 48
	CtrlGetVersionReply    uint16 = 49
	CtrlHeartbeat          uint16 = 64
	CtrlHeartbeatReply     uint16 = 65
	CtrlConfigExtend       uint16 = 96
	CtrlConfigExtendReply  uint16 = 97
	CtrlDataStart          uint16 = 112
	CtrlDataStartReply     uint16 = 113
	CtrlDataNext           uint16 = 114 // 仅 Mirror Data 口使用
	CtrlExecuteShell       uint16 = 272
	CtrlExecuteShellReply  uint16 = 273

	CtrlReplyErrorCmd   uint16 = 32513 // 0x7F01 读/初始化异常
	CtrlReplyUnsupport  uint16 = 32514 // 0x7F02 不支持
	CtrlReplyUnauth     uint16 = 32515 // 0x7F03 鉴权失败
	CtrlReplyInvalidCfg uint16 = 32516 // 0x7F04 配置非法
	CtrlReplyInitFailed uint16 = 32517 // 0x7F05 init failed
	CtrlReplyCancel     uint16 = 32518 // 0x7F06 取消
)

// ScreenEventHeaderWord 是文档 03 §3 里写作 "0x120020 触控 26B" 的那个值。
//
// 文档把它列成 Mirror Ctrl 的 cmd，但 cmdType 只有 u16，0x120020 装不进去。
// 按 8B 短头拆开：低 16 位 0x0020 = 32 = CtrlScreenEvent，高 16 位 0x0012 = 18 = payloadLen，
// 8 + 18 = 26，正好等于文档写的 26B。所以它是「带 18 字节负载的 SCREEN_EVENT 帧头 dword」，
// 不是独立命令。18 = 10B ReqScreenEvent + 8B timespan，与 easyconn-pi 的
// ScreenEvent::decode 接受 10 或 18 字节一致。
const ScreenEventHeaderWord uint32 = 0x0012_0020

// TransportType 由探针 body 的 phoneType 决定（03 速查 §2）。
const (
	TransportAndroid = 2
	TransportIOS     = 6
)

// TransportTypeForPhone 把探针里的 phoneType 映射成车端 transport 值。
// 车端只强制校验 phoneType，未知值返回 0 与 false。
func TransportTypeForPhone(phoneType string) (int, bool) {
	switch phoneType {
	case "Android", "android", "ANDROID":
		return TransportAndroid, true
	case "IOS", "iOS", "ios", "iPhone OS":
		return TransportIOS, true
	default:
		return 0, false
	}
}

// PXCCommandName 返回便于日志阅读的命令名，未知命令返回十六进制。
func PXCCommandName(cmd uint32) string {
	if name, ok := pxcNames[cmd]; ok {
		return name
	}
	return fmt.Sprintf("0x%08x", cmd)
}

// CtrlCommandName 返回便于日志阅读的 Mirror Ctrl 命令名。
func CtrlCommandName(cmd uint16) string {
	if name, ok := ctrlNames[cmd]; ok {
		return name
	}
	return fmt.Sprintf("cmd%d", cmd)
}

var pxcNames = map[uint32]string{
	CmdProbe:               "probe(0x70000010)",
	CmdProbeReply:          "probeAck(0x70000011)",
	CmdHeartbeat:           "heartbeat(0x70000000)",
	CmdHeartbeatReply:      "heartbeatAck(0x70000001)",
	CmdAuthPending:         "authPending(0x70000020)",
	CmdAuthFail:            "authFail(0x80000030)",
	CmdConnectType:         "connectType(0x10000)",
	CmdConnectTypeReply:    "connectTypeAck(0x10001)",
	CmdP2CConnect:          "p2cConnect(0x20000)",
	CmdP2CConnectReply:     "p2cConnectAck(0x20001)",
	CmdClientInfo:          "clientInfo(0x10010)",
	CmdClientInfoReply:     "clientInfoAck(0x10011)",
	CmdExtraBandwidth:      "extraBandwidth(0x10690)",
	CmdExtraBandwidthReply: "extraBandwidthAck(0x10691)",
	CmdAuthResult:          "authResult(0x20010)",
	CmdAppStatusForeground: "appStatusForeground(0x20020)",
	CmdAppStatusBackground: "appStatusBackground(0x20030)",
	CmdScreenLocked:        "screenLocked(0x20040)",
	CmdScreenUnlocked:      "screenUnlocked(0x20050)",
	CmdPXCError:            "pxcError(0x80000020)",
	CmdDisconnect:          "disconnect(0x20150)",
	CmdMirrorControl:       "mirrorControl(0x20590)",
	CmdMirrorState:         "mirrorState(0x20430)",
}

var ctrlNames = map[uint16]string{
	CtrlConfigCapture:      "config(16)",
	CtrlConfigCaptureReply: "configAck(17)",
	CtrlScreenEvent:        "screenEvent(32)",
	CtrlGetVersion:         "getVersion(48)",
	CtrlGetVersionReply:    "getVersionAck(49)",
	CtrlHeartbeat:          "heartbeat(64)",
	CtrlHeartbeatReply:     "heartbeatAck(65)",
	CtrlConfigExtend:       "configExtend(96)",
	CtrlConfigExtendReply:  "configExtendAck(97)",
	CtrlDataStart:          "start(112)",
	CtrlDataStartReply:     "startAck(113)",
	CtrlDataNext:           "dataNext(114)",
	CtrlExecuteShell:       "executeShell(272)",
	CtrlExecuteShellReply:  "executeShellAck(273)",
	CtrlReplyErrorCmd:      "errErrorCmd(0x7F01)",
	CtrlReplyUnsupport:     "errUnsupported(0x7F02)",
	CtrlReplyUnauth:        "errUnauthorized(0x7F03)",
	CtrlReplyInvalidCfg:    "errInvalidConfig(0x7F04)",
	CtrlReplyInitFailed:    "errInitFailed(0x7F05)",
	CtrlReplyCancel:        "errCancel(0x7F06)",
}

// IsCtrlError 判断 Mirror Ctrl 应答是否是错误码族（0x7F0x）。
func IsCtrlError(cmd uint16) bool {
	return cmd >= CtrlReplyErrorCmd && cmd <= CtrlReplyCancel
}
