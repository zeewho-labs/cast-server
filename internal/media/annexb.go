// Package media 负责 H.264 Annex-B 解析、码流统计与落盘。
package media

import "bytes"

// H.264 NAL 单元类型（RFC 6184 / ITU-T H.264 表 7-1）。
const (
	NALSliceNonIDR = 1
	NALSliceDPA    = 2
	NALSliceDPB    = 3
	NALSliceDPC    = 4
	NALSliceIDR    = 5
	NALSEI         = 6
	NALSPS         = 7
	NALPPS         = 8
	NALAUD         = 9
	NALEndSeq      = 10
	NALEndStream   = 11
	NALFiller      = 12
)

// NALTypeName 返回 NAL 类型的可读名。
func NALTypeName(t int) string {
	switch t {
	case NALSliceNonIDR:
		return "P/B slice"
	case NALSliceIDR:
		return "IDR"
	case NALSEI:
		return "SEI"
	case NALSPS:
		return "SPS"
	case NALPPS:
		return "PPS"
	case NALAUD:
		return "AUD"
	case NALEndSeq:
		return "EOSeq"
	case NALEndStream:
		return "EOStream"
	case NALFiller:
		return "Filler"
	case NALSliceDPA, NALSliceDPB, NALSliceDPC:
		return "DP slice"
	default:
		return "other"
	}
}

// NAL 是一个已剥掉起始码的 NAL 单元视图（切片指向原缓冲，不复制）。
type NAL struct {
	Type          int
	StartCodeLen  int
	Offset        int // NAL 头（含 nal_ref_idc）在原缓冲中的偏移
	Body          []byte
	RefIdc        int
	ForbiddenZero bool
}

// IsAnnexB 判断缓冲是否以 4 字节或 3 字节起始码开头。
// 与 easyconn-pi/src/protocol.rs is_annex_b 同语义。
func IsAnnexB(b []byte) bool {
	return bytes.HasPrefix(b, []byte{0, 0, 0, 1}) || bytes.HasPrefix(b, []byte{0, 0, 1})
}

// SplitNALs 扫描 Annex-B 缓冲，返回所有 NAL 单元。
// 同时接受 00 00 00 01 与 00 00 01 两种起始码。
func SplitNALs(data []byte) []NAL {
	var out []NAL
	starts := make([][2]int, 0, 8) // {起始码位置, 起始码长度}
	for i := 0; i+3 <= len(data); {
		switch {
		case i+4 <= len(data) && data[i] == 0 && data[i+1] == 0 && data[i+2] == 0 && data[i+3] == 1:
			starts = append(starts, [2]int{i, 4})
			i += 4
		case data[i] == 0 && data[i+1] == 0 && data[i+2] == 1:
			starts = append(starts, [2]int{i, 3})
			i += 3
		default:
			i++
		}
	}
	for idx, start := range starts {
		headerAt := start[0] + start[1]
		if headerAt >= len(data) {
			continue
		}
		end := len(data)
		if idx+1 < len(starts) {
			end = starts[idx+1][0]
		}
		header := data[headerAt]
		out = append(out, NAL{
			Type:          int(header & 0x1f),
			StartCodeLen:  start[1],
			Offset:        headerAt,
			Body:          data[headerAt:end],
			RefIdc:        int(header>>5) & 0x3,
			ForbiddenZero: header&0x80 != 0,
		})
	}
	return out
}

// ContainsIDR 判断缓冲里是否含 IDR 片。
func ContainsIDR(data []byte) bool {
	for _, nal := range SplitNALs(data) {
		if nal.Type == NALSliceIDR {
			return true
		}
	}
	return false
}

// SplitAccessUnits 把一段 Annex-B 码流切成 Access Unit。
//
// 切分规则：遇到 VCL NAL（片类型 1..5）时，如果当前 AU 里已经有过 VCL NAL，
// 就在这里开新 AU；参数集/SEI/AUD（6/7/8/9）归属其后的那个 AU。这对
// 单 slice per frame 的编码器（MediaCodec / VideoToolbox / x264 默认）是正确的，
// 也是 easyconn-pi 的 standby 资源与手机侧编码输出的形态。
func SplitAccessUnits(data []byte) [][]byte {
	nals := SplitNALs(data)
	if len(nals) == 0 {
		return nil
	}
	var units [][]byte
	unitStart := nals[0].Offset - nals[0].StartCodeLen
	seenVCL := false
	// 上一个 VCL 之后第一个非 VCL NAL 的位置：参数集/SEI/AUD 属于下一个 AU，
	// 所以真正的切点在它们前面，而不是在下一个 VCL 前面。
	pendingBoundary := -1
	for _, nal := range nals {
		start := nal.Offset - nal.StartCodeLen
		isVCL := nal.Type >= NALSliceNonIDR && nal.Type <= NALSliceIDR
		if !isVCL {
			if seenVCL && pendingBoundary < 0 {
				pendingBoundary = start
			}
			continue
		}
		if seenVCL {
			boundary := start
			if pendingBoundary >= 0 {
				boundary = pendingBoundary
			}
			units = append(units, data[unitStart:boundary])
			unitStart = boundary
		}
		seenVCL = true
		pendingBoundary = -1
	}
	if unitStart < len(data) {
		units = append(units, data[unitStart:])
	}
	return units
}
