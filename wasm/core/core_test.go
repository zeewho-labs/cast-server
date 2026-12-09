package core

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/protocol"
)

// telemetrySnapshot decodes the 96-byte Little-Endian TELEM_OUT struct for assertions.
type telemetrySnapshot struct {
	Width            uint32
	Height           uint32
	FPS              float32
	BitrateMbps      float32
	JitterMs         float32
	DecodeMs         float32
	GOPFrames        uint32
	LastFrameBytes   uint32
	FramesTotal      uint64
	BytesTotal       uint64
	IDRCount         uint32
	SPSCount         uint32
	PPSCount         uint32
	NonAnnexBCount   uint32
	DroppedBeforeIDR uint32
	Flags            uint32
	ProfileIDC       uint32
	LevelIDC         uint32
	StallCount       uint32
	MaxGapMs         uint32
	ReconfigCount    uint32
	LastGapMs        uint32
}

func decodeTelemetry(b []byte) telemetrySnapshot {
	return telemetrySnapshot{
		Width:            binary.LittleEndian.Uint32(b[0:4]),
		Height:           binary.LittleEndian.Uint32(b[4:8]),
		FPS:              math.Float32frombits(binary.LittleEndian.Uint32(b[8:12])),
		BitrateMbps:      math.Float32frombits(binary.LittleEndian.Uint32(b[12:16])),
		JitterMs:         math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
		DecodeMs:         math.Float32frombits(binary.LittleEndian.Uint32(b[20:24])),
		GOPFrames:        binary.LittleEndian.Uint32(b[24:28]),
		LastFrameBytes:   binary.LittleEndian.Uint32(b[28:32]),
		FramesTotal:      binary.LittleEndian.Uint64(b[32:40]),
		BytesTotal:       binary.LittleEndian.Uint64(b[40:48]),
		IDRCount:         binary.LittleEndian.Uint32(b[48:52]),
		SPSCount:         binary.LittleEndian.Uint32(b[52:56]),
		PPSCount:         binary.LittleEndian.Uint32(b[56:60]),
		NonAnnexBCount:   binary.LittleEndian.Uint32(b[60:64]),
		DroppedBeforeIDR: binary.LittleEndian.Uint32(b[64:68]),
		Flags:            binary.LittleEndian.Uint32(b[68:72]),
		ProfileIDC:       binary.LittleEndian.Uint32(b[72:76]),
		LevelIDC:         binary.LittleEndian.Uint32(b[76:80]),
		StallCount:       binary.LittleEndian.Uint32(b[80:84]),
		MaxGapMs:         binary.LittleEndian.Uint32(b[84:88]),
		ReconfigCount:    binary.LittleEndian.Uint32(b[88:92]),
		LastGapMs:        binary.LittleEndian.Uint32(b[92:96]),
	}
}

// bitWriter constructs synthetic H.264 SPS NALs for unit testing Exp-Golomb & cropping.
type bitWriter struct {
	buf    []byte
	cur    byte
	bitCnt uint8
}

func (w *bitWriter) writeBit(b uint32) {
	w.cur = (w.cur << 1) | byte(b&1)
	w.bitCnt++
	if w.bitCnt == 8 {
		w.buf = append(w.buf, w.cur)
		w.cur = 0
		w.bitCnt = 0
	}
}

func (w *bitWriter) writeBits(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.writeBit((v >> uint(i)) & 1)
	}
}

func (w *bitWriter) writeUE(v uint32) {
	codeNum := v + 1
	bits := 0
	for tmp := codeNum; tmp > 0; tmp >>= 1 {
		bits++
	}
	leadingZeros := bits - 1
	for i := 0; i < leadingZeros; i++ {
		w.writeBit(0)
	}
	w.writeBits(codeNum, bits)
}

func (w *bitWriter) writeSE(v int32) {
	var codeNum uint32
	if v > 0 {
		codeNum = uint32(v)*2 - 1
	} else {
		codeNum = uint32(-v) * 2
	}
	w.writeUE(codeNum)
}

func (w *bitWriter) finishRBSP() []byte {
	// rbsp_stop_one_bit + alignment zero bits.
	w.writeBit(1)
	for w.bitCnt != 0 {
		w.writeBit(0)
	}
	return w.buf
}

func escapeRBSP(nalHeader byte, rbsp []byte) []byte {
	out := make([]byte, 0, len(rbsp)+8)
	out = append(out, nalHeader)
	zeros := 0
	for _, b := range rbsp {
		if zeros == 2 && b <= 3 {
			out = append(out, 0x03)
			zeros = 0
		}
		out = append(out, b)
		if b == 0 {
			if zeros < 2 {
				zeros++
			}
		} else {
			zeros = 0
		}
	}
	return out
}

type syntheticSPSParams struct {
	profileIDC      uint8
	constraintFlags uint8
	levelIDC        uint8
	chromaFormatIDC uint32
	separatePlane   uint32
	bitDepthLuma    uint32
	bitDepthChroma  uint32
	withScalingList bool
	pocType         uint32
	widthMbs        uint32
	heightMapUnits  uint32
	frameMbsOnly    uint32
	cropLeft        uint32
	cropRight       uint32
	cropTop         uint32
	cropBottom      uint32
}

