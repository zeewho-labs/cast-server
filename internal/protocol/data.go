package protocol

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// DefaultMaxAccessUnitLen 限制单个 Access Unit 大小，避免坏长度字段把内存吃光。
const DefaultMaxAccessUnitLen = 8 << 20

// EncodeDataPull 编码车→手机的拉流请求：u32=114 + u32 xorKey。
//
// 这 8 字节与 Mirror Ctrl 短头是同一段布局：低 16 位 = cmdType 114，
// 高 16 位 = payloadLen 0，后 4 字节 = xorKey 占用 token 位。所以 Rust
// 侧用 read_rv_frame 解析 114 请求、把 xorKey 读进 token 字段是自洽的
// （easyconn-pi/src/easyconn.rs handle_data）。
func EncodeDataPull(xorKey uint32) []byte {
	out := make([]byte, 8)
	binary.LittleEndian.PutUint32(out[0:4], uint32(CtrlDataNext))
	binary.LittleEndian.PutUint32(out[4:8], xorKey)
	return out
}

// DecodeDataPull 解析拉流请求，返回 xorKey。
func DecodeDataPull(b []byte) (uint32, error) {
	if len(b) < 8 {
		return 0, ErrShortFrame
	}
	if cmd := binary.LittleEndian.Uint32(b[0:4]); cmd != uint32(CtrlDataNext) {
		return 0, fmt.Errorf("protocol: Mirror Data 仅接受 dataNext(114)，收到 0x%08x", cmd)
	}
	return binary.LittleEndian.Uint32(b[4:8]), nil
}

// ApplyDataXor 就地翻转 payload 首个 u32。
//
// 规则来自 docs/01easyconn_cast/03-线协议速查.md §4 与 02-实现方式.md §3：
// 手机→车 `u32 N + payload`，且 N>4 时 payload 首个 u32 需 ^= xorKey。
// 该变换是自逆的，收发两侧调用同一个函数即可。xorKey==0 时是恒等变换，
// 这正是 easyconn-pi 与 iOS EasyConnIPAClient 的实际行为（两边都不做 xor）。
func ApplyDataXor(payload []byte, xorKey uint32) {
	if xorKey == 0 || len(payload) <= 4 {
		return
	}
	first := binary.LittleEndian.Uint32(payload[0:4])
	binary.LittleEndian.PutUint32(payload[0:4], first^xorKey)
}

// EncodeDataFrame 编码手机→车的一帧：u32 N + payload（已按 xorKey 变换）。
// 传入的 accessUnit 不会被修改。
func EncodeDataFrame(accessUnit []byte, xorKey uint32) []byte {
	out := make([]byte, 4+len(accessUnit))
	binary.LittleEndian.PutUint32(out[0:4], uint32(len(accessUnit)))
	copy(out[4:], accessUnit)
	ApplyDataXor(out[4:], xorKey)
	return out
}

// DataFramer 做 Mirror Data 的流式分帧并还原 xorKey 变换。
type DataFramer struct {
	buf    bytes.Buffer
	xorKey uint32
	maxLen int
}

// NewDataFramer 创建分帧器；maxLen <= 0 时用 DefaultMaxAccessUnitLen。
func NewDataFramer(xorKey uint32, maxLen int) *DataFramer {
	if maxLen <= 0 {
		maxLen = DefaultMaxAccessUnitLen
	}
	return &DataFramer{xorKey: xorKey, maxLen: maxLen}
}

// SetXorKey 更新 xorKey（会话内可随 clientInfo token 变化）。
func (fr *DataFramer) SetXorKey(key uint32) { fr.xorKey = key }

// Feed 追加新收到的字节。
func (fr *DataFramer) Feed(p []byte) { fr.buf.Write(p) }

// Buffered 返回尚未成帧的字节数。
func (fr *DataFramer) Buffered() int { return fr.buf.Len() }

// Next 取出下一个 Access Unit。返回的切片已还原 xor，可安全持有。
// ok=false 且 err=nil 表示需要更多数据；长度为 0 的帧会作为空帧返回
// （非 nil 的零长切片），调用方必须把它当成饿死信号处理。
func (fr *DataFramer) Next() ([]byte, bool, error) {
	head := fr.buf.Bytes()
	if len(head) < 4 {
		return nil, false, nil
	}
	length := int(binary.LittleEndian.Uint32(head[0:4]))
	if length < 0 || length > fr.maxLen {
		return nil, false, fmt.Errorf("%w: Access Unit 长度 %d 超过上限 %d", ErrBadLength, length, fr.maxLen)
	}
	if len(head) < 4+length {
		return nil, false, nil
	}
	au := make([]byte, length)
	copy(au, head[4:4+length])
	fr.buf.Next(4 + length)
	ApplyDataXor(au, fr.xorKey)
	return au, true, nil
}
