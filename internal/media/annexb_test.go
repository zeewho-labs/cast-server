package media

import (
	"bytes"
	"testing"
)

func TestIsAnnexBAcceptsBothStartCodes(t *testing.T) {
	if !IsAnnexB([]byte{0, 0, 0, 1, 0x67}) {
		t.Fatal("4 字节起始码应被识别")
	}
	if !IsAnnexB([]byte{0, 0, 1, 0x67}) {
		t.Fatal("3 字节起始码应被识别")
	}
	if IsAnnexB([]byte{1, 2, 3, 4}) {
		t.Fatal("AVCC 长度前缀不应被当成 Annex-B")
	}
}

func TestSplitNALsHandlesMixedStartCodes(t *testing.T) {
	// SPS(0x67) 用 4 字节码，PPS(0x68) 用 3 字节码，IDR(0x65) 再用 4 字节码。
	data := []byte{
		0, 0, 0, 1, 0x67, 0x42, 0xc0,
		0, 0, 1, 0x68, 0xce,
		0, 0, 0, 1, 0x65, 0x88, 0x84,
	}
	nals := SplitNALs(data)
	if len(nals) != 3 {
		t.Fatalf("应切出 3 个 NAL，实际 %d", len(nals))
	}
	wantTypes := []int{NALSPS, NALPPS, NALSliceIDR}
	wantLens := []int{4, 3, 4}
	for i, nal := range nals {
		if nal.Type != wantTypes[i] {
			t.Fatalf("第 %d 个 NAL 类型 %d，期望 %d", i, nal.Type, wantTypes[i])
		}
		if nal.StartCodeLen != wantLens[i] {
			t.Fatalf("第 %d 个 NAL 起始码长度 %d，期望 %d", i, nal.StartCodeLen, wantLens[i])
		}
	}
	if !bytes.Equal(nals[0].Body, []byte{0x67, 0x42, 0xc0}) {
		t.Fatalf("SPS body 不对: %x", nals[0].Body)
	}
}

func TestContainsIDRScansAllNALs(t *testing.T) {
	idr := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 1, 0x68, 0xce, 0, 0, 0, 1, 0x65, 0x88}
	if !ContainsIDR(idr) {
		t.Fatal("末尾的 IDR 应被发现")
	}
	nonIDR := []byte{0, 0, 0, 1, 0x41, 0x9a, 0x00}
	if ContainsIDR(nonIDR) {
		t.Fatal("非 IDR 片不应被判成关键帧")
	}
	if ContainsIDR([]byte{0, 0, 0, 1}) {
		t.Fatal("只有起始码时不应判成关键帧")
	}
}

func TestSplitAccessUnitsGroupsParameterSetsWithFollowingSlice(t *testing.T) {
	sc := []byte{0, 0, 0, 1}
	var stream []byte
	appendNAL := func(header byte, body ...byte) {
		stream = append(stream, sc...)
		stream = append(stream, header)
		stream = append(stream, body...)
	}
	// AU1: SPS + PPS + SEI + IDR
	appendNAL(0x67, 0x42, 0xc0)
	appendNAL(0x68, 0xce)
	appendNAL(0x06, 0x05)
	appendNAL(0x65, 0x88, 0x01)
	// AU2: 单独一个 P 片
	appendNAL(0x41, 0x9a)
	// AU3: SPS + PPS + IDR（参数集必须归到后面这个 AU）
	appendNAL(0x67, 0x42, 0xc0)
	appendNAL(0x68, 0xce)
	appendNAL(0x65, 0x88, 0x02)

	units := SplitAccessUnits(stream)
	if len(units) != 3 {
		t.Fatalf("应切出 3 个 Access Unit，实际 %d", len(units))
	}
	if got := len(SplitNALs(units[0])); got != 4 {
		t.Fatalf("AU1 应含 4 个 NAL，实际 %d", got)
	}
	if got := len(SplitNALs(units[1])); got != 1 {
		t.Fatalf("AU2 应只含 P 片，实际 %d 个 NAL", got)
	}
	if got := len(SplitNALs(units[2])); got != 3 {
		t.Fatalf("AU3 应含 SPS+PPS+IDR，实际 %d 个 NAL", got)
	}
	if !ContainsIDR(units[2]) {
		t.Fatal("AU3 应含 IDR")
	}
	// 切分必须无损：拼回去等于原流。
	if !bytes.Equal(bytes.Join(units, nil), stream) {
		t.Fatal("Access Unit 拼接后与原码流不一致")
	}
}

func TestStandbyAssetIsDecodableAccessUnit(t *testing.T) {
	data := StandbyStream()
	if !IsAnnexB(data) {
		t.Fatal("内置待机码流应是 Annex-B")
	}
	units := SplitAccessUnits(data)
	if len(units) == 0 {
		t.Fatal("内置码流应至少切出一个 Access Unit")
	}
	// 车机第一帧必须能独立解码：要带 SPS + PPS + IDR。
	var sawSPS, sawPPS, sawIDR bool
	for _, nal := range SplitNALs(units[0]) {
		switch nal.Type {
		case NALSPS:
			sawSPS = true
		case NALPPS:
			sawPPS = true
		case NALSliceIDR:
			sawIDR = true
		}
	}
	if !sawSPS || !sawPPS || !sawIDR {
		t.Fatalf("首个 Access Unit 缺少参数集或 IDR: sps=%v pps=%v idr=%v", sawSPS, sawPPS, sawIDR)
	}
}

func TestSourceNeverReturnsEmptyFrame(t *testing.T) {
	source, err := NewSourceFromFile("")
	if err != nil {
		t.Fatalf("加载内置码流失败: %v", err)
	}
	if source.UnitCount() == 0 {
		t.Fatal("码流源应至少有一个 Access Unit")
	}
	// Last 在还没发过任何帧时也必须有东西可发：114 不能回空包。
	if len(source.Last()) == 0 {
		t.Fatal("Last 在首次调用时也不能为空")
	}
	for i := 0; i < source.UnitCount()*3; i++ {
		if len(source.Next()) == 0 {
			t.Fatalf("第 %d 次 Next 返回空帧", i)
		}
	}
}

func TestNewSourceRejectsNonAnnexB(t *testing.T) {
	if _, err := NewSource([]byte{1, 2, 3, 4}, "fixture"); err == nil {
		t.Fatal("非 Annex-B 数据应被拒绝")
	}
}