func buildSyntheticSPS(p syntheticSPSParams) []byte {
	var bw bitWriter
	bw.writeBits(uint32(p.profileIDC), 8)
	bw.writeBits(uint32(p.constraintFlags), 8)
	bw.writeBits(uint32(p.levelIDC), 8)
	bw.writeUE(0) // seq_parameter_set_id

	if isHighProfile(p.profileIDC) {
		bw.writeUE(p.chromaFormatIDC)
		if p.chromaFormatIDC == 3 {
			bw.writeBit(p.separatePlane)
		}
		bw.writeUE(p.bitDepthLuma)
		bw.writeUE(p.bitDepthChroma)
		bw.writeBit(0) // qpprime_y_zero_transform_bypass_flag
		if p.withScalingList {
			bw.writeBit(1) // seq_scaling_matrix_present_flag
			numLists := 8
			if p.chromaFormatIDC == 3 {
				numLists = 12
			}
			for i := 0; i < numLists; i++ {
				if i == 0 {
					bw.writeBit(1)
					// 16 entries of delta_scale = 0 -> keeps scale = 8
					for j := 0; j < 16; j++ {
						bw.writeSE(0)
					}
				} else if i == 6 {
					bw.writeBit(1)
					// delta_scale = -8 -> nextScale = 0 -> use default matrix (short circuit)
					bw.writeSE(-8)
				} else {
					bw.writeBit(0)
				}
			}
		} else {
			bw.writeBit(0)
		}
	}

	bw.writeUE(0) // log2_max_frame_num_minus4
	bw.writeUE(p.pocType)
	switch p.pocType {
	case 0:
		bw.writeUE(0)
	case 1:
		bw.writeBit(0)
		bw.writeSE(-2)
		bw.writeSE(2)
		bw.writeUE(2)
		bw.writeSE(1)
		bw.writeSE(-1)
	}

	bw.writeUE(1) // max_num_ref_frames
	bw.writeBit(0)
	bw.writeUE(p.widthMbs - 1)
	bw.writeUE(p.heightMapUnits - 1)
	bw.writeBit(p.frameMbsOnly)
	if p.frameMbsOnly == 0 {
		bw.writeBit(0) // mb_adaptive_frame_field_flag
	}
	bw.writeBit(1) // direct_8x8_inference_flag

	hasCrop := p.cropLeft != 0 || p.cropRight != 0 || p.cropTop != 0 || p.cropBottom != 0
	if hasCrop {
		bw.writeBit(1)
		bw.writeUE(p.cropLeft)
		bw.writeUE(p.cropRight)
		bw.writeUE(p.cropTop)
		bw.writeUE(p.cropBottom)
	} else {
		bw.writeBit(0)
	}
	bw.writeBit(0) // vui_parameters_present_flag

	return escapeRBSP(0x67, bw.finishRBSP())
}

func makeAnnexB(nals ...[]byte) []byte {
	var out []byte
	for i, nal := range nals {
		if i%2 == 0 {
			out = append(out, 0, 0, 0, 1)
		} else {
			out = append(out, 0, 0, 1)
		}
		out = append(out, nal...)
	}
	return out
}

