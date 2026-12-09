package core

import (
	"encoding/binary"
	"math"
)

// EasyConn ScreenEvent / WS binary frame constants matching internal/protocol/screenevent.go
// and the frozen /ws binary wire contract (magic 0x5A, type 0x10).
const (
	WSMagic           uint8 = 0x5A
	WSMsgTypeTouch    uint8 = 0x10
	ScreenEventLen18  uint8 = 18
	TouchWSFrameBytes       = 22

	TouchActionUp   uint32 = 1
	TouchActionDown uint32 = 2
	TouchActionMove uint32 = 3
	TouchActionKey  uint32 = 4
)

func clampNormalizedCoord(v float32) uint16 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 10000
	}
	scaled := uint32(v*10000.0 + 0.5)
	if scaled > 10000 {
		return 10000
	}
	return uint16(scaled)
}

// EncodeTouchFrame encodes a 22-byte WS 0x10 binary frame (4B header + 18B
// EasyConn ScreenEvent with timespan) into dst.
//
// Returns 22 on success, or 0 if action is not in {1=Up, 2=Down, 3=Move, 4=Key}
// or dst is smaller than 22 bytes.
func EncodeTouchFrame(
	dst []byte,
	action uint32,
	nx, ny float32,
	slot, keyValue uint32,
	timestampMs uint64,
) uint32 {
	if len(dst) < TouchWSFrameBytes {
		return 0
	}
	if action < TouchActionUp || action > TouchActionKey {
		return 0
	}

	xNorm := clampNormalizedCoord(nx)
	yNorm := clampNormalizedCoord(ny)

	// 4-byte WS binary envelope: 0:0x5A | 1:0x10 | 2:0 | 3:18
	dst[0] = WSMagic
	dst[1] = WSMsgTypeTouch
	dst[2] = 0
	dst[3] = ScreenEventLen18

	// 18-byte Little-Endian EasyConn ScreenEvent matching protocol.ScreenEvent.Encode().
	binary.LittleEndian.PutUint16(dst[4:6], uint16(action))
	binary.LittleEndian.PutUint16(dst[6:8], xNorm)
	binary.LittleEndian.PutUint16(dst[8:10], yNorm)
	binary.LittleEndian.PutUint16(dst[10:12], uint16(slot))
	binary.LittleEndian.PutUint16(dst[12:14], uint16(keyValue))
	binary.LittleEndian.PutUint64(dst[14:22], timestampMs)
	return TouchWSFrameBytes
}
