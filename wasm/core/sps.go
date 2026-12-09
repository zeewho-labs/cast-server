package core

import "encoding/binary"

// SPSInfo holds key fields parsed from an H.264 Sequence Parameter Set (NAL type 7).
type SPSInfo struct {
	Width                uint32
	Height               uint32
	ProfileIDC           uint8
	ConstraintSetFlags   uint8
	LevelIDC             uint8
	ChromaFormatIDC      uint8
	BitDepthLumaMinus8   uint8
	BitDepthChromaMinus8 uint8
}

// bitReader reads MSB-first bits and Exp-Golomb codes from an RBSP byte slice.
type bitReader struct {
	data   []byte
	bitPos int
	bitLen int
}

func newBitReader(rbsp []byte) bitReader {
	return bitReader{
		data:   rbsp,
		bitPos: 0,
		bitLen: len(rbsp) * 8,
	}
}

func (r *bitReader) readBit() (uint32, bool) {
	if r.bitPos >= r.bitLen {
		return 0, false
	}
	b := (r.data[r.bitPos>>3] >> uint(7-(r.bitPos&7))) & 1
	r.bitPos++
	return uint32(b), true
}

func (r *bitReader) readBits(n int) (uint32, bool) {
	if n < 0 || n > 32 || r.bitPos+n > r.bitLen {
		return 0, false
	}
	var v uint32
	for i := 0; i < n; i++ {
		bit := (r.data[r.bitPos>>3] >> uint(7-(r.bitPos&7))) & 1
		v = (v << 1) | uint32(bit)
		r.bitPos++
	}
	return v, true
}

// readUE reads an unsigned Exp-Golomb code ue(v).
func (r *bitReader) readUE() (uint32, bool) {
	leadingZeros := 0
	for {
		bit, ok := r.readBit()
		if !ok {
			return 0, false
		}
		if bit != 0 {
			break
		}
		leadingZeros++
		if leadingZeros > 31 {
			return 0, false
		}
	}
	if leadingZeros == 0 {
		return 0, true
	}
	suffix, ok := r.readBits(leadingZeros)
	if !ok {
		return 0, false
	}
	return ((uint32(1) << uint(leadingZeros)) - 1) + suffix, true
}

// readSE reads a signed Exp-Golomb code se(v).
func (r *bitReader) readSE() (int32, bool) {
	codeNum, ok := r.readUE()
	if !ok {
		return 0, false
	}
	if codeNum&1 == 1 {
		return int32((codeNum + 1) >> 1), true
	}
	return -int32(codeNum >> 1), true
}