func TestStandby1024x600RealAsset(t *testing.T) {
	standby := media.StandbyStream()
	if len(standby) != 3024 {
		t.Fatalf("unexpected standby asset size: got %d, want 3024", len(standby))
	}

	var eng Engine
	copy(eng.InBuf[:], standby)

	res := eng.IngestInBuf(uint32(len(standby)), 1_000_000)
	avccLen := res & MaxAvccLenMask
	if res&FlagError != 0 {
		t.Fatalf("unexpected FlagError in packed result: 0x%x", res)
	}
	if res&FlagKeyframe == 0 {
		t.Fatalf("expected FlagKeyframe set on standby IDR")
	}
	if res&FlagConfigChanged == 0 {
		t.Fatalf("expected FlagConfigChanged set on first SPS+PPS")
	}
	if res&FlagHasConfig == 0 {
		t.Fatalf("expected FlagHasConfig set")
	}

	// Standby has SEI(606B) + IDR(2374B); SPS & PPS are stripped from AVCC payload.
	wantAvccLen := uint32((4 + 606) + (4 + 2374))
	if avccLen != wantAvccLen {
		t.Fatalf("avccLen = %d, want %d", avccLen, wantAvccLen)
	}

	// Validate AVCC length prefixes and NAL types.
	avcc := eng.AvccOut[:avccLen]
	seiLen := binary.BigEndian.Uint32(avcc[0:4])
	if seiLen != 606 || avcc[4]&0x1F != NALSEI {
		t.Fatalf("first AVCC NAL: len=%d type=%d, want len=606 type=6", seiLen, avcc[4]&0x1F)
	}
	idrOff := 4 + seiLen
	idrLen := binary.BigEndian.Uint32(avcc[idrOff : idrOff+4])
	if idrLen != 2374 || avcc[idrOff+4]&0x1F != NALSliceIDR {
		t.Fatalf("second AVCC NAL: len=%d type=%d, want len=2374 type=5", idrLen, avcc[idrOff+4]&0x1F)
	}

	// Validate codec string & avcC box.
	codec := string(eng.CodecStr[:eng.CodecLen()])
	if codec != "avc1.42c01f" {
		t.Fatalf("codec = %q, want %q", codec, "avc1.42c01f")
	}
	desc := eng.AvccDesc[:eng.DescLen()]
	if len(desc) != 41 {
		t.Fatalf("avcC len = %d, want 41", len(desc))
	}
	if desc[0] != 1 || desc[1] != 0x42 || desc[2] != 0xC0 || desc[3] != 0x1F || desc[4] != 0xFF || desc[5] != 0xE1 {
		t.Fatalf("unexpected avcC header: %x", desc[:6])
	}
	if binary.BigEndian.Uint16(desc[6:8]) != 25 {
		t.Fatalf("avcC SPS len = %d, want 25", binary.BigEndian.Uint16(desc[6:8]))
	}
	ppsOff := 8 + 25
	if desc[ppsOff] != 1 || binary.BigEndian.Uint16(desc[ppsOff+1:ppsOff+3]) != 5 {
		t.Fatalf("avcC PPS header mismatch at %d: %x", ppsOff, desc[ppsOff:ppsOff+3])
	}

	// Validate 96B telemetry struct.
	if n := eng.ReadTelemetry(1_000_000); n != TelemetrySize {
		t.Fatalf("ReadTelemetry returned %d, want %d", n, TelemetrySize)
	}
	tm := decodeTelemetry(eng.TelemOut[:])
	if tm.Width != 1024 || tm.Height != 600 {
		t.Fatalf("dimensions = %dx%d, want 1024x600", tm.Width, tm.Height)
	}
	if tm.ProfileIDC != 0x42 || tm.LevelIDC != 0x1F {
		t.Fatalf("profile/level = %d/%d, want 66/31", tm.ProfileIDC, tm.LevelIDC)
	}
	if tm.FramesTotal != 1 || tm.BytesTotal != 3024 || tm.LastFrameBytes != 3024 {
		t.Fatalf("counters mismatch: frames=%d bytes=%d last=%d", tm.FramesTotal, tm.BytesTotal, tm.LastFrameBytes)
	}
	if tm.IDRCount != 1 || tm.SPSCount != 1 || tm.PPSCount != 1 {
		t.Fatalf("NAL counts mismatch: idr=%d sps=%d pps=%d", tm.IDRCount, tm.SPSCount, tm.PPSCount)
	}
	if tm.Flags != (TelemFlagSPS | TelemFlagPPS | TelemFlagIDR | TelemFlagReady) {
		t.Fatalf("flags = 0x%x, want 0x0f", tm.Flags)
	}
	if tm.ReconfigCount != 0 || tm.DroppedBeforeIDR != 0 || tm.NonAnnexBCount != 0 {
		t.Fatalf("unexpected error/reconfig counts: reconfig=%d drop=%d nonAnnexB=%d",
			tm.ReconfigCount, tm.DroppedBeforeIDR, tm.NonAnnexBCount)
	}

	// Second identical ingest must NOT trigger configChanged or increment reconfigCount.
	res2 := eng.IngestInBuf(uint32(len(standby)), 1_033_333)
	if res2&FlagConfigChanged != 0 {
		t.Fatalf("identical SPS/PPS should not set FlagConfigChanged")
	}
	if res2&FlagHasConfig == 0 || res2&FlagKeyframe == 0 {
		t.Fatalf("second standby frame missing hasConfig/keyframe: 0x%x", res2)
	}
	eng.ReadTelemetry(1_033_333)
	tm2 := decodeTelemetry(eng.TelemOut[:])
	if tm2.ReconfigCount != 0 || tm2.GOPFrames != 1 || tm2.FramesTotal != 2 {
		t.Fatalf("second ingest telemetry mismatch: reconfig=%d gop=%d frames=%d",
			tm2.ReconfigCount, tm2.GOPFrames, tm2.FramesTotal)
	}
}

