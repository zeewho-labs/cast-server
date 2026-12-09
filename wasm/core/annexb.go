// Package core implements zero-allocation H.264 Annex-B -> AVCC conversion,
// SPS/PPS Exp-Golomb parsing, streaming telemetry, and EasyConn touch encoding
// for both native Go tests and the GOOS=wasip1 GOARCH=wasm core module.
package core

// H.264 NAL unit types (ITU-T H.264 Table 7-1).
const (
	NALSliceNonIDR uint8 = 1
	NALSliceDPA    uint8 = 2
	NALSliceDPB    uint8 = 3
	NALSliceDPC    uint8 = 4
	NALSliceIDR    uint8 = 5
	NALSEI         uint8 = 6
	NALSPS         uint8 = 7
	NALPPS         uint8 = 8
	NALAUD         uint8 = 9
	NALEndSeq      uint8 = 10
	NALEndStream   uint8 = 11
	NALFiller      uint8 = 12
)

// auRange marks a byte range [start, end) of one Access Unit in a stream buffer.
type auRange struct {
	start uint32
	end   uint32
}

// hasAnnexBPrefix reports whether data begins with zero or more leading_zero_8bits
// followed by a 3-byte (00 00 01) or 4-byte (00 00 00 01) Annex-B start code.
func hasAnnexBPrefix(data []byte) bool {
	i := 0
	n := len(data)
	for i < n && data[i] == 0 {
		i++
	}
	return i >= 2 && i < n && data[i] == 1
}

// findStartCode locates the next Annex-B start code (00 00 01 or 00 00 00 01)
// at or after pos. It returns (scStart, nalStart) where scStart is the start of
// the start code (3B or 4B) and nalStart is the first byte after the 0x01 byte.
// If no start code exists, it returns (-1, -1).
//
// Uses a 3-byte Boyer-Moore-style skip over non-{0,1} bytes for high throughput.
func findStartCode(data []byte, pos int) (scStart, nalStart int) {
	n := len(data)
	i := pos
	for i+2 < n {
		b2 := data[i+2]
		if b2 > 1 {
			i += 3
			continue
		}
		if b2 == 1 {
			if data[i] == 0 && data[i+1] == 0 {
				sc := i
				if sc > pos && data[sc-1] == 0 {
					sc--
				}
				return sc, i + 3
			}
			i += 3
			continue
		}
		// b2 == 0
		if data[i+1] == 0 {
			i++
		} else {
			i += 2
		}
	}
	return -1, -1
}

// trimTrailingZeros trims Annex-B trailing_zero_8bits / zero_byte padding from
// the end of a NAL unit slice range [start, end).
func trimTrailingZeros(data []byte, start, end int) int {
	for end > start && data[end-1] == 0 {
		end--
	}
	return end
}

// splitAccessUnitsInto scans a multi-AU Annex-B byte stream and populates dst
// with [start, end) Access Unit ranges without allocating.
//
// Splitting follows the single-slice-per-frame Access Unit rule:
// a new AU starts when a VCL NAL (type 1..5) is encountered after a previous
// VCL NAL; parameter sets/SEI/AUD preceding that VCL belong to the new AU.
func splitAccessUnitsInto(data []byte, dst []auRange) int {
	if len(data) == 0 || len(dst) == 0 || !hasAnnexBPrefix(data) {
		return 0
	}

	scPos, nalPos := findStartCode(data, 0)
	if scPos < 0 {
		return 0
	}

	count := 0
	unitStart := 0
	seenVCL := false
	pendingBoundary := -1

	for nalPos < len(data) {
		nextSC, nextNal := findStartCode(data, nalPos)
		nalEnd := len(data)
		if nextSC >= 0 {
			nalEnd = nextSC
		}
		trimmedEnd := trimTrailingZeros(data, nalPos, nalEnd)
		if trimmedEnd > nalPos {
			nalType := data[nalPos] & 0x1F
			isVCL := nalType >= NALSliceNonIDR && nalType <= NALSliceIDR
			if !isVCL {
				if seenVCL && pendingBoundary < 0 {
					pendingBoundary = scPos
				}
			} else {
				if seenVCL {
					boundary := scPos
					if pendingBoundary >= 0 {
						boundary = pendingBoundary
					}
					if count < len(dst) && boundary > unitStart {
						dst[count] = auRange{
							start: uint32(unitStart),
							end:   uint32(boundary),
						}
						count++
						if count == len(dst) {
							return count
						}
					}
					unitStart = boundary
				}
				seenVCL = true
				pendingBoundary = -1
			}
		}

		if nextSC < 0 {
			break
		}
		scPos = nextSC
		nalPos = nextNal
	}

	if unitStart < len(data) && count < len(dst) {
		dst[count] = auRange{
			start: uint32(unitStart),
			end:   uint32(len(data)),
		}
		count++
	}
	return count
}