// unescapeRBSP copies the payload of a NAL unit (starting after the 1-byte NAL
// header) into dst, removing H.264 emulation prevention bytes (00 00 03 -> 00 00).
func unescapeRBSP(nal []byte, dst []byte) int {
	if len(nal) <= 1 {
		return 0
	}
	zeros := 0
	out := 0
	for i := 1; i < len(nal); i++ {
		b := nal[i]
		if zeros == 2 && b == 0x03 {
			zeros = 0
			continue
		}
		if out >= len(dst) {
			break
		}
		dst[out] = b
		out++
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

func isHighProfile(profileIDC uint8) bool {
	switch profileIDC {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		return true
	default:
		return false
	}
}

func skipScalingList(br *bitReader, size int) bool {
	lastScale := int32(8)
	nextScale := int32(8)
	for j := 0; j < size; j++ {
		if nextScale != 0 {
			delta, ok := br.readSE()
			if !ok {
				return false
			}
			nextScale = (lastScale + delta + 256) & 255
		}
		if nextScale != 0 {
			lastScale = nextScale
		}
	}
	return true
}

// ParseSPS parses an H.264 SPS NAL unit (including the leading NAL header byte,
// typically 0x67 or 0x27) into SPSInfo using only stack memory (0 heap allocs).
func ParseSPS(nal []byte) (SPSInfo, bool) {
	if len(nal) < 4 || (nal[0]&0x1F) != NALSPS {
		return SPSInfo{}, false
	}

	var rbspBuf [1024]byte
	rbspLen := unescapeRBSP(nal, rbspBuf[:])
	if rbspLen < 4 {
		return SPSInfo{}, false
	}

	br := newBitReader(rbspBuf[:rbspLen])

	profileIDC, ok := br.readBits(8)
	if !ok {
		return SPSInfo{}, false
	}
	constraintFlags, ok := br.readBits(8)
	if !ok {
		return SPSInfo{}, false
	}
	levelIDC, ok := br.readBits(8)
	if !ok {
		return SPSInfo{}, false
	}
	// seq_parameter_set_id
	if _, ok := br.readUE(); !ok {
		return SPSInfo{}, false
	}

	chromaFormatIDC := uint32(1)
	separateColourPlane := uint32(0)
	bitDepthLumaMinus8 := uint32(0)
	bitDepthChromaMinus8 := uint32(0)

	if isHighProfile(uint8(profileIDC)) {
		chromaFormatIDC, ok = br.readUE()
		if !ok || chromaFormatIDC > 3 {
			return SPSInfo{}, false
		}
		if chromaFormatIDC == 3 {
			separateColourPlane, ok = br.readBit()
			if !ok {
				return SPSInfo{}, false
			}
		}
		bitDepthLumaMinus8, ok = br.readUE()
		if !ok || bitDepthLumaMinus8 > 6 {
			return SPSInfo{}, false
		}
		bitDepthChromaMinus8, ok = br.readUE()
		if !ok || bitDepthChromaMinus8 > 6 {
			return SPSInfo{}, false
		}
		// qpprime_y_zero_transform_bypass_flag
		if _, ok := br.readBit(); !ok {
			return SPSInfo{}, false
		}
		scalingMatrixPresent, ok := br.readBit()
		if !ok {
			return SPSInfo{}, false
		}
		if scalingMatrixPresent != 0 {
			numLists := 8
			if chromaFormatIDC == 3 {
				numLists = 12
			}
			for i := 0; i < numLists; i++ {
				listPresent, ok := br.readBit()
				if !ok {
					return SPSInfo{}, false
				}
				if listPresent != 0 {
					size := 16
					if i >= 6 {
						size = 64
					}
					if !skipScalingList(&br, size) {
						return SPSInfo{}, false
					}
				}
			}
		}
	}

	// log2_max_frame_num_minus4
	if _, ok := br.readUE(); !ok {
		return SPSInfo{}, false
	}
	picOrderCntType, ok := br.readUE()
	if !ok || picOrderCntType > 2 {
		return SPSInfo{}, false
	}
	switch picOrderCntType {
	case 0:
		// log2_max_pic_order_cnt_lsb_minus4
		if _, ok := br.readUE(); !ok {
			return SPSInfo{}, false
		}
	case 1:
		// delta_pic_order_always_zero_flag
		if _, ok := br.readBit(); !ok {
			return SPSInfo{}, false
		}
		// offset_for_non_ref_pic
		if _, ok := br.readSE(); !ok {
			return SPSInfo{}, false
		}
		// offset_for_top_to_bottom_field
		if _, ok := br.readSE(); !ok {
			return SPSInfo{}, false
		}
		numRefFramesInPOC, ok := br.readUE()
		if !ok || numRefFramesInPOC > 255 {
			return SPSInfo{}, false
		}
		for i := uint32(0); i < numRefFramesInPOC; i++ {
			if _, ok := br.readSE(); !ok {
				return SPSInfo{}, false
			}
		}
	}

	// max_num_ref_frames
	if _, ok := br.readUE(); !ok {
		return SPSInfo{}, false
	}
	// gaps_in_frame_num_value_allowed_flag
	if _, ok := br.readBit(); !ok {
		return SPSInfo{}, false
	}

	picWidthInMbsMinus1, ok := br.readUE()
	if !ok || picWidthInMbsMinus1 > 1024 {
		return SPSInfo{}, false
	}
	picHeightInMapUnitsMinus1, ok := br.readUE()
	if !ok || picHeightInMapUnitsMinus1 > 1024 {
		return SPSInfo{}, false
	}

	frameMbsOnlyFlag, ok := br.readBit()
	if !ok {
		return SPSInfo{}, false
	}
	if frameMbsOnlyFlag == 0 {
		// mb_adaptive_frame_field_flag
		if _, ok := br.readBit(); !ok {
			return SPSInfo{}, false
		}
	}
	// direct_8x8_inference_flag
	if _, ok := br.readBit(); !ok {
		return SPSInfo{}, false
	}

	frameCroppingFlag, ok := br.readBit()
	if !ok {
		return SPSInfo{}, false
	}
	var cropLeft, cropRight, cropTop, cropBottom uint32
	if frameCroppingFlag != 0 {
		if cropLeft, ok = br.readUE(); !ok {
			return SPSInfo{}, false
		}
		if cropRight, ok = br.readUE(); !ok {
			return SPSInfo{}, false
		}
		if cropTop, ok = br.readUE(); !ok {
			return SPSInfo{}, false
		}
		if cropBottom, ok = br.readUE(); !ok {
			return SPSInfo{}, false
		}
	}

	// Compute cropped picture dimensions per ITU-T H.264 Table 6-1 & eq. 7-18..7-21.
	chromaArrayType := chromaFormatIDC
	if separateColourPlane != 0 {
		chromaArrayType = 0
	}

	var cropUnitX, cropUnitY uint32
	if chromaArrayType == 0 {
		cropUnitX = 1
		cropUnitY = 2 - frameMbsOnlyFlag
	} else {
		var subWidthC, subHeightC uint32 = 1, 1
		switch chromaFormatIDC {
		case 1: // 4:2:0
			subWidthC = 2
			subHeightC = 2
		case 2: // 4:2:2
			subWidthC = 2
			subHeightC = 1
		case 3: // 4:4:4
			subWidthC = 1
			subHeightC = 1
		}
		cropUnitX = subWidthC
		cropUnitY = subHeightC * (2 - frameMbsOnlyFlag)
	}

	codedW := (picWidthInMbsMinus1 + 1) * 16
	codedH := (2 - frameMbsOnlyFlag) * (picHeightInMapUnitsMinus1 + 1) * 16
	cropW := (cropLeft + cropRight) * cropUnitX
	cropH := (cropTop + cropBottom) * cropUnitY
	if cropW >= codedW || cropH >= codedH {
		return SPSInfo{}, false
	}

	return SPSInfo{
		Width:                codedW - cropW,
		Height:               codedH - cropH,
		ProfileIDC:           uint8(profileIDC),
		ConstraintSetFlags:   uint8(constraintFlags),
		LevelIDC:             uint8(levelIDC),
		ChromaFormatIDC:      uint8(chromaFormatIDC),
		BitDepthLumaMinus8:   uint8(bitDepthLumaMinus8),
		BitDepthChromaMinus8: uint8(bitDepthChromaMinus8),
	}, true
}

const hexDigitsLower = "0123456789abcdef"

// FormatCodecString writes "avc1.PPCCLL" (11 ASCII bytes) into dst and returns 11.
func FormatCodecString(info SPSInfo, dst []byte) int {
	if len(dst) < 11 {
		return 0
	}
	dst[0] = 'a'
	dst[1] = 'v'
	dst[2] = 'c'
	dst[3] = '1'
	dst[4] = '.'
	dst[5] = hexDigitsLower[info.ProfileIDC>>4]
	dst[6] = hexDigitsLower[info.ProfileIDC&0x0F]
	dst[7] = hexDigitsLower[info.ConstraintSetFlags>>4]
	dst[8] = hexDigitsLower[info.ConstraintSetFlags&0x0F]
	dst[9] = hexDigitsLower[info.LevelIDC>>4]
	dst[10] = hexDigitsLower[info.LevelIDC&0x0F]
	return 11
}

// BuildAVCC builds an ISO/IEC 14496-15 AVCDecoderConfigurationRecord from raw
// SPS and PPS NAL units into dst, returning the number of bytes written (0 on error).
func BuildAVCC(sps, pps []byte, info SPSInfo, dst []byte) int {
	if len(sps) < 4 || len(pps) < 1 || len(sps) > 0xFFFF || len(pps) > 0xFFFF {
		return 0
	}
	hasHighExt := info.ProfileIDC == 100 || info.ProfileIDC == 110 || info.ProfileIDC == 122 || info.ProfileIDC == 144
	needed := 6 + 2 + len(sps) + 1 + 2 + len(pps)
	if hasHighExt {
		needed += 4
	}
	if len(dst) < needed {
		return 0
	}

	off := 0
	dst[off] = 1 // configurationVersion
	off++
	dst[off] = sps[1] // AVCProfileIndication
	off++
	dst[off] = sps[2] // profile_compatibility
	off++
	dst[off] = sps[3] // AVCLevelIndication
	off++
	dst[off] = 0xFF // reserved (6 bits '1') | lengthSizeMinusOne (3 => 4-byte lengths)
	off++
	dst[off] = 0xE1 // reserved (3 bits '1') | numOfSequenceParameterSets (1)
	off++
	binary.BigEndian.PutUint16(dst[off:off+2], uint16(len(sps)))
	off += 2
	copy(dst[off:off+len(sps)], sps)
	off += len(sps)
	dst[off] = 1 // numOfPictureParameterSets
	off++
	binary.BigEndian.PutUint16(dst[off:off+2], uint16(len(pps)))
	off += 2
	copy(dst[off:off+len(pps)], pps)
	off += len(pps)

	if hasHighExt {
		dst[off] = 0xFC | (info.ChromaFormatIDC & 0x03)
		off++
		dst[off] = 0xF8 | (info.BitDepthLumaMinus8 & 0x07)
		off++
		dst[off] = 0xF8 | (info.BitDepthChromaMinus8 & 0x07)
		off++
		dst[off] = 0 // numOfSequenceParameterSetExt
		off++
	}
	return off
}