func TestParseSPSProfilesAndCropping(t *testing.T) {
	tests := []struct {
		name      string
		params    syntheticSPSParams
		wantW     uint32
		wantH     uint32
		wantCodec string
		wantExt   bool
	}{
		{
			name: "Main_1920x1080_cropped",
			params: syntheticSPSParams{
				profileIDC:      77,
				constraintFlags: 0x40,
				levelIDC:        40,
				pocType:         0,
				widthMbs:        120,
				heightMapUnits:  68,
				frameMbsOnly:    1,
				cropBottom:      4, // 68*16 - 4*2 = 1080
			},
			wantW:     1920,
			wantH:     1080,
			wantCodec: "avc1.4d4028",
		},
		{
			name: "High_iPhone_Portrait_1170x2532_WithScalingList",
			params: syntheticSPSParams{
				profileIDC:      100,
				constraintFlags: 0x00,
				levelIDC:        51,
				chromaFormatIDC: 1,
				withScalingList: true,
				pocType:         0,
				widthMbs:        74,  // 1184
				heightMapUnits:  159, // 2544
				frameMbsOnly:    1,
				cropRight:       7, // 1184 - 14 = 1170
				cropBottom:      6, // 2544 - 12 = 2532
			},
			wantW:     1170,
			wantH:     2532,
			wantCodec: "avc1.640033",
			wantExt:   true,
		},
		{
			name: "High422_POCType1_Cropped",
			params: syntheticSPSParams{
				profileIDC:      122,
				constraintFlags: 0x00,
				levelIDC:        41,
				chromaFormatIDC: 2, // SubWidthC=2, SubHeightC=1
				pocType:         1,
				widthMbs:        80, // 1280
				heightMapUnits:  45, // 720
				frameMbsOnly:    1,
				cropLeft:        2, // 4 px
				cropRight:       2, // 4 px -> 1272
				cropTop:         1, // 1 px
				cropBottom:      3, // 3 px -> 716
			},
			wantW:     1272,
			wantH:     716,
			wantCodec: "avc1.7a0029",
			wantExt:   true,
		},
		{
			name: "High444_SeparateColourPlane_Interlaced",
			params: syntheticSPSParams{
				profileIDC:      244,
				constraintFlags: 0x00,
				levelIDC:        40,
				chromaFormatIDC: 3,
				separatePlane:   1, // ChromaArrayType=0 -> CropUnitX=1, CropUnitY=2
				pocType:         2,
				widthMbs:        40, // 640
				heightMapUnits:  15, // (2-0)*15*16 = 480
				frameMbsOnly:    0,
				cropRight:       4, // 636
				cropBottom:      2, // 480 - 4 = 476
			},
			wantW:     636,
			wantH:     476,
			wantCodec: "avc1.f40028",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sps := buildSyntheticSPS(tc.params)
			info, ok := ParseSPS(sps)
			if !ok {
				t.Fatalf("ParseSPS failed for %x", sps)
			}
			if info.Width != tc.wantW || info.Height != tc.wantH {
				t.Fatalf("dimensions = %dx%d, want %dx%d", info.Width, info.Height, tc.wantW, tc.wantH)
			}
			var codecBuf [CodecStrCap]byte
			n := FormatCodecString(info, codecBuf[:])
			if string(codecBuf[:n]) != tc.wantCodec {
				t.Fatalf("codec = %q, want %q", string(codecBuf[:n]), tc.wantCodec)
			}

			pps := []byte{0x68, 0xEE, 0x3C, 0x80}
			var desc [AvccDescCap]byte
			descLen := BuildAVCC(sps, pps, info, desc[:])
			wantLen := 6 + 2 + len(sps) + 1 + 2 + len(pps)
			if tc.wantExt {
				wantLen += 4
			}
			if descLen != wantLen {
				t.Fatalf("BuildAVCC len = %d, want %d", descLen, wantLen)
			}
			if tc.wantExt {
				ext := desc[descLen-4 : descLen]
				if ext[0] != (0xFC|info.ChromaFormatIDC) || ext[3] != 0 {
					t.Fatalf("unexpected High-profile avcC ext bytes: %x", ext)
				}
			}
		})
	}

	// Malformed/truncated SPS must fail gracefully.
	if _, ok := ParseSPS([]byte{0x67, 0x42}); ok {
		t.Fatalf("expected short SPS to fail")
	}
	if _, ok := ParseSPS([]byte{0x68, 0x42, 0xC0, 0x1F, 0x00}); ok {
		t.Fatalf("expected non-SPS NAL type to fail")
	}
}

