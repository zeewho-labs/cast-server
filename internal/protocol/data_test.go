package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestDataPullIsWireCompatibleWithCtrlHeader(t *testing.T) {
	raw := EncodeDataPull(0xcafebabe)
	if len(raw) != 8 {
		t.Fatalf("拉流请求应为 8 字节，实际 %d", len(raw))
	}
	// 车→手机：u32=114 + xorKey。
	if got := binary.LittleEndian.Uint32(raw[0:4]); got != 114 {
		t.Fatalf("首个 u32=%d，期望 114", got)
	}
	// 同一段字节按 Mirror Ctrl 短头解读时必须是 cmd=114 / payloadLen=0 / token=xorKey，
	// 这样 easyconn-pi 的 read_rv_frame 才能原样处理。
	codec := DefaultCtrlCodec()
	frame, err := codec.Decode(raw)
	if err != nil {
		t.Fatalf("按 Ctrl 短头解码失败: %v", err)
	}
	if frame.Command != CtrlDataNext || len(frame.Payload) != 0 || frame.Trailer != 0xcafebabe {
		t.Fatalf("短头解读不一致: %+v", frame)
	}

	key, err := DecodeDataPull(raw)
	if err != nil {
		t.Fatalf("解析拉流请求失败: %v", err)
	}
	if key != 0xcafebabe {
		t.Fatalf("xorKey=0x%08x", key)
	}
}

// Mirror Data 请求头后 4 字节是 xorKey，不是校验位。所以即使会话选了
// lenXorType 策略，Data 口也不能对它做 trailer 校验。
func TestDataPullTrailerIsNotAChecksum(t *testing.T) {
	raw := EncodeDataPull(0)
	strict := CtrlCodec{Policy: TrailerLenXorType, StrictTrailer: true}
	if _, err := strict.Decode(raw); err == nil {
		t.Fatal("这条用例的前提是严格校验会误判 114 请求；如果它通过了说明前提变了")
	}
	lenient := CtrlCodec{Policy: TrailerLenXorType, StrictTrailer: false}
	frame, err := lenient.Decode(raw)
	if err != nil {
		t.Fatalf("关掉 trailer 校验后 114 请求必须能解: %v", err)
	}
	if frame.Command != CtrlDataNext || frame.Trailer != 0 {
		t.Fatalf("解出的请求不对: %+v", frame)
	}
}

func TestDecodeDataPullRejectsOtherCommands(t *testing.T) {
	codec := DefaultCtrlCodec()
	raw, _ := codec.EncodeRequest(CtrlHeartbeat, nil)
	if _, err := DecodeDataPull(raw); err == nil {
		t.Fatal("Mirror Data 口只接受 114，其它命令应报错")
	}
	if _, err := DecodeDataPull(raw[:4]); !errors.Is(err, ErrShortFrame) {
		t.Fatalf("不足 8 字节应报 ErrShortFrame，实际 %v", err)
	}
}

func TestApplyDataXorOnlyTouchesFirstU32WhenLongerThan4(t *testing.T) {
	// N>4：首 u32 参与 xor，其余字节不变。
	payload := []byte{0x01, 0x02, 0x03, 0x04, 0x05}
	ApplyDataXor(payload, 0x000000ff)
	if payload[0] != 0xfe || payload[1] != 0x02 || payload[4] != 0x05 {
		t.Fatalf("xor 作用范围不对: %x", payload)
	}
	// 自逆。
	ApplyDataXor(payload, 0x000000ff)
	if !bytes.Equal(payload, []byte{1, 2, 3, 4, 5}) {
		t.Fatalf("xor 不是自逆变换: %x", payload)
	}

	// N<=4：不做变换。
	short := []byte{1, 2, 3, 4}
	ApplyDataXor(short, 0xffffffff)
	if !bytes.Equal(short, []byte{1, 2, 3, 4}) {
		t.Fatalf("N<=4 时不应变换: %x", short)
	}

	// xorKey==0：恒等，这是 easyconn-pi / iOS 客户端的实际行为。
	identity := []byte{1, 2, 3, 4, 5}
	ApplyDataXor(identity, 0)
	if !bytes.Equal(identity, []byte{1, 2, 3, 4, 5}) {
		t.Fatalf("xorKey=0 应为恒等变换: %x", identity)
	}
}

func TestDataFrameRoundTripWithXorKey(t *testing.T) {
	accessUnit := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 0, 1, 0x65, 0x88}
	for _, key := range []uint32{0, 1, 0xdeadbeef} {
		encoded := EncodeDataFrame(accessUnit, key)
		if got := binary.LittleEndian.Uint32(encoded[0:4]); int(got) != len(accessUnit) {
			t.Fatalf("长度前缀=%d，期望 %d", got, len(accessUnit))
		}
		if key != 0 && bytes.Equal(encoded[4:8], accessUnit[0:4]) {
			t.Fatalf("xorKey=0x%08x 时首 u32 应被变换", key)
		}

		framer := NewDataFramer(key, 0)
		framer.Feed(encoded)
		got, ok, err := framer.Next()
		if err != nil || !ok {
			t.Fatalf("解帧失败: ok=%v err=%v", ok, err)
		}
		if !bytes.Equal(got, accessUnit) {
			t.Fatalf("xorKey=0x%08x round-trip 失败\n got=%x\nwant=%x", key, got, accessUnit)
		}
	}

	// 编码不得修改调用方的缓冲。
	if !bytes.Equal(accessUnit, []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 0, 1, 0x65, 0x88}) {
		t.Fatal("EncodeDataFrame 污染了入参")
	}
}

func TestDataFramerSplitsAcrossReads(t *testing.T) {
	first := EncodeDataFrame(bytes.Repeat([]byte{0xa5}, 300), 0)
	second := EncodeDataFrame([]byte{0, 0, 0, 1, 0x41}, 0)
	stream := append(first, second...)

	framer := NewDataFramer(0, 0)
	var sizes []int
	for i := 0; i < len(stream); i += 7 {
		end := min(i+7, len(stream))
		framer.Feed(stream[i:end])
		for {
			au, ok, err := framer.Next()
			if err != nil {
				t.Fatalf("分帧失败: %v", err)
			}
			if !ok {
				break
			}
			sizes = append(sizes, len(au))
		}
	}
	if len(sizes) != 2 || sizes[0] != 300 || sizes[1] != 5 {
		t.Fatalf("分帧结果不对: %v", sizes)
	}
}

// 手机永远不能回完全空响应，但线上真出现了 N=0 时解帧器必须能识别出来，
// 由上层记为饿死（docs/projection-protocol.md §7.4）。
func TestDataFramerReportsEmptyFrame(t *testing.T) {
	framer := NewDataFramer(0, 0)
	framer.Feed(EncodeDataFrame(nil, 0))
	au, ok, err := framer.Next()
	if err != nil || !ok {
		t.Fatalf("空帧应被解出: ok=%v err=%v", ok, err)
	}
	if len(au) != 0 {
		t.Fatalf("空帧长度应为 0，实际 %d", len(au))
	}
}

func TestDataFramerRejectsOversizedLength(t *testing.T) {
	head := make([]byte, 4)
	binary.LittleEndian.PutUint32(head, 1<<30)
	framer := NewDataFramer(0, 1<<20)
	framer.Feed(head)
	if _, _, err := framer.Next(); !errors.Is(err, ErrBadLength) {
		t.Fatalf("超长 Access Unit 应报 ErrBadLength，实际 %v", err)
	}
}
