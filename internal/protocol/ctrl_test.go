package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

func TestCtrlRequestUsesToken2015AndReplyUsesZero(t *testing.T) {
	codec := DefaultCtrlCodec()

	request, err := codec.EncodeRequest(CtrlConfigCapture, make([]byte, ReqConfigCaptureLen))
	if err != nil {
		t.Fatalf("编码 config 请求失败: %v", err)
	}
	if got := binary.LittleEndian.Uint16(request[0:2]); got != CtrlConfigCapture {
		t.Fatalf("cmdType=%d，期望 16", got)
	}
	if got := binary.LittleEndian.Uint16(request[2:4]); got != ReqConfigCaptureLen {
		t.Fatalf("payloadLen=%d，期望 32（不含头）", got)
	}
	if got := binary.LittleEndian.Uint32(request[4:8]); got != DefaultRequestToken {
		t.Fatalf("车→手机 token=%d，期望 2015", got)
	}

	reply, err := codec.EncodeReply(CtrlHeartbeatReply, nil)
	if err != nil {
		t.Fatalf("编码心跳应答失败: %v", err)
	}
	if got := binary.LittleEndian.Uint32(reply[4:8]); got != DefaultReplyToken {
		t.Fatalf("手机→车 token=%d，期望 0（AbstractSocket.sendData 固定值）", got)
	}
}

func TestCtrlLenXorTypeVariant(t *testing.T) {
	codec := DefaultCtrlCodec()
	codec.Policy = TrailerLenXorType
	codec.StrictTrailer = true

	payload := []byte{1, 2, 3, 4}
	raw, err := codec.EncodeRequest(CtrlDataStart, payload)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	want := uint32(len(payload)) ^ uint32(CtrlDataStart)
	if got := binary.LittleEndian.Uint32(raw[4:8]); got != want {
		t.Fatalf("trailer=0x%08x，期望 len^type=0x%08x", got, want)
	}
	if _, err := codec.Decode(raw); err != nil {
		t.Fatalf("严格模式下自身编码应可解: %v", err)
	}

	raw[4] ^= 0xff
	if _, err := codec.Decode(raw); !errors.Is(err, ErrBadMagic) {
		t.Fatalf("篡改 trailer 后应报 ErrBadMagic，实际 %v", err)
	}
}

func TestCtrlTokenPolicyDoesNotValidateTrailer(t *testing.T) {
	codec := DefaultCtrlCodec()
	codec.StrictTrailer = true
	raw, err := codec.Encode(CtrlFrame{Command: CtrlHeartbeat, Trailer: 0x1234_5678})
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	frame, err := codec.Decode(raw)
	if err != nil {
		t.Fatalf("token 策略不应校验 trailer: %v", err)
	}
	if frame.Trailer != 0x1234_5678 {
		t.Fatalf("trailer 未透传: 0x%08x", frame.Trailer)
	}
}

func TestCtrlFramerPreservesFrameBoundaries(t *testing.T) {
	codec := DefaultCtrlCodec()
	first, _ := codec.EncodeRequest(CtrlHeartbeat, nil)
	second, _ := codec.EncodeRequest(CtrlDataNext, []byte{1, 2})
	stream := append(first, second...)

	framer := NewCtrlFramer(codec)
	var commands []uint16
	// 分两段喂，第一段故意切在第二帧头中间。
	framer.Feed(stream[:len(first)+3])
	framer.Feed(stream[len(first)+3:])
	for {
		frame, ok, err := framer.Next()
		if err != nil {
			t.Fatalf("分帧失败: %v", err)
		}
		if !ok {
			break
		}
		commands = append(commands, frame.Command)
	}
	if len(commands) != 2 || commands[0] != CtrlHeartbeat || commands[1] != CtrlDataNext {
		t.Fatalf("帧边界丢失: %v", commands)
	}
}