func TestDynamicReconfigIDRGateAndArmIDRGate(t *testing.T) {
	spsA := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 66, constraintFlags: 0xC0, levelIDC: 31,
		pocType: 2, widthMbs: 64, heightMapUnits: 38, frameMbsOnly: 1, cropBottom: 4, // 1024x600
	})
	ppsA := []byte{0x68, 0xCE, 0x0F, 0x2C, 0x80}

	spsB := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 100, constraintFlags: 0x00, levelIDC: 51,
		chromaFormatIDC: 1, pocType: 0, widthMbs: 74, heightMapUnits: 159, frameMbsOnly: 1,
		cropRight: 7, cropBottom: 6, // 1170x2532
	})
	ppsB := []byte{0x68, 0xEE, 0x3C, 0x80}

	idr := []byte{0x65, 0x88, 0x84, 0x21, 0xA0}
	pSlice := []byte{0x41, 0x9A, 0x22, 0x11}
	aud := []byte{0x09, 0x10}
	filler := []byte{0x0C, 0xFF, 0xFF, 0x80}

	var eng Engine

	// 1. Pre-config P-frame must be dropped by IDR gate.
	res := eng.IngestAnnexB(makeAnnexB(pSlice), 100_000)
	if res&MaxAvccLenMask != 0 || res&FlagHasConfig != 0 {
		t.Fatalf("pre-config P-frame should be dropped: 0x%x", res)
	}

	// 2. Initial SPS_A + PPS_A + AUD + Filler + IDR -> emitted, configChanged=1, reconfigCount=0.
	res = eng.IngestAnnexB(makeAnnexB(aud, spsA, ppsA, filler, idr), 133_333)
	if res&FlagConfigChanged == 0 || res&FlagHasConfig == 0 || res&FlagKeyframe == 0 {
		t.Fatalf("initial IDR flags mismatch: 0x%x", res)
	}
	// AUD and Filler must be stripped; only IDR (4+5=9 bytes) remains in AVCC_OUT.
	if res&MaxAvccLenMask != uint32(4+len(idr)) {
		t.Fatalf("avccLen = %d, want %d (AUD/Filler/SPS/PPS stripped)", res&MaxAvccLenMask, 4+len(idr))
	}

	// 3. P-frame after IDR opens gate -> emitted!
	res = eng.IngestAnnexB(makeAnnexB(pSlice), 166_666)
	if res&MaxAvccLenMask != uint32(4+len(pSlice)) || res&FlagKeyframe != 0 || res&FlagConfigChanged != 0 {
		t.Fatalf("steady P-frame mismatch: 0x%x", res)
	}

	// 4. Dynamic SPS_B + PPS_B change arriving with a stale P-frame -> reconfigCount++,
	//    width/height updated to 1170x2532, IDR gate re-armed so stale P-frame is DROPPED!
	res = eng.IngestAnnexB(makeAnnexB(spsB, ppsB, pSlice), 200_000)
	if res&FlagConfigChanged == 0 || res&FlagHasConfig == 0 {
		t.Fatalf("expected configChanged on SPS_B/PPS_B: 0x%x", res)
	}
	if res&MaxAvccLenMask != 0 {
		t.Fatalf("expected stale P-frame after config change to be dropped by IDR gate, got len=%d", res&MaxAvccLenMask)
	}
	eng.ReadTelemetry(200_000)
	tm := decodeTelemetry(eng.TelemOut[:])
	if tm.Width != 1170 || tm.Height != 2532 || tm.ReconfigCount != 1 || tm.DroppedBeforeIDR != 2 {
		t.Fatalf("post-reconfig telemetry mismatch: %dx%d reconfig=%d drop=%d",
			tm.Width, tm.Height, tm.ReconfigCount, tm.DroppedBeforeIDR)
	}
	if tm.Flags&TelemFlagReady != 0 {
		t.Fatalf("expected ready flag cleared while IDR gate armed")
	}

	// 5. Subsequent P-frame while IDR gate armed is still dropped.
	res = eng.IngestAnnexB(makeAnnexB(pSlice), 233_333)
	if res&MaxAvccLenMask != 0 {
		t.Fatalf("P-frame should remain gated until IDR")
	}

	// 6. IDR opens gate cleanly.
	res = eng.IngestAnnexB(makeAnnexB(idr), 266_666)
	if res&FlagKeyframe == 0 || res&MaxAvccLenMask != uint32(4+len(idr)) {
		t.Fatalf("post-reconfig IDR should open gate: 0x%x", res)
	}

	// 7. Manual ArmIDRGate preserves cumulative counters & config, drops P-frames until IDR.
	eng.ArmIDRGate()
	res = eng.IngestAnnexB(makeAnnexB(pSlice), 300_000)
	if res&MaxAvccLenMask != 0 || res&FlagHasConfig == 0 {
		t.Fatalf("ArmIDRGate should drop P-frame while preserving config: 0x%x", res)
	}
	eng.ReadTelemetry(300_000)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.FramesTotal != 7 || tm.ReconfigCount != 1 || tm.DroppedBeforeIDR != 4 || tm.Width != 1170 {
		t.Fatalf("ArmIDRGate unexpectedly altered counters/config: %+v", tm)
	}

	// 8. IDR after ArmIDRGate restores ready state.
	res = eng.IngestAnnexB(makeAnnexB(idr), 333_333)
	if res&FlagKeyframe == 0 || res&MaxAvccLenMask == 0 {
		t.Fatalf("IDR after ArmIDRGate failed: 0x%x", res)
	}
	eng.ReadTelemetry(333_333)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.Flags&TelemFlagReady == 0 {
		t.Fatalf("expected ready flag restored after IDR")
	}

	// 9. PPS-only byte diff triggers reconfigCount == 2.
	ppsC := []byte{0x68, 0xEE, 0x3C, 0x81}
	res = eng.IngestAnnexB(makeAnnexB(ppsC, idr), 366_666)
	if res&FlagConfigChanged == 0 || res&FlagKeyframe == 0 {
		t.Fatalf("PPS-only change + IDR should set configChanged and keyframe: 0x%x", res)
	}
	eng.ReadTelemetry(366_666)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.ReconfigCount != 2 {
		t.Fatalf("reconfigCount = %d, want 2", tm.ReconfigCount)
	}

	// 10. Reset clears everything.
	eng.Reset()
	if eng.DescLen() != 0 || eng.CodecLen() != 0 {
		t.Fatalf("Reset did not clear descriptors")
	}
	eng.ReadTelemetry(400_000)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.FramesTotal != 0 || tm.ReconfigCount != 0 || tm.Width != 0 || tm.Flags != 0 {
		t.Fatalf("Reset did not clear telemetry: %+v", tm)
	}
}

