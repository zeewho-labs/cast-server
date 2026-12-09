package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestReqConfigCaptureFieldOffsets(t *testing.T) {
	req := ReqConfigCapture{
		DeviceWidth:           1024,
		DeviceHeight:          600,
		WantFPS:               30,
		WantEncoder:           H264Codec,
		SupportCodec:          H264Codec | JPEGCodec,
		MinQuality:            10,
		MaxQuality:            90,
		BitRate:               4_000_000,
		CapScreenMode:         0x04,
		TouchMode:             0x01,
		Orientation:           1,
		DisplayID:             2,
		VideoType:             3,
		SupportExtendProtocol: 1,
		Reserved:              0,
	}
	raw := req.Encode()
	if len(raw) != ReqConfigCaptureLen {
		t.Fatalf("固定头应为 32 字节，实际 %d", len(raw))
	}
	// 逐字段核对 docs/projection-protocol.md §5.6 的偏移表。
	checks := []struct {
		name   string
		offset int
		size   int
		want   uint64
	}{
		{"deviceWidth", 0, 2, 1024},
		{"deviceHeight", 2, 2, 600},
		{"wantFps", 4, 4, 30},
		{"wantEncoder", 8, 4, 2},
		{"supportCodec", 12, 4, 3},
		{"minQuality", 16, 2, 10},
		{"maxQuality", 18, 2, 90},
		{"bitRate", 20, 4, 4_000_000},
	}
	for _, c := range checks {
		var got uint64
		switch c.size {
		case 2:
			got = uint64(binary.LittleEndian.Uint16(raw[c.offset : c.offset+2]))
		case 4:
			got = uint64(binary.LittleEndian.Uint32(raw[c.offset : c.offset+4]))
		}
		if got != c.want {
			t.Fatalf("%s@%d = %d，期望 %d", c.name, c.offset, got, c.want)
		}
	}
	if raw[24] != 0x04 || raw[25] != 0x01 || raw[26] != 1 || raw[27] != 2 || raw[28] != 3 || raw[29] != 1 {
		t.Fatalf("24..29 单字节字段不一致: %x", raw[24:30])
	}

	decoded, err := DecodeReqConfigCapture(raw)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if decoded != req {
		t.Fatalf("round-trip 不一致\n got=%+v\nwant=%+v", decoded, req)
	}
}

func TestReqConfigCaptureCarriesEncryptedHUIDTail(t *testing.T) {
	req := ReqConfigCapture{DeviceWidth: 1024, DeviceHeight: 600, EncryptedHUID: "QUJDRA=="}
	decoded, err := DecodeReqConfigCapture(req.Encode())
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if decoded.EncryptedHUID != "QUJDRA==" {
		t.Fatalf("尾串 encryptedHUID 丢失: %q", decoded.EncryptedHUID)
	}
}

func TestReqConfigCaptureRejectsShortPayload(t *testing.T) {
	if _, err := DecodeReqConfigCapture(make([]byte, 31)); !errors.Is(err, ErrBadLength) {
		t.Fatalf("少于 32 字节应报 ErrBadLength，实际 %v", err)
	}
}

func TestRlyConfigCaptureIs8Or9Bytes(t *testing.T) {
	plain := RlyConfigCapture{Encoder: H264Codec, CaptureWidth: 1024, CaptureHeight: 600}
	raw := plain.Encode()
	if len(raw) != 8 {
		t.Fatalf("无 extend 时应为 8 字节，实际 %d", len(raw))
	}
	want := []byte{0x02, 0, 0, 0, 0x00, 0x04, 0x58, 0x02}
	if !bytes.Equal(raw, want) {
		t.Fatalf("载荷=%x，期望 %x", raw, want)
	}

	extended := RlyConfigCapture{Encoder: H264Codec, CaptureWidth: 1024, CaptureHeight: 600, HasExtend: true, ExtendFlag: 1}
	raw = extended.Encode()
	if len(raw) != 9 || raw[8] != 1 {
		t.Fatalf("带 extend 时应为 9 字节且末位为标志: %x", raw)
	}

	decoded, err := DecodeRlyConfigCapture(raw)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if decoded != extended {
		t.Fatalf("round-trip 不一致: %+v", decoded)
	}
}

// 文档 03 §3 写 "ACK payload ≥12B"，与 Rust 实现的 8/9 字节冲突。
// 我们按 8/9 解析但容忍更长载荷，这条测试锁定该兼容行为。
func TestRlyConfigCaptureToleratesLongerPayload(t *testing.T) {
	raw := append(RlyConfigCapture{Encoder: 1, CaptureWidth: 800, CaptureHeight: 480}.Encode(), 1, 0, 0, 0)
	decoded, err := DecodeRlyConfigCapture(raw)
	if err != nil {
		t.Fatalf("12 字节变体应能解析: %v", err)
	}
	if decoded.CaptureWidth != 800 || decoded.CaptureHeight != 480 {
		t.Fatalf("宽高解析错误: %+v", decoded)
	}
}

func TestAlignDown16(t *testing.T) {
	cases := map[int]int{1024: 1024, 1080: 1072, 15: 0, 0: 0, -8: 0}
	for input, want := range cases {
		if got := AlignDown16(input); got != want {
			t.Fatalf("AlignDown16(%d)=%d，期望 %d", input, got, want)
		}
	}
}

func TestPortVariants(t *testing.T) {
	media := Ports(VariantMediaProject)
	if media.Ctrl != 10921 || media.Data != 10920 || media.PXC != 10922 || media.Probe != 10930 {
		t.Fatalf("MediaProject 端口组合不对: %+v", media)
	}
	rv := Ports(VariantRV)
	if rv.Ctrl != 10711 || rv.Data != 10710 {
		t.Fatalf("RV 端口组合不对: %+v", rv)
	}
	if fallback := Ports("unknown"); fallback.Variant != VariantMediaProject {
		t.Fatalf("未知变体应回落到 MediaProject，实际 %s", fallback.Variant)
	}
}
