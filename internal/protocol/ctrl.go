package protocol

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
)

// CtrlHeaderLen 是 Mirror Ctrl 短头长度。
const CtrlHeaderLen = 8

// CtrlFrame 是 8 字节短头的 Mirror Ctrl / RV 帧（非 CmdBase）。
//
//	0 u16 cmdType
//	2 u16 payloadLen（不含头）
//	4 u32 trailer：token 或 (len ^ type)，见 TrailerPolicy
type CtrlFrame struct {
	Command uint16
	Trailer uint32
	Payload []byte
}

// TrailerPolicy 决定 8 字节短头后 4 字节怎么填。
//
// 文档 docs/projection-protocol.md §2.2 明确两端不对称，且存在两套写法：
//   - TrailerToken：Android Protocol.CmdBase 的 cmdToken。车→手机请求 2015，手机→车应答固定 0。
//     easyconn-pi/src/protocol.rs RvFrame 就是这套（应答恒 token=0），iOS
//     EasyConnProtocol.swift RVControlFrame 亦然（requestToken 2015 / replyToken 0）。
//   - TrailerLenXorType：iOS createPackage 通道写 (len ^ type)，即 ReplayKitBridgeFrame 的形态。
//     那是 App↔ReplayKit 本机桥（10671），不是车机口；这里保留为可切换策略。
type TrailerPolicy int

const (
	// TrailerToken 是默认策略，与 Rust 实现和 iOS 车机通道一致。
	TrailerToken TrailerPolicy = iota
	// TrailerLenXorType 是 iOS createPackage 变体。
	TrailerLenXorType
)

// String 实现 fmt.Stringer，便于写入配置与日志。
func (p TrailerPolicy) String() string {
	switch p {
	case TrailerLenXorType:
		return "lenXorType"
	default:
		return "token"
	}
}

// ParseTrailerPolicy 解析前端下来的字符串配置。
func ParseTrailerPolicy(s string) TrailerPolicy {
	if s == "lenXorType" {
		return TrailerLenXorType
	}
	return TrailerToken
}

// DefaultRequestToken 是 Android Protocol.TOKEN。
const DefaultRequestToken uint32 = 2015

// DefaultReplyToken 是 AbstractSocket.sendData() 固定写入的应答 token。
const DefaultReplyToken uint32 = 0

// CtrlCodec 按配置编解码 Mirror Ctrl 帧。
type CtrlCodec struct {
	Policy       TrailerPolicy
	RequestToken uint32
	ReplyToken   uint32
	// StrictTrailer 为真时，TrailerLenXorType 策略下解码会校验 trailer。
	// token 策略下永远不校验：源码接收路径并不比较该值。
	StrictTrailer bool
}

// DefaultCtrlCodec 返回与 Rust 实现语义一致的默认编解码器。
func DefaultCtrlCodec() CtrlCodec {
	return CtrlCodec{
		Policy:       TrailerToken,
		RequestToken: DefaultRequestToken,
		ReplyToken:   DefaultReplyToken,
	}
}

func (c CtrlCodec) trailer(payloadLen int, cmd uint16, isRequest bool) uint32 {
	if c.Policy == TrailerLenXorType {
		return uint32(payloadLen) ^ uint32(cmd)
	}
	if isRequest {
		return c.RequestToken
	}
	return c.ReplyToken
}

// EncodeRequest 编码车→手机方向的请求帧。
func (c CtrlCodec) EncodeRequest(cmd uint16, payload []byte) ([]byte, error) {
	return encodeCtrl(cmd, c.trailer(len(payload), cmd, true), payload)
}

// EncodeReply 编码手机→车方向的应答帧。
func (c CtrlCodec) EncodeReply(cmd uint16, payload []byte) ([]byte, error) {
	return encodeCtrl(cmd, c.trailer(len(payload), cmd, false), payload)
}

// Encode 用显式 trailer 编码，用于回放抓包或构造异常帧。
func (c CtrlCodec) Encode(f CtrlFrame) ([]byte, error) {
	return encodeCtrl(f.Command, f.Trailer, f.Payload)
}

func encodeCtrl(cmd uint16, trailer uint32, payload []byte) ([]byte, error) {
	// Android ReqBase 用 Java short 存长度，超过正数 short 会被读成负数。
	if len(payload) > math.MaxInt16 {
		return nil, fmt.Errorf("%w: Mirror Ctrl 载荷 %dB 超过 int16 上限", ErrBadLength, len(payload))
	}
	out := make([]byte, CtrlHeaderLen+len(payload))
	binary.LittleEndian.PutUint16(out[0:2], cmd)
	binary.LittleEndian.PutUint16(out[2:4], uint16(len(payload)))
	binary.LittleEndian.PutUint32(out[4:8], trailer)
	copy(out[CtrlHeaderLen:], payload)
	return out, nil
}

// Decode 解析一个完整的 Mirror Ctrl 帧。
func (c CtrlCodec) Decode(b []byte) (CtrlFrame, error) {
	if len(b) < CtrlHeaderLen {
		return CtrlFrame{}, ErrShortFrame
	}
	cmd := binary.LittleEndian.Uint16(b[0:2])
	length := binary.LittleEndian.Uint16(b[2:4])
	trailer := binary.LittleEndian.Uint32(b[4:8])
	if int(length) > math.MaxInt16 {
		return CtrlFrame{}, fmt.Errorf("%w: payloadLen=%d 超过 int16 上限", ErrBadLength, length)
	}
	if len(b) != CtrlHeaderLen+int(length) {
		return CtrlFrame{}, fmt.Errorf("%w: payloadLen=%d bufLen=%d", ErrBadLength, length, len(b))
	}
	if c.StrictTrailer && c.Policy == TrailerLenXorType {
		if want := uint32(length) ^ uint32(cmd); trailer != want {
			return CtrlFrame{}, fmt.Errorf("%w: trailer=0x%08x want=0x%08x", ErrBadMagic, trailer, want)
		}
	}
	payload := make([]byte, length)
	copy(payload, b[CtrlHeaderLen:])
	return CtrlFrame{Command: cmd, Trailer: trailer, Payload: payload}, nil
}

// CtrlFramer 做 Mirror Ctrl 的流式分帧。
type CtrlFramer struct {
	codec CtrlCodec
	buf   bytes.Buffer
}

// NewCtrlFramer 创建分帧器。
func NewCtrlFramer(codec CtrlCodec) *CtrlFramer {
	return &CtrlFramer{codec: codec}
}

// Feed 追加新收到的字节。
func (fr *CtrlFramer) Feed(p []byte) { fr.buf.Write(p) }

// Buffered 返回尚未成帧的字节数。
func (fr *CtrlFramer) Buffered() int { return fr.buf.Len() }

// Next 取出下一帧。ok=false 且 err=nil 表示需要更多数据。
func (fr *CtrlFramer) Next() (CtrlFrame, bool, error) {
	head := fr.buf.Bytes()
	if len(head) < CtrlHeaderLen {
		return CtrlFrame{}, false, nil
	}
	length := int(binary.LittleEndian.Uint16(head[2:4]))
	if length > math.MaxInt16 {
		return CtrlFrame{}, false, fmt.Errorf("%w: payloadLen=%d 超过 int16 上限", ErrBadLength, length)
	}
	total := CtrlHeaderLen + length
	if len(head) < total {
		return CtrlFrame{}, false, nil
	}
	frame, err := fr.codec.Decode(head[:total])
	if err != nil {
		return CtrlFrame{}, false, err
	}
	fr.buf.Next(total)
	return frame, true, nil
}