func TestAnnexBTrailingZerosAndNonAnnexB(t *testing.T) {
	sps := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 66, constraintFlags: 0xC0, levelIDC: 31,
		pocType: 2, widthMbs: 20, heightMapUnits: 15, frameMbsOnly: 1, // 320x240
	})
	pps := []byte{0x68, 0xCE, 0x3C, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}

	// Mix leading_zero_8bits, 5-byte 00 00 00 00 01 boundary, and trailing_zero_8bits.
	var frame []byte
	frame = append(frame, 0, 0, 0, 0, 1) // 5B leading zero + start code
	frame = append(frame, sps...)
	frame = append(frame, 0, 0) // trailing_zero_8bits
	frame = append(frame, 0, 0, 1)
	frame = append(frame, pps...)
	frame = append(frame, 0, 0, 0, 0, 1) // extra zero before 4B SC
	frame = append(frame, idr...)
	frame = append(frame, 0, 0, 0) // trailing_zero_8bits at end of stream

	var eng Engine
	res := eng.IngestAnnexB(frame, 1_000_000)
	if res&FlagError != 0 || res&FlagKeyframe == 0 || res&FlagHasConfig == 0 {
		t.Fatalf("unexpected result for padded Annex-B: 0x%x", res)
	}
	if res&MaxAvccLenMask != uint32(4+len(idr)) {
		t.Fatalf("trailing zeros were not trimmed: avccLen=%d, want %d", res&MaxAvccLenMask, 4+len(idr))
	}

	// Reject non-Annex-B (AVCC length-prefixed frame containing 00 00 01 inside payload).
	nonAnnexB := []byte{0x00, 0x00, 0x00, 0x05, 0x65, 0x00, 0x00, 0x01, 0xFF}
	resErr := eng.IngestAnnexB(nonAnnexB, 1_033_333)
	if resErr&FlagError == 0 || resErr&MaxAvccLenMask != 0 {
		t.Fatalf("expected FlagError for non-Annex-B: 0x%x", resErr)
	}
	if resErr&FlagHasConfig == 0 {
		t.Fatalf("expected FlagHasConfig preserved on non-Annex-B error")
	}
	eng.ReadTelemetry(1_033_333)
	tm := decodeTelemetry(eng.TelemOut[:])
	if tm.NonAnnexBCount != 1 {
		t.Fatalf("nonAnnexBCount = %d, want 1", tm.NonAnnexBCount)
	}
}

func TestMetricsStallGapsRollingFPSJitterAndDecodeEMA(t *testing.T) {
	sps := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 66, constraintFlags: 0xC0, levelIDC: 31,
		pocType: 2, widthMbs: 64, heightMapUnits: 38, frameMbsOnly: 1, cropBottom: 4,
	})
	pps := []byte{0x68, 0xCE, 0x0F, 0x2C, 0x80}
	idr := make([]byte, 1000)
	idr[0] = 0x65
	idr[999] = 0x80
	pSlice := make([]byte, 500)
	pSlice[0] = 0x41
	pSlice[499] = 0x80

	idrAU := makeAnnexB(sps, pps, idr)
	pAU := makeAnnexB(pSlice)

	var eng Engine
	const dtUs = uint64(33_333) // 30 fps
	ts := uint64(10_000_000)

	// Feed 30 frames (3 GOPs of 10 frames each) at steady 30 fps.
	for i := 0; i < 30; i++ {
		if i%10 == 0 {
			eng.IngestAnnexB(idrAU, ts)
		} else {
			eng.IngestAnnexB(pAU, ts)
		}
		ts += dtUs
	}
	lastTs := ts - dtUs

	eng.ReadTelemetry(lastTs)
	tm := decodeTelemetry(eng.TelemOut[:])
	if tm.FPS < 29.5 || tm.FPS > 30.5 {
		t.Fatalf("fps = %.2f, want ~30.0", tm.FPS)
	}
	if tm.BitrateMbps <= 0 {
		t.Fatalf("bitrateMbps = %v, want > 0", tm.BitrateMbps)
	}
	if tm.GOPFrames != 10 {
		t.Fatalf("gopFrames = %d, want 10", tm.GOPFrames)
	}
	if tm.JitterMs > 0.01 {
		t.Fatalf("steady stream jitterMs = %.4f, want ~0", tm.JitterMs)
	}
	if tm.StallCount != 0 || tm.LastGapMs != 33 || tm.MaxGapMs != 33 {
		t.Fatalf("steady gap stats mismatch: stall=%d last=%d max=%d", tm.StallCount, tm.LastGapMs, tm.MaxGapMs)
	}

	// Lock-screen stall: 1500 ms gap (> 1000 ms threshold).
	lastTs += 1_500_000
	eng.IngestAnnexB(idrAU, lastTs)
	eng.ReadTelemetry(lastTs)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.StallCount != 1 || tm.LastGapMs != 1500 || tm.MaxGapMs != 1500 {
		t.Fatalf("post-stall gap stats mismatch: stall=%d last=%d max=%d", tm.StallCount, tm.LastGapMs, tm.MaxGapMs)
	}
	if tm.JitterMs <= 0 {
		t.Fatalf("expected non-zero RFC 3550 jitter after stall, got %.4f", tm.JitterMs)
	}

	// 900 ms gap (below 1000 ms threshold) must NOT increment stallCount or overwrite maxGapMs.
	lastTs += 900_000
	eng.IngestAnnexB(pAU, lastTs)
	eng.ReadTelemetry(lastTs)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.StallCount != 1 || tm.LastGapMs != 900 || tm.MaxGapMs != 1500 {
		t.Fatalf("sub-threshold gap stats mismatch: stall=%d last=%d max=%d", tm.StallCount, tm.LastGapMs, tm.MaxGapMs)
	}

	// Second stall: 2400 ms gap.
	lastTs += 2_400_000
	eng.IngestAnnexB(idrAU, lastTs)
	eng.ReadTelemetry(lastTs)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.StallCount != 2 || tm.LastGapMs != 2400 || tm.MaxGapMs != 2400 {
		t.Fatalf("second stall stats mismatch: stall=%d last=%d max=%d", tm.StallCount, tm.LastGapMs, tm.MaxGapMs)
	}

	// Decode latency EMA.
	eng.RecordDecodeUs(4500)
	eng.ReadTelemetry(lastTs)
	tm = decodeTelemetry(eng.TelemOut[:])
	if math.Abs(float64(tm.DecodeMs)-4.5) > 0.001 {
		t.Fatalf("first decodeMs = %v, want 4.5", tm.DecodeMs)
	}
	eng.RecordDecodeUs(9500)
	eng.ReadTelemetry(lastTs)
	tm = decodeTelemetry(eng.TelemOut[:])
	if math.Abs(float64(tm.DecodeMs)-5.5) > 0.001 {
		t.Fatalf("EMA decodeMs = %v, want 5.5", tm.DecodeMs)
	}

	// Rolling FPS decays to 0 after > 1.5s silence.
	eng.ReadTelemetry(lastTs + 2_000_000)
	tm = decodeTelemetry(eng.TelemOut[:])
	if tm.FPS != 0 || tm.BitrateMbps != 0 {
		t.Fatalf("expected 0 fps/bitrate after >1.5s silence, got fps=%v mbps=%v", tm.FPS, tm.BitrateMbps)
	}
}

