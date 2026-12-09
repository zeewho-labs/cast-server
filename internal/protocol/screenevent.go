package protocol

import (
	"encoding/binary"
	"fmt"
)

// 触摸事件类型 EIPT（docs/projection-protocol.md §2.2）。
const (
	TouchUp   uint16 = 1
	TouchDown uint16 = 2
	TouchMove uint16 = 3
	TouchKey  uint16 = 4
)

// ScreenEvent 是 REQ_SCREEN_EVENT(32) 的载荷：
// `eventType,u16 | x,u16 | y,u16 | slot,u16 | keyValue,u16`，可选再跟 8B timespan。
//
// 车机是发送方（车→手机），坐标按 0..10000 归一化（对齐
// easyconn-pi/src/easyconn.rs normalize_coordinate 的反向换算）。
type ScreenEvent struct {
	EventType uint16
	X         uint16
	Y         uint16
	Slot      uint16
	KeyValue  uint16
	Timespan  uint64
	// WithTimespan 为真时编码成 18 字节（整帧 26 字节，即文档写的 0x120020）。
	WithTimespan bool
}

// Encode 序列化为 10 或 18 字节。
func (e ScreenEvent) Encode() []byte {
	size := 10
	if e.WithTimespan {
		size = 18
	}
	out := make([]byte, size)
	binary.LittleEndian.PutUint16(out[0:2], e.EventType)
	binary.LittleEndian.PutUint16(out[2:4], e.X)
	binary.LittleEndian.PutUint16(out[4:6], e.Y)
	binary.LittleEndian.PutUint16(out[6:8], e.Slot)
	binary.LittleEndian.PutUint16(out[8:10], e.KeyValue)
	if e.WithTimespan {
		binary.LittleEndian.PutUint64(out[10:18], e.Timespan)
	}
	return out
}

// DecodeScreenEvent 解析触摸事件；长度必须是 10 或 18。
func DecodeScreenEvent(b []byte) (ScreenEvent, error) {
	if len(b) != 10 && len(b) != 18 {
		return ScreenEvent{}, fmt.Errorf("%w: SCREEN_EVENT 长度必须为 10 或 18 字节，收到 %d", ErrBadLength, len(b))
	}
	event := ScreenEvent{
		EventType: binary.LittleEndian.Uint16(b[0:2]),
		X:         binary.LittleEndian.Uint16(b[2:4]),
		Y:         binary.LittleEndian.Uint16(b[4:6]),
		Slot:      binary.LittleEndian.Uint16(b[6:8]),
		KeyValue:  binary.LittleEndian.Uint16(b[8:10]),
	}
	if len(b) == 18 {
		event.WithTimespan = true
		event.Timespan = binary.LittleEndian.Uint64(b[10:18])
	}
	return event, nil
}

// NormalizeCoordinate 把像素坐标换算成手机端期望的 0..10000 归一化值。
// 与 easyconn-pi/src/easyconn.rs 的 normalize_coordinate 同语义（含钳位）。
func NormalizeCoordinate(value, dimension int) uint16 {
	if dimension <= 0 {
		return 0
	}
	if value < 0 {
		value = 0
	}
	if value > dimension {
		value = dimension
	}
	return uint16(value * 10_000 / dimension)
}
