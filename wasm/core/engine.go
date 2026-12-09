package core

import "encoding/binary"

// Fixed static linear memory buffer capacities (frozen ABI v1).
const (
	InBufCap       = 2 * 1024 * 1024 // 2 MiB Annex-B input buffer
	AvccOutCap     = 2 * 1024 * 1024 // 2 MiB AVCC output buffer
	AvccDescCap    = 4 * 1024        // 4 KiB avcC box buffer
	CodecStrCap    = 32              // 32 B ASCII codec string ("avc1.PPCCLL")
	TelemOutCap    = TelemetrySize   // 96 B Little-Endian telemetry snapshot
	TouchOutCap    = 32              // 32 B WS 0x10 touch frame buffer
	MaxSPSLen      = 1024            // max cached raw SPS NAL length
	MaxPPSLen      = 1024            // max cached raw PPS NAL length
	MaxStreamAUs   = 16384           // max AUs indexed by LoadStream
	MaxAvccLenMask = 0x00FFFFFF      // 24-bit avccLen field in packed return
)

// Packed uint32 return bit flags for IngestAnnexB / StepStream.
const (
	FlagKeyframe      uint32 = 1 << 24
	FlagConfigChanged uint32 = 1 << 25
	FlagHasConfig     uint32 = 1 << 26
	FlagError         uint32 = 1 << 27
)

// Engine owns all fixed static buffers and streaming state for the Wasm core.
// Its zero value is immediately usable (IDR gate starts closed/armed).
type Engine struct {
	// Exported fixed static linear memory regions.
	InBuf    [InBufCap]byte
	AvccOut  [AvccOutCap]byte
	AvccDesc [AvccDescCap]byte
	CodecStr [CodecStrCap]byte
	TelemOut [TelemOutCap]byte
	TouchOut [TouchOutCap]byte

	// Standalone multi-AU stream buffer & AU index table.
	streamBuf     [InBufCap]byte
	streamLen     uint32
	streamAUs     [MaxStreamAUs]auRange
	streamAUCount uint32

	// Cached raw SPS / PPS NALs for byte-diff reconfiguration detection.
	spsBuf      [MaxSPSLen]byte
	spsLen      int
	ppsBuf      [MaxPPSLen]byte
	ppsLen      int
	spsInfo     SPSInfo
	avccDescLen uint32
	codecStrLen uint32

	// Pipeline flags.
	hasSPS      bool
	hasPPS      bool
	hasIDR      bool
	hasConfig   bool
	idrGateOpen bool // false == gate armed (drop pre-IDR P-frames)

	metrics metricsState
}

// Reset clears SPS/PPS cache, IDR gate, telemetry ring/counters, and stream index.
func (e *Engine) Reset() {
	e.streamLen = 0
	e.streamAUCount = 0
	e.spsLen = 0
	e.ppsLen = 0
	e.spsInfo = SPSInfo{}
	e.avccDescLen = 0
	e.codecStrLen = 0
	e.hasSPS = false
	e.hasPPS = false
	e.hasIDR = false
	e.hasConfig = false
	e.idrGateOpen = false
	e.metrics.reset()
}

// ArmIDRGate arms the IDR gate without clearing cumulative telemetry counters,
// cached SPS/PPS, or avcC/codec descriptors.
func (e *Engine) ArmIDRGate() {
	e.idrGateOpen = false
}

// DescLen returns the active byte length of AvccDesc.
func (e *Engine) DescLen() uint32 {
	return e.avccDescLen
}