func TestLoadAndStepStream(t *testing.T) {
	// 1. Real standby-1024x600.h264 (1 AU).
	standby := media.StandbyStream()
	var eng Engine
	copy(eng.InBuf[:], standby)
	count := eng.LoadStream(uint32(len(standby)))
	if count != 1 {
		t.Fatalf("standby AU count = %d, want 1", count)
	}
	// Overwrite InBuf to verify streamBuf is isolated.
	for i := range standby {
		eng.InBuf[i] = 0xAA
	}
	for i := uint32(0); i < 5; i++ {
		res := eng.StepStream(i, uint64(i)*33_333)
		if res&FlagError != 0 || res&FlagKeyframe == 0 || res&FlagHasConfig == 0 {
			t.Fatalf("StepStream(%d) failed: 0x%x", i, res)
		}
		if i == 0 && res&FlagConfigChanged == 0 {
			t.Fatalf("StepStream(0) should set FlagConfigChanged")
		}
		if i > 0 && res&FlagConfigChanged != 0 {
			t.Fatalf("StepStream(%d) should not set FlagConfigChanged", i)
		}
	}

	// 2. Multi-AU stream: matches media.SplitAccessUnits count & wraps via idx % count.
	sps := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 66, constraintFlags: 0xC0, levelIDC: 31,
		pocType: 2, widthMbs: 64, heightMapUnits: 38, frameMbsOnly: 1, cropBottom: 4,
	})
	pps := []byte{0x68, 0xCE, 0x0F, 0x2C, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}
	p1 := []byte{0x41, 0x9A, 0x11}
	p2 := []byte{0x41, 0x9A, 0x22}

	var multi []byte
	multi = append(multi, makeAnnexB(sps, pps, idr)...)
	multi = append(multi, makeAnnexB(p1)...)
	multi = append(multi, makeAnnexB(p2)...)
	multi = append(multi, makeAnnexB(sps, pps, idr)...)
	multi = append(multi, makeAnnexB(p1)...)

	wantUnits := media.SplitAccessUnits(multi)
	eng.Reset()
	copy(eng.InBuf[:], multi)
	gotCount := eng.LoadStream(uint32(len(multi)))
	if int(gotCount) != len(wantUnits) || gotCount != 5 {
		t.Fatalf("multi AU count = %d, media.SplitAccessUnits = %d, want 5", gotCount, len(wantUnits))
	}
	// Step 10 frames (2 full loops): idx 0,3,5,8 are keyframes; 1,2,4,6,7,9 are P-frames.
	for i := uint32(0); i < 10; i++ {
		res := eng.StepStream(i, uint64(i)*33_333)
		wantKF := (i%5 == 0) || (i%5 == 3)
		gotKF := res&FlagKeyframe != 0
		if gotKF != wantKF {
			t.Fatalf("StepStream(%d) keyframe=%v, want %v (res=0x%x)", i, gotKF, wantKF, res)
		}
		if res&MaxAvccLenMask == 0 {
			t.Fatalf("StepStream(%d) produced empty AVCC", i)
		}
	}
}

