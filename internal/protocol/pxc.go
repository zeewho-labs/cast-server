package protocol

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
)

// PXCHeaderLen 是 CmdBase 头长度。
const PXCHeaderLen = 16

// DefaultMaxPXCFrameLen 与 easyconn-pi/src/easyconn.rs 的 MAX_PXC_FRAME_LEN 一致。
const DefaultMaxPXCFrameLen = 8 << 20

var (
	// ErrShortFrame 表示缓冲区里的字节还不够组成一帧，调用方应继续读。
	ErrShortFrame = errors.New("protocol: 帧不完整")
	// ErrBadMagic 表示 magic != type ^ length。
	ErrBadMagic = errors.New("protocol: PXC magic 校验失败")
	// ErrBadLength 表示长度字段越界。
	ErrBadLength = errors.New("protocol: 长度字段非法")
)

// PXCFrame 是 16 字节头的 PXC / CmdBase 帧。
//
//	0x00 u32 LE type
//	0x04 u32 LE length  （含 16 字节头）
//	0x08 u32 LE magic   = type XOR length
//	0x0C u32 LE reserve
//	0x10 payload        （length - 16）
type PXCFrame struct {
	Command  uint32
	Reserved uint32
	Payload  []byte
}

// Encode 序列化为线上字节。
func (f PXCFrame) Encode() []byte {
	total := uint32(PXCHeaderLen + len(f.Payload))
	out := make([]byte, PXCHeaderLen+len(f.Payload))
	binary.LittleEndian.PutUint32(out[0:4], f.Command)
	binary.LittleEndian.PutUint32(out[4:8], total)
	binary.LittleEndian.PutUint32(out[8:12], f.Command^total)
	binary.LittleEndian.PutUint32(out[12:16], f.Reserved)
	copy(out[PXCHeaderLen:], f.Payload)
	return out
}

// DecodeJSON 把载荷按 JSON 解析到 out。
func (f PXCFrame) DecodeJSON(out any) error {
	if len(f.Payload) == 0 {
		return errors.New("protocol: 载荷为空，无法按 JSON 解析")
	}
	return json.Unmarshal(f.Payload, out)
}

// NewPXCJSON 构造带 JSON 载荷的 PXC 帧。
func NewPXCJSON(command uint32, reserved uint32, body any) (PXCFrame, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return PXCFrame{}, fmt.Errorf("protocol: 序列化 %s 载荷: %w", PXCCommandName(command), err)
	}
	return PXCFrame{Command: command, Reserved: reserved, Payload: payload}, nil
}

// DecodePXCFrame 解析一个完整帧；bytes 长度必须正好等于 length 字段。
func DecodePXCFrame(b []byte) (PXCFrame, error) {
	if len(b) < PXCHeaderLen {
		return PXCFrame{}, ErrShortFrame
	}
	command := binary.LittleEndian.Uint32(b[0:4])
	total := binary.LittleEndian.Uint32(b[4:8])
	magic := binary.LittleEndian.Uint32(b[8:12])
	if total < PXCHeaderLen || int(total) != len(b) {
		return PXCFrame{}, fmt.Errorf("%w: length=%d bufLen=%d", ErrBadLength, total, len(b))
	}
	if magic != command^total {
		return PXCFrame{}, fmt.Errorf("%w: magic=0x%08x want=0x%08x", ErrBadMagic, magic, command^total)
	}
	payload := make([]byte, len(b)-PXCHeaderLen)
	copy(payload, b[PXCHeaderLen:])
	return PXCFrame{
		Command:  command,
		Reserved: binary.LittleEndian.Uint32(b[12:16]),
		Payload:  payload,
	}, nil
}

// PXCFramer 做流式分帧：长度不足等待、按 length 切帧、magic 校验。
// 对齐 iOS ECSocketManager processPlainBuffer: 的行为。
type PXCFramer struct {
	buf    bytes.Buffer
	maxLen int
}

// NewPXCFramer 创建分帧器；maxLen <= 0 时用 DefaultMaxPXCFrameLen。
func NewPXCFramer(maxLen int) *PXCFramer {
	if maxLen <= 0 {
		maxLen = DefaultMaxPXCFrameLen
	}
	return &PXCFramer{maxLen: maxLen}
}

// Feed 追加新收到的字节。
func (fr *PXCFramer) Feed(p []byte) {
	fr.buf.Write(p)
}

// Buffered 返回尚未成帧的字节数。
func (fr *PXCFramer) Buffered() int { return fr.buf.Len() }

// Next 取出下一帧。ok=false 且 err=nil 表示需要更多数据。
func (fr *PXCFramer) Next() (PXCFrame, bool, error) {
	head := fr.buf.Bytes()
	if len(head) < PXCHeaderLen {
		return PXCFrame{}, false, nil
	}
	command := binary.LittleEndian.Uint32(head[0:4])
	total := binary.LittleEndian.Uint32(head[4:8])
	magic := binary.LittleEndian.Uint32(head[8:12])
	if total < PXCHeaderLen || int(total) > fr.maxLen {
		return PXCFrame{}, false, fmt.Errorf("%w: length=%d max=%d", ErrBadLength, total, fr.maxLen)
	}
	if magic != command^total {
		return PXCFrame{}, false, fmt.Errorf("%w: magic=0x%08x want=0x%08x", ErrBadMagic, magic, command^total)
	}
	if len(head) < int(total) {
		return PXCFrame{}, false, nil
	}
	frame, err := DecodePXCFrame(head[:total])
	if err != nil {
		return PXCFrame{}, false, err
	}
	fr.buf.Next(int(total))
	return frame, true, nil
}