// CodecLen returns the active byte length of CodecStr.
func (e *Engine) CodecLen() uint32 {
	return e.codecStrLen
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// IngestInBuf ingests e.InBuf[:inLen] at timestamp tsUs.
func (e *Engine) IngestInBuf(inLen uint32, tsUs uint64) uint32 {
	if inLen == 0 || inLen > InBufCap {
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		return flags
	}
	return e.IngestAnnexB(e.InBuf[:inLen], tsUs)
}

// IngestAnnexB scans an Annex-B Access Unit with zero heap allocations, extracts
// and byte-diffs SPS/PPS, rebuilds avcC/codec on change, enforces the IDR gate,
// writes 4-byte BE length-prefixed AVCC VCL/SEI NALs into AvccOut, and updates
// all telemetry counters.
func (e *Engine) IngestAnnexB(data []byte, tsUs uint64) uint32 {
	if len(data) == 0 || len(data) > InBufCap {
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		return flags
	}

	if !hasAnnexBPrefix(data) {
		e.metrics.nonAnnexBCount++
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		return flags
	}

	scPos, nalPos := findStartCode(data, 0)
	if scPos < 0 || nalPos >= len(data) {
		e.metrics.nonAnnexBCount++
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		return flags
	}

	var (
		spsChanged   bool
		ppsChanged   bool
		hasVCL       bool
		hasIDR       bool
		avccPos      int
		overflow     bool
		validNALSeen bool
	)

	for nalPos < len(data) {
		nextSC, nextNal := findStartCode(data, nalPos)
		nalEnd := len(data)
		if nextSC >= 0 {
			nalEnd = nextSC
		}
		trimmedEnd := trimTrailingZeros(data, nalPos, nalEnd)
		if trimmedEnd > nalPos {
			validNALSeen = true
			nal := data[nalPos:trimmedEnd]
			nalType := nal[0] & 0x1F

			switch nalType {
			case NALSPS:
				e.metrics.spsCount++
				if len(nal) >= 4 && len(nal) <= MaxSPSLen {
					if !e.hasSPS || !bytesEqual(e.spsBuf[:e.spsLen], nal) {
						if info, ok := ParseSPS(nal); ok {
							copy(e.spsBuf[:len(nal)], nal)
							e.spsLen = len(nal)
							e.spsInfo = info
							e.hasSPS = true
							e.codecStrLen = uint32(FormatCodecString(info, e.CodecStr[:]))
							spsChanged = true
						}
					}
				}
			case NALPPS:
				e.metrics.ppsCount++
				if len(nal) >= 1 && len(nal) <= MaxPPSLen {
					if !e.hasPPS || !bytesEqual(e.ppsBuf[:e.ppsLen], nal) {
						copy(e.ppsBuf[:len(nal)], nal)
						e.ppsLen = len(nal)
						e.hasPPS = true
						ppsChanged = true
					}
				}
			case NALSliceIDR:
				hasIDR = true
				hasVCL = true
				if !overflow {
					if avccPos+4+len(nal) > AvccOutCap {
						overflow = true
					} else {
						binary.BigEndian.PutUint32(e.AvccOut[avccPos:avccPos+4], uint32(len(nal)))
						copy(e.AvccOut[avccPos+4:avccPos+4+len(nal)], nal)
						avccPos += 4 + len(nal)
					}
				}
			case NALSliceNonIDR, NALSliceDPA, NALSliceDPB, NALSliceDPC:
				hasVCL = true
				if !overflow {
					if avccPos+4+len(nal) > AvccOutCap {
						overflow = true
					} else {
						binary.BigEndian.PutUint32(e.AvccOut[avccPos:avccPos+4], uint32(len(nal)))
						copy(e.AvccOut[avccPos+4:avccPos+4+len(nal)], nal)
						avccPos += 4 + len(nal)
					}
				}
			case NALSEI:
				if !overflow {
					if avccPos+4+len(nal) > AvccOutCap {
						overflow = true
					} else {
						binary.BigEndian.PutUint32(e.AvccOut[avccPos:avccPos+4], uint32(len(nal)))
						copy(e.AvccOut[avccPos+4:avccPos+4+len(nal)], nal)
						avccPos += 4 + len(nal)
					}
				}
			case NALAUD, NALEndSeq, NALEndStream, NALFiller:
				// Intentionally stripped from AVCC sample payload.
			default:
				// Strip unknown non-VCL NALs from AVCC chunk payload.
			}
		}

		if nextSC < 0 {
			break
		}
		nalPos = nextNal
	}

	if !validNALSeen {
		e.metrics.nonAnnexBCount++
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		return flags
	}

	// Update parameter-set config & avcC on any SPS/PPS change.
	configChanged := false
	prevHasConfig := e.hasConfig
	if e.hasSPS && e.hasPPS && (spsChanged || ppsChanged || !e.hasConfig) {
		n := BuildAVCC(e.spsBuf[:e.spsLen], e.ppsBuf[:e.ppsLen], e.spsInfo, e.AvccDesc[:])
		if n > 0 {
			e.avccDescLen = uint32(n)
			e.hasConfig = true
			configChanged = true
			if prevHasConfig {
				e.metrics.reconfigCount++
			}
			// Arm IDR gate on config change so stale pre-IDR P-frames are dropped.
			e.idrGateOpen = false
		}
	}

	// Update cumulative byte counters and rolling/frame telemetry.
	rawBytes := uint32(len(data))
	e.metrics.bytesTotal += uint64(rawBytes)
	e.metrics.lastFrameBytes = rawBytes
	if hasVCL {
		e.metrics.recordFrame(tsUs, rawBytes, hasIDR)
	} else {
		e.metrics.pushSample(tsUs, rawBytes, false)
	}

	if overflow {
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		if configChanged {
			flags |= FlagConfigChanged
		}
		return flags
	}

	// Enforce IDR gate and non-VCL suppression.
	var emitLen uint32
	isKeyframe := false
	if hasVCL {
		if !e.hasConfig || (!e.idrGateOpen && !hasIDR) {
			e.metrics.droppedBeforeIDR++
			emitLen = 0
		} else {
			if hasIDR {
				e.idrGateOpen = true
				e.hasIDR = true
				isKeyframe = true
			}
			emitLen = uint32(avccPos) & MaxAvccLenMask
		}
	}

	res := emitLen
	if isKeyframe {
		res |= FlagKeyframe
	}
	if configChanged {
		res |= FlagConfigChanged
	}
	if e.hasConfig {
		res |= FlagHasConfig
	}
	return res
}

// LoadStream copies e.InBuf[:inLen] into the internal standalone stream buffer,
// splits it into Access Units, and returns the AU count.
func (e *Engine) LoadStream(inLen uint32) uint32 {
	if inLen == 0 || inLen > InBufCap {
		e.streamLen = 0
		e.streamAUCount = 0
		return 0
	}
	copy(e.streamBuf[:inLen], e.InBuf[:inLen])
	e.streamLen = inLen
	e.streamAUCount = uint32(splitAccessUnitsInto(e.streamBuf[:inLen], e.streamAUs[:]))
	return e.streamAUCount
}

// StepStream feeds AU (idx % count) from the loaded standalone stream through
// IngestAnnexB and returns the same packed uint32 result.
func (e *Engine) StepStream(idx uint32, tsUs uint64) uint32 {
	if e.streamAUCount == 0 {
		flags := FlagError
		if e.hasConfig {
			flags |= FlagHasConfig
		}
		return flags
	}
	au := e.streamAUs[idx%e.streamAUCount]
	return e.IngestAnnexB(e.streamBuf[au.start:au.end], tsUs)
}

// ReadTelemetry writes the 96-byte Little-Endian telemetry snapshot into
// e.TelemOut and returns 96.
func (e *Engine) ReadTelemetry(nowUs uint64) uint32 {
	var flags uint32
	if e.hasSPS {
		flags |= TelemFlagSPS
	}
	if e.hasPPS {
		flags |= TelemFlagPPS
	}
	if e.hasIDR {
		flags |= TelemFlagIDR
	}
	if e.hasConfig && e.hasIDR && e.idrGateOpen {
		flags |= TelemFlagReady
	}
	return e.metrics.writeTelemetry(
		e.TelemOut[:],
		nowUs,
		e.spsInfo.Width,
		e.spsInfo.Height,
		flags,
		uint32(e.spsInfo.ProfileIDC),
		uint32(e.spsInfo.LevelIDC),
	)
}

// RecordDecodeUs records one frame decode latency sample in microseconds.
func (e *Engine) RecordDecodeUs(decodeUs uint32) {
	e.metrics.recordDecodeUs(decodeUs)
}

// EncodeTouch encodes a 22-byte WS 0x10 ScreenEvent frame into e.TouchOut.
func (e *Engine) EncodeTouch(
	action uint32,
	nx, ny float32,
	slot, keyValue uint32,
	timestampMs uint64,
) uint32 {
	return EncodeTouchFrame(e.TouchOut[:], action, nx, ny, slot, keyValue, timestampMs)
}