func TestEncodeTouchMatchesProtocolByteForByte(t *testing.T) {
	var eng Engine

	cases := []struct {
		name         string
		action       uint32
		nx, ny       float32
		wantX, wantY uint16
		slot         uint32
		keyValue     uint32
		tsMs         uint64
	}{
		{"Down_Center", TouchActionDown, 0.5, 0.5, 5000, 5000, 0, 0, 1733749200123},
		{"Move_EdgeClampLow", TouchActionMove, -0.25, 0.0, 0, 0, 1, 0, 1733749200140},
		{"Up_EdgeClampHigh", TouchActionUp, 1.5, 1.0, 10000, 10000, 2, 0, 1733749200180},
		{"Key_Home_NaNClamp", TouchActionKey, float32(math.NaN()), 0.1234, 0, 1234, 0, 3, 42},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := eng.EncodeTouch(tc.action, tc.nx, tc.ny, tc.slot, tc.keyValue, tc.tsMs)
			if n != TouchWSFrameBytes {
				t.Fatalf("EncodeTouch returned %d, want %d", n, TouchWSFrameBytes)
			}
			frame := eng.TouchOut[:n]
			wantHeader := []byte{0x5A, 0x10, 0x00, 18}
			if !bytes.Equal(frame[0:4], wantHeader) {
				t.Fatalf("header = %x, want %x", frame[0:4], wantHeader)
			}

			expectedProto := protocol.ScreenEvent{
				EventType:    uint16(tc.action),
				X:            tc.wantX,
				Y:            tc.wantY,
				Slot:         uint16(tc.slot),
				KeyValue:     uint16(tc.keyValue),
				Timespan:     tc.tsMs,
				WithTimespan: true,
			}
			wantPayload := expectedProto.Encode()
			if !bytes.Equal(frame[4:22], wantPayload) {
				t.Fatalf("ScreenEvent payload mismatch:\ngot:  %x\nwant: %x", frame[4:22], wantPayload)
			}

			decoded, err := protocol.DecodeScreenEvent(frame[4:22])
			if err != nil {
				t.Fatalf("protocol.DecodeScreenEvent rejected frame: %v", err)
			}
			if decoded != expectedProto {
				t.Fatalf("decoded ScreenEvent = %+v, want %+v", decoded, expectedProto)
			}
		})
	}

	// Invalid actions must return 0.
	for _, bad := range []uint32{0, 5, 99, 0xFFFF} {
		if n := eng.EncodeTouch(bad, 0.5, 0.5, 0, 0, 1); n != 0 {
			t.Fatalf("invalid action %d returned %d, want 0", bad, n)
		}
	}
}

func TestZeroAllocHotPaths(t *testing.T) {
	standby := media.StandbyStream()
	var eng Engine
	copy(eng.InBuf[:], standby)
	n := uint32(len(standby))

	// Warm up initial config & stream load.
	eng.LoadStream(n)
	eng.IngestInBuf(n, 1_000_000)

	var ts uint64 = 2_000_000
	if allocs := testing.AllocsPerRun(500, func() {
		ts += 33_333
		_ = eng.IngestInBuf(n, ts)
	}); allocs != 0 {
		t.Fatalf("IngestInBuf allocated %.2f allocs/op, want 0", allocs)
	}

	var idx uint32
	if allocs := testing.AllocsPerRun(500, func() {
		idx++
		ts += 33_333
		_ = eng.StepStream(idx, ts)
	}); allocs != 0 {
		t.Fatalf("StepStream allocated %.2f allocs/op, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(500, func() {
		_ = eng.ReadTelemetry(ts)
	}); allocs != 0 {
		t.Fatalf("ReadTelemetry allocated %.2f allocs/op, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(500, func() {
		eng.RecordDecodeUs(2500)
	}); allocs != 0 {
		t.Fatalf("RecordDecodeUs allocated %.2f allocs/op, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(500, func() {
		_ = eng.EncodeTouch(TouchActionMove, 0.42, 0.73, 0, 0, 123456)
	}); allocs != 0 {
		t.Fatalf("EncodeTouch allocated %.2f allocs/op, want 0", allocs)
	}

	// Also prove 0 allocs during dynamic SPS re-parse + avcC rebuild.
	spsA := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 66, constraintFlags: 0xC0, levelIDC: 31,
		pocType: 2, widthMbs: 64, heightMapUnits: 38, frameMbsOnly: 1, cropBottom: 4,
	})
	spsB := buildSyntheticSPS(syntheticSPSParams{
		profileIDC: 100, constraintFlags: 0x00, levelIDC: 51,
		chromaFormatIDC: 1, withScalingList: true, pocType: 0,
		widthMbs: 74, heightMapUnits: 159, frameMbsOnly: 1, cropRight: 7, cropBottom: 6,
	})
	pps := []byte{0x68, 0xCE, 0x0F, 0x2C, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}
	auA := makeAnnexB(spsA, pps, idr)
	auB := makeAnnexB(spsB, pps, idr)

	toggle := false
	if allocs := testing.AllocsPerRun(200, func() {
		ts += 33_333
		toggle = !toggle
		if toggle {
			_ = eng.IngestAnnexB(auA, ts)
		} else {
			_ = eng.IngestAnnexB(auB, ts)
		}
	}); allocs != 0 {
		t.Fatalf("dynamic SPS reconfig IngestAnnexB allocated %.2f allocs/op, want 0", allocs)
	}
}

func BenchmarkIngestStandby(b *testing.B) {
	standby := media.StandbyStream()
	var eng Engine
	copy(eng.InBuf[:], standby)
	n := uint32(len(standby))
	eng.IngestInBuf(n, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.IngestInBuf(n, uint64(i)*33_333)
	}
}

func BenchmarkStepStream(b *testing.B) {
	standby := media.StandbyStream()
	var eng Engine
	copy(eng.InBuf[:], standby)
	eng.LoadStream(uint32(len(standby)))
	eng.StepStream(0, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.StepStream(uint32(i), uint64(i)*33_333)
	}
}

func BenchmarkReadTelemetry(b *testing.B) {
	standby := media.StandbyStream()
	var eng Engine
	copy(eng.InBuf[:], standby)
	n := uint32(len(standby))
	for i := 0; i < 60; i++ {
		eng.IngestInBuf(n, uint64(i)*33_333)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.ReadTelemetry(60 * 33_333)
	}
}

func BenchmarkEncodeTouch(b *testing.B) {
	var eng Engine
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.EncodeTouch(TouchActionMove, 0.5, 0.5, 0, 0, uint64(i))
	}
}
