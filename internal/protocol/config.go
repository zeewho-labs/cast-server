package protocol

import (
	"encoding/binary"
	"fmt"
)

// ReqConfigCaptureLen 是 REQ_RV_CONFIG_CAPTURE(16) 的固定头长度。
const ReqConfigCaptureLen = 32

// ReqConfigCapture 是 32 字节 LE 采集配置（docs/projection-protocol.md §5.6）。
// 32 字节之后可选跟一段 UTF-8 的 encryptedHUID（Base64 字符串）。
type ReqConfigCapture struct {
	DeviceWidth           int16
	DeviceHeight          int16
	WantFPS               uint32 // 0 → 手机端默认 24
	WantEncoder           uint32 // 0 → 视为 1；可协商 1/2/4
	SupportCodec          uint32
	MinQuality            int16
	MaxQuality            int16
	BitRate               uint32 // 0 → 手机端默认 3 Mbps
	CapScreenMode         uint8  // bit1 禁多编码线程 / bit2 软编 / bit3 固定码率
	TouchMode             uint8  // bit0 多点触控
	Orientation           uint8  // 0/1/2；3/4 = 圆屏横/竖变体
	DisplayID             uint8
	VideoType             uint8 // 已弃用但仍占位
	SupportExtendProtocol uint8 // 非 0 时配置应答多 1B
	Reserved              uint16
	EncryptedHUID         string
}

// Encode 序列化为 32 字节 + 可选 encryptedHUID 尾串。
func (r ReqConfigCapture) Encode() []byte {
	out := make([]byte, ReqConfigCaptureLen+len(r.EncryptedHUID))
	binary.LittleEndian.PutUint16(out[0:2], uint16(r.DeviceWidth))
	binary.LittleEndian.PutUint16(out[2:4], uint16(r.DeviceHeight))
	binary.LittleEndian.PutUint32(out[4:8], r.WantFPS)
	binary.LittleEndian.PutUint32(out[8:12], r.WantEncoder)
	binary.LittleEndian.PutUint32(out[12:16], r.SupportCodec)
	binary.LittleEndian.PutUint16(out[16:18], uint16(r.MinQuality))
	binary.LittleEndian.PutUint16(out[18:20], uint16(r.MaxQuality))
	binary.LittleEndian.PutUint32(out[20:24], r.BitRate)
	out[24] = r.CapScreenMode
	out[25] = r.TouchMode
	out[26] = r.Orientation
	out[27] = r.DisplayID
	out[28] = r.VideoType
	out[29] = r.SupportExtendProtocol
	binary.LittleEndian.PutUint16(out[30:32], r.Reserved)
	copy(out[ReqConfigCaptureLen:], r.EncryptedHUID)
	return out
}

// DecodeReqConfigCapture 解析采集配置。
func DecodeReqConfigCapture(b []byte) (ReqConfigCapture, error) {
	if len(b) < ReqConfigCaptureLen {
		return ReqConfigCapture{}, fmt.Errorf("%w: CONFIG_CAPTURE 负载 %dB 少于 32 字节", ErrBadLength, len(b))
	}
	return ReqConfigCapture{
		DeviceWidth:           int16(binary.LittleEndian.Uint16(b[0:2])),
		DeviceHeight:          int16(binary.LittleEndian.Uint16(b[2:4])),
		WantFPS:               binary.LittleEndian.Uint32(b[4:8]),
		WantEncoder:           binary.LittleEndian.Uint32(b[8:12]),
		SupportCodec:          binary.LittleEndian.Uint32(b[12:16]),
		MinQuality:            int16(binary.LittleEndian.Uint16(b[16:18])),
		MaxQuality:            int16(binary.LittleEndian.Uint16(b[18:20])),
		BitRate:               binary.LittleEndian.Uint32(b[20:24]),
		CapScreenMode:         b[24],
		TouchMode:             b[25],
		Orientation:           b[26],
		DisplayID:             b[27],
		VideoType:             b[28],
		SupportExtendProtocol: b[29],
		Reserved:              binary.LittleEndian.Uint16(b[30:32]),
		EncryptedHUID:         string(b[ReqConfigCaptureLen:]),
	}, nil
}

// 手机端在 wantFps / wantEncoder / bitRate 为 0 时套用的默认值
// （docs/projection-protocol.md §5.6「Android CmdConfigCapture 默认编码参数」）。
const (
	DefaultWantFPS     uint32 = 24
	DefaultWantEncoder uint32 = 1
	DefaultBitRate     uint32 = 3_000_000
)

// H264Codec 是 Protocol.H264_CODEC。
const (
	JPEGCodec uint32 = 1
	H264Codec uint32 = 2
	MP4Codec  uint32 = 4
)

// RlyConfigCapture 是 RLY_RV_CONFIG_CAPTURE(17) 应答：
// `encoder:u32 | captureWidth:u16 | captureHeight:u16`，
// 当请求的 supportExtendProtocol != 0 时末尾多 1B，故总长 8 或 9 字节。
type RlyConfigCapture struct {
	Encoder       uint32
	CaptureWidth  uint16
	CaptureHeight uint16
	HasExtend     bool
	ExtendFlag    uint8
}

// Encode 序列化为 8 或 9 字节。
func (r RlyConfigCapture) Encode() []byte {
	size := 8
	if r.HasExtend {
		size = 9
	}
	out := make([]byte, size)
	binary.LittleEndian.PutUint32(out[0:4], r.Encoder)
	binary.LittleEndian.PutUint16(out[4:6], r.CaptureWidth)
	binary.LittleEndian.PutUint16(out[6:8], r.CaptureHeight)
	if r.HasExtend {
		out[8] = r.ExtendFlag
	}
	return out
}

// DecodeRlyConfigCapture 解析配置应答。
//
// 文档 03 速查 §3 写「ACK payload ≥12B：reserved + w/h + supportExtend」，
// 但 Rust 实现（capture_reply）与 projection-protocol.md §5.6 都是 8/9 字节，
// 首 u32 是 encoder 而不是 reserved。这里按 8/9 字节解析，同时容忍更长的
// 载荷（多出的字节忽略），以便兼容真机可能出现的 12B 变体。
func DecodeRlyConfigCapture(b []byte) (RlyConfigCapture, error) {
	if len(b) < 8 {
		return RlyConfigCapture{}, fmt.Errorf("%w: RLY_CONFIG_CAPTURE 负载 %dB 少于 8 字节", ErrBadLength, len(b))
	}
	out := RlyConfigCapture{
		Encoder:       binary.LittleEndian.Uint32(b[0:4]),
		CaptureWidth:  binary.LittleEndian.Uint16(b[4:6]),
		CaptureHeight: binary.LittleEndian.Uint16(b[6:8]),
	}
	if len(b) >= 9 {
		out.HasExtend = true
		out.ExtendFlag = b[8]
	}
	return out, nil
}

// EncodeVersionReply 生成 RLY_GET_VERSION(49) 载荷：int32 5002 + int32 1。
func EncodeVersionReply() []byte {
	out := make([]byte, 8)
	binary.LittleEndian.PutUint32(out[0:4], 5002)
	binary.LittleEndian.PutUint32(out[4:8], 1)
	return out
}

// AlignDown16 把采集宽高按 16 向下对齐；手机端应答前会做这一步。
func AlignDown16(v int) int {
	if v <= 0 {
		return 0
	}
	return v & ^0xF
}