func TestCtrlRejectsPayloadOverInt16(t *testing.T) {
	codec := DefaultCtrlCodec()
	if _, err := codec.EncodeRequest(CtrlConfigExtend, make([]byte, 32768)); !errors.Is(err, ErrBadLength) {
		t.Fatalf("超过 int16 的载荷应被拒绝，实际 %v", err)
	}
}

// 文档 03 §3 把触控写成 "0x120020 车→手机 26B"，但 cmdType 只有 u16。
// 这条测试锁定我们的解读：它是 SCREEN_EVENT(32) + 18B 载荷的帧头 dword。
func TestScreenEventHeaderWordMatchesDocumented26ByteFrame(t *testing.T) {
	codec := DefaultCtrlCodec()
	event := ScreenEvent{
		EventType:    TouchDown,
		X:            NormalizeCoordinate(512, 1024),
		Y:            NormalizeCoordinate(300, 600),
		WithTimespan: true,
		Timespan:     0x1122_3344_5566_7788,
	}
	raw, err := codec.EncodeRequest(CtrlScreenEvent, event.Encode())
	if err != nil {
		t.Fatalf("编码触控帧失败: %v", err)
	}
	if len(raw) != 26 {
		t.Fatalf("整帧应为 26 字节，实际 %d", len(raw))
	}
	if got := binary.LittleEndian.Uint32(raw[0:4]); got != ScreenEventHeaderWord {
		t.Fatalf("帧头 dword=0x%08x，期望文档里的 0x%08x", got, ScreenEventHeaderWord)
	}

	decoded, err := DecodeScreenEvent(raw[CtrlHeaderLen:])
	if err != nil {
		t.Fatalf("解析触控载荷失败: %v", err)
	}
	if decoded != event {
		t.Fatalf("触控事件 round-trip 不一致: got %+v want %+v", decoded, event)
	}
}

func TestScreenEventRejectsBadLength(t *testing.T) {
	if _, err := DecodeScreenEvent(make([]byte, 9)); !errors.Is(err, ErrBadLength) {
		t.Fatalf("9 字节应被拒绝，实际 %v", err)
	}
	if _, err := DecodeScreenEvent(make([]byte, 10)); err != nil {
		t.Fatalf("10 字节应被接受，实际 %v", err)
	}
	if _, err := DecodeScreenEvent(make([]byte, 18)); err != nil {
		t.Fatalf("18 字节应被接受，实际 %v", err)
	}
}

func TestNormalizeCoordinateClampsLikeRustImplementation(t *testing.T) {
	cases := []struct {
		value, dimension int
		want             uint16
	}{
		{512, 1024, 5000},
		{1200, 1024, 10000},
		{1, 0, 0},
		{-5, 1024, 0},
	}
	for _, c := range cases {
		if got := NormalizeCoordinate(c.value, c.dimension); got != c.want {
			t.Fatalf("normalize(%d,%d)=%d，期望 %d", c.value, c.dimension, got, c.want)
		}
	}
}

func TestCtrlErrorClassification(t *testing.T) {
	for _, cmd := range []uint16{CtrlReplyUnsupport, CtrlReplyUnauth, CtrlReplyInitFailed} {
		if !IsCtrlError(cmd) {
			t.Fatalf("%s 应被识别为错误码", CtrlCommandName(cmd))
		}
	}
	if IsCtrlError(CtrlHeartbeatReply) {
		t.Fatal("心跳应答不是错误码")
	}
	if !strings.Contains(CtrlCommandName(CtrlReplyUnauth), "0x7F03") {
		t.Fatalf("错误名应带 0x7F03 便于对照文档，实际 %s", CtrlCommandName(CtrlReplyUnauth))
	}
}

func TestVersionReplyPayload(t *testing.T) {
	got := EncodeVersionReply()
	want := []byte{0x8a, 0x13, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00} // 5002, 1
	if !bytes.Equal(got, want) {
		t.Fatalf("版本应答=%x，期望 %x", got, want)
	}
}
