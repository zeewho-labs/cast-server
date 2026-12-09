package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

func TestPXCFrameLayoutIsLittleEndianWithXorMagic(t *testing.T) {
	frame := PXCFrame{Command: CmdProbe, Reserved: 7, Payload: []byte(`{}`)}
	got := frame.Encode()

	want := []byte{
		0x10, 0x00, 0x00, 0x70, // type LE
		0x12, 0x00, 0x00, 0x00, // length = 16 + 2
		0x02, 0x00, 0x00, 0x70, // magic = type ^ length
		0x07, 0x00, 0x00, 0x00, // reserve
		'{', '}',
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("编码不符合 16B LE 布局\n got=%x\nwant=%x", got, want)
	}
}

func TestPXCFrameRoundTrip(t *testing.T) {
	for _, frame := range []PXCFrame{
		{Command: CmdHeartbeat},
		{Command: CmdClientInfo, Reserved: 0xdeadbeef, Payload: []byte(`{"HUID":"HU-1"}`)},
		{Command: CmdPXCError, Payload: bytes.Repeat([]byte{0xa5}, 1024)},
	} {
		decoded, err := DecodePXCFrame(frame.Encode())
		if err != nil {
			t.Fatalf("解码 %s 失败: %v", PXCCommandName(frame.Command), err)
		}
		if decoded.Command != frame.Command || decoded.Reserved != frame.Reserved {
			t.Fatalf("头部不一致: got %+v want %+v", decoded, frame)
		}
		if len(frame.Payload) == 0 && len(decoded.Payload) != 0 {
			t.Fatalf("空载荷解出了 %d 字节", len(decoded.Payload))
		}
		if len(frame.Payload) > 0 && !bytes.Equal(decoded.Payload, frame.Payload) {
			t.Fatalf("载荷不一致")
		}
	}
}

func TestPXCDecodeRejectsBadMagic(t *testing.T) {
	raw := PXCFrame{Command: CmdHeartbeat}.Encode()
	raw[8] ^= 0xff
	if _, err := DecodePXCFrame(raw); !errors.Is(err, ErrBadMagic) {
		t.Fatalf("magic 被篡改后应报 ErrBadMagic，实际 %v", err)
	}
}

func TestPXCDecodeRejectsLengthMismatch(t *testing.T) {
	raw := PXCFrame{Command: CmdHeartbeat, Payload: []byte{1, 2, 3}}.Encode()
	if _, err := DecodePXCFrame(raw[:len(raw)-1]); !errors.Is(err, ErrBadLength) {
		t.Fatalf("截断帧应报 ErrBadLength，实际 %v", err)
	}
	short := make([]byte, 15)
	if _, err := DecodePXCFrame(short); !errors.Is(err, ErrShortFrame) {
		t.Fatalf("不足 16 字节应报 ErrShortFrame，实际 %v", err)
	}
}

func TestPXCFramerWaitsForMoreDataAndKeepsBoundaries(t *testing.T) {
	first := PXCFrame{Command: CmdClientInfo, Payload: []byte(`{"HUID":"HU-1"}`)}
	second := PXCFrame{Command: CmdHeartbeat, Reserved: 3}
	stream := append(first.Encode(), second.Encode()...)

	framer := NewPXCFramer(0)
	// 逐字节喂：只有帧完整时才允许吐出。
	var decoded []PXCFrame
	for i := range stream {
		framer.Feed(stream[i : i+1])
		for {
			frame, ok, err := framer.Next()
			if err != nil {
				t.Fatalf("第 %d 字节后分帧失败: %v", i, err)
			}
			if !ok {
				break
			}
			decoded = append(decoded, frame)
		}
	}
	if len(decoded) != 2 {
		t.Fatalf("应切出 2 帧，实际 %d", len(decoded))
	}
	if decoded[0].Command != first.Command || !bytes.Equal(decoded[0].Payload, first.Payload) {
		t.Fatalf("第一帧不一致: %+v", decoded[0])
	}
	if decoded[1].Command != second.Command || decoded[1].Reserved != 3 {
		t.Fatalf("第二帧不一致: %+v", decoded[1])
	}
	if framer.Buffered() != 0 {
		t.Fatalf("分帧后缓冲应清空，剩 %d 字节", framer.Buffered())
	}
}

func TestPXCFramerRejectsOversizedLength(t *testing.T) {
	head := make([]byte, PXCHeaderLen)
	binary.LittleEndian.PutUint32(head[0:4], CmdHeartbeat)
	binary.LittleEndian.PutUint32(head[4:8], 1<<30)
	binary.LittleEndian.PutUint32(head[8:12], CmdHeartbeat^(1<<30))

	framer := NewPXCFramer(64 * 1024)
	framer.Feed(head)
	if _, _, err := framer.Next(); !errors.Is(err, ErrBadLength) {
		t.Fatalf("超长帧应报 ErrBadLength，实际 %v", err)
	}
}

func TestNewPXCJSONAndDecodeJSON(t *testing.T) {
	frame, err := NewPXCJSON(CmdProbe, 1, ProbeRequest{PhoneType: "iOS", PackageName: "com.cfmoto"})
	if err != nil {
		t.Fatalf("构造探针帧失败: %v", err)
	}
	var probe ProbeRequest
	if err := frame.DecodeJSON(&probe); err != nil {
		t.Fatalf("解析探针 body 失败: %v", err)
	}
	want := ProbeRequest{PhoneType: "iOS", PackageName: "com.cfmoto"}
	if !reflect.DeepEqual(probe, want) {
		t.Fatalf("探针 body 不一致: got %+v want %+v", probe, want)
	}
}

func TestTransportTypeForPhone(t *testing.T) {
	cases := map[string]struct {
		want int
		ok   bool
	}{
		"Android": {TransportAndroid, true},
		"IOS":     {TransportIOS, true},
		"iOS":     {TransportIOS, true},
		"Symbian": {0, false},
	}
	for input, expect := range cases {
		got, ok := TransportTypeForPhone(input)
		if got != expect.want || ok != expect.ok {
			t.Fatalf("phoneType=%q → (%d,%v)，期望 (%d,%v)", input, got, ok, expect.want, expect.ok)
		}
	}
}
