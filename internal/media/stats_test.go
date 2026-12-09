package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCollectorCountsNALsAndAnomalies(t *testing.T) {
	collector := NewCollector()
	collector.MarkPullStart()

	idr := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 0, 1, 0x68, 0xce, 0, 0, 0, 1, 0x65, 0x88}
	if !collector.AddAccessUnit(idr) {
		t.Fatal("含 IDR 的帧应返回 true")
	}
	pFrame := []byte{0, 0, 0, 1, 0x41, 0x9a}
	if collector.AddAccessUnit(pFrame) {
		t.Fatal("P 帧不应被判成关键帧")
	}
	if collector.AddAccessUnit([]byte{1, 2, 3}) {
		t.Fatal("非 Annex-B 数据不应被计入帧")
	}
	collector.CountPull()
	collector.CountPull()
	collector.CountEmpty()
	collector.CountTimeout()

	stats := collector.Snapshot()
	if stats.Frames != 2 {
		t.Fatalf("有效帧数 %d，期望 2", stats.Frames)
	}
	if stats.Bytes != uint64(len(idr)+len(pFrame)) {
		t.Fatalf("字节数 %d，期望 %d", stats.Bytes, len(idr)+len(pFrame))
	}
	if stats.NonAnnexB != 1 {
		t.Fatalf("非 Annex-B 计数 %d，期望 1", stats.NonAnnexB)
	}
	if stats.Pulls != 2 || stats.EmptyResponses != 1 || stats.Timeouts != 1 {
		t.Fatalf("异常计数不对: %+v", stats)
	}
	if !stats.SawSPS || !stats.SawPPS || !stats.SawIDR {
		t.Fatalf("参数集/关键帧标记不对: %+v", stats)
	}
	if stats.SPSCount != 1 || stats.PPSCount != 1 || stats.IDRCount != 1 {
		t.Fatalf("NAL 计数不对: sps=%d pps=%d idr=%d", stats.SPSCount, stats.PPSCount, stats.IDRCount)
	}
	if stats.MaxFrameBytes != len(idr) {
		t.Fatalf("最大帧 %d，期望 %d", stats.MaxFrameBytes, len(idr))
	}
	if stats.LastFrameBytes != len(pFrame) {
		t.Fatalf("末帧 %d，期望 %d", stats.LastFrameBytes, len(pFrame))
	}
	types := map[int]uint64{}
	for _, nal := range stats.NALTypes {
		types[nal.Type] = nal.Count
	}
	if types[NALSPS] != 1 || types[NALPPS] != 1 || types[NALSliceIDR] != 1 || types[NALSliceNonIDR] != 1 {
		t.Fatalf("NAL 分布不对: %+v", stats.NALTypes)
	}
	if stats.FPS <= 0 || stats.BitrateKbps <= 0 {
		t.Fatalf("fps/码率应为正: fps=%f kbps=%f", stats.FPS, stats.BitrateKbps)
	}
}

func TestRecorderWritesAccessUnitsVerbatim(t *testing.T) {
	dir := t.TempDir()
	recorder, err := NewRecorder(dir, 0)
	if err != nil {
		t.Fatalf("创建 recorder 失败: %v", err)
	}
	first := []byte{0, 0, 0, 1, 0x65, 0x01}
	second := []byte{0, 0, 0, 1, 0x41, 0x02}
	for _, au := range [][]byte{first, second} {
		if err := recorder.Write(au); err != nil {
			t.Fatalf("写码流失败: %v", err)
		}
	}
	if err := recorder.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	if got := recorder.Written(); got != uint64(len(first)+len(second)) {
		t.Fatalf("写入字节数 %d，期望 %d", got, len(first)+len(second))
	}
	data, err := os.ReadFile(recorder.Path())
	if err != nil {
		t.Fatalf("读回码流失败: %v", err)
	}
	if len(SplitAccessUnits(data)) != 2 {
		t.Fatalf("落盘文件应能切出 2 个 Access Unit，实际 %d", len(SplitAccessUnits(data)))
	}
	if filepath.Dir(recorder.Path()) != dir {
		t.Fatalf("码流没写到指定目录: %s", recorder.Path())
	}
	if filepath.Ext(recorder.Path()) != ".h264" {
		t.Fatalf("码流后缀应为 .h264: %s", recorder.Path())
	}
}

// 没有上限的话，回环上不配速的拉流一分钟能写几个 GB，会把用户磁盘写满。
func TestRecorderStopsAtSizeLimitAndReportsOnce(t *testing.T) {
	recorder, err := NewRecorder(t.TempDir(), 32)
	if err != nil {
		t.Fatalf("创建 recorder 失败: %v", err)
	}
	defer recorder.Close()

	au := make([]byte, 20)
	copy(au, []byte{0, 0, 0, 1, 0x65})

	if err := recorder.Write(au); err != nil {
		t.Fatalf("第一帧应写入成功: %v", err)
	}
	// 第二帧会越界（20+20 > 32），必须被拒并报错。
	err = recorder.Write(au)
	if !errors.Is(err, ErrStreamLimitReached) {
		t.Fatalf("越界的帧应报 ErrStreamLimitReached，实际 %v", err)
	}
	if !recorder.LimitReached() {
		t.Fatal("应记录已达上限")
	}
	// 之后每帧都会调进来，不能每帧都报错刷屏。
	for i := 0; i < 3; i++ {
		if err := recorder.Write(au); err != nil {
			t.Fatalf("达到上限后应静默丢弃，实际第 %d 次又报错: %v", i, err)
		}
	}
	if written := recorder.Written(); written != 20 {
		t.Fatalf("越界的帧不该被计入，实际写了 %d 字节", written)
	}
}

func TestRecorderWithoutLimitAcceptsEverything(t *testing.T) {
	recorder, err := NewRecorder(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("创建 recorder 失败: %v", err)
	}
	defer recorder.Close()
	au := make([]byte, 1024)
	for i := 0; i < 64; i++ {
		if err := recorder.Write(au); err != nil {
			t.Fatalf("limit=0 时不该有上限: %v", err)
		}
	}
	if recorder.LimitReached() {
		t.Fatal("limit=0 不该触发上限")
	}
}

func TestNilRecorderLimitIsSafe(t *testing.T) {
	var recorder *Recorder
	if recorder.LimitReached() {
		t.Fatal("nil recorder 不该报已达上限")
	}
}

func TestNilRecorderIsSafe(t *testing.T) {
	var recorder *Recorder
	if err := recorder.Write([]byte{1}); err != nil {
		t.Fatalf("nil recorder 写入应无害: %v", err)
	}
	recorder.Flush()
	if err := recorder.Close(); err != nil {
		t.Fatalf("nil recorder 关闭应无害: %v", err)
	}
	if recorder.Path() != "" || recorder.Written() != 0 {
		t.Fatal("nil recorder 应返回零值")
	}
}
