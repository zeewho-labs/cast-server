package core

import (
	"encoding/binary"
	"math"
)

const (
	// TelemetrySize is the exact byte size of the TELEM_OUT struct (96B LE).
	TelemetrySize = 96

	// TelemetryFlags bit definitions (TELEM_OUT offset 68).
	TelemFlagSPS   uint32 = 1 << 0
	TelemFlagPPS   uint32 = 1 << 1
	TelemFlagIDR   uint32 = 1 << 2
	TelemFlagReady uint32 = 1 << 3

	// Rolling window duration (1.5 seconds) and power-of-2 ring capacity.
	metricsWindowUs = 1_500_000
	metricsRingCap  = 512
	metricsRingMask = metricsRingCap - 1

	// Stall threshold (> 1000 ms inter-frame arrival gap).
	stallThresholdMs = 1000

	// Sanity cap for clock-domain mismatch detection (24 hours in us).
	maxClockDeltaUs = 86_400_000_000
)

type rateSample struct {
	tsUs    uint64
	bytes   uint32
	isFrame bool
}

// metricsState holds fixed-size, zero-allocation streaming telemetry state.
type metricsState struct {
	ring      [metricsRingCap]rateSample
	ringHead  uint32 // next write slot (monotonic mod ringCap)
	ringCount uint32 // valid entries <= metricsRingCap
	lastTsUs  uint64 // latest timestamp inserted into ring

	// Inter-frame gap & RFC 3550 jitter state.
	hasPrevFrame bool
	prevFrameTs  uint64
	hasPrevDelta bool
	prevDeltaUs  int64
	jitterMs     float64

	// Stall & gap stats.
	stallCount uint32
	maxGapMs   uint32
	lastGapMs  uint32

	// EMA decode latency.
	hasDecodeSample bool
	decodeMs        float64

	// GOP tracking.
	curGopFrames  uint32
	lastGopFrames uint32

	// Cumulative counters.
	lastFrameBytes   uint32
	framesTotal      uint64
	bytesTotal       uint64
	idrCount         uint32
	spsCount         uint32
	ppsCount         uint32
	nonAnnexBCount   uint32
	droppedBeforeIDR uint32
	reconfigCount    uint32
}

func (m *metricsState) reset() {
	*m = metricsState{}
}

func (m *metricsState) pushSample(tsUs uint64, bytes uint32, isFrame bool) {
	slot := m.ringHead & metricsRingMask
	m.ring[slot] = rateSample{
		tsUs:    tsUs,
		bytes:   bytes,
		isFrame: isFrame,
	}
	m.ringHead++
	if m.ringCount < metricsRingCap {
		m.ringCount++
	}
	if tsUs >= m.lastTsUs || m.ringCount == 1 {
		m.lastTsUs = tsUs
	}
}

// recordFrame updates frame counters, GOP depth, inter-frame gap/stall tracking,
// RFC 3550 jitter, and rolling FPS/bitrate ring.
func (m *metricsState) recordFrame(tsUs uint64, rawBytes uint32, isIDR bool) {
	m.framesTotal++

	if m.hasPrevFrame && tsUs >= m.prevFrameTs {
		gapUs := tsUs - m.prevFrameTs
		gapMs := uint32(gapUs / 1000)
		m.lastGapMs = gapMs
		if gapMs > m.maxGapMs {
			m.maxGapMs = gapMs
		}
		if gapMs > stallThresholdMs {
			m.stallCount++
		}

		// RFC 3550 Section 6.4.1 interarrival jitter filter:
		// J = J + (|D| - J) / 16 where D is change in inter-frame spacing (ms).
		deltaUs := int64(gapUs)
		if m.hasPrevDelta {
			diffUs := deltaUs - m.prevDeltaUs
			if diffUs < 0 {
				diffUs = -diffUs
			}
			diffMs := float64(diffUs) / 1000.0
			m.jitterMs += (diffMs - m.jitterMs) / 16.0
		}
		m.prevDeltaUs = deltaUs
		m.hasPrevDelta = true
	}
	m.prevFrameTs = tsUs
	m.hasPrevFrame = true

	if isIDR {
		m.idrCount++
		if m.curGopFrames > 0 {
			m.lastGopFrames = m.curGopFrames
		}
		m.curGopFrames = 1
	} else if m.curGopFrames > 0 {
		m.curGopFrames++
	}

	m.pushSample(tsUs, rawBytes, true)
}

func (m *metricsState) recordDecodeUs(decodeUs uint32) {
	ms := float64(decodeUs) / 1000.0
	if !m.hasDecodeSample {
		m.decodeMs = ms
		m.hasDecodeSample = true
		return
	}
	m.decodeMs += (ms - m.decodeMs) * 0.2
}

func (m *metricsState) gopFrames() uint32 {
	if m.curGopFrames > m.lastGopFrames {
		return m.curGopFrames
	}
	return m.lastGopFrames
}

func (m *metricsState) rollingRates(nowUs uint64) (fps float32, bitrateMbps float32) {
	if m.ringCount == 0 {
		return 0, 0
	}

	windowEnd := m.lastTsUs
	if nowUs > 0 && nowUs >= m.lastTsUs && (nowUs-m.lastTsUs) <= maxClockDeltaUs {
		windowEnd = nowUs
	}

	var cutoff uint64
	if windowEnd > metricsWindowUs {
		cutoff = windowEnd - metricsWindowUs
	}

	var (
		frames     uint32
		totalBytes uint64
		hasFrame   bool
		oldestTs   uint64
		newestTs   uint64
	)

	startIdx := m.ringHead - m.ringCount
	for i := uint32(0); i < m.ringCount; i++ {
		s := m.ring[(startIdx+i)&metricsRingMask]
		if s.tsUs < cutoff || s.tsUs > windowEnd {
			continue
		}
		totalBytes += uint64(s.bytes)
		if s.isFrame {
			frames++
			if !hasFrame {
				oldestTs = s.tsUs
				newestTs = s.tsUs
				hasFrame = true
			} else {
				if s.tsUs < oldestTs {
					oldestTs = s.tsUs
				}
				if s.tsUs > newestTs {
					newestTs = s.tsUs
				}
			}
		}
	}

	if frames == 0 {
		return 0, 0
	}

	var spanUs uint64
	if frames == 1 {
		spanUs = windowEnd - oldestTs
		if spanUs < 1_000_000 {
			spanUs = 1_000_000
		}
	} else {
		dataSpan := newestTs - oldestTs
		avgDt := dataSpan / uint64(frames-1)
		effectiveSpan := dataSpan + avgDt
		spanUs = windowEnd - oldestTs
		if spanUs < effectiveSpan {
			spanUs = effectiveSpan
		}
		if spanUs == 0 {
			spanUs = 1_000_000
		}
	}

	spanSec := float64(spanUs) / 1e6
	fps = float32(float64(frames) / spanSec)
	bitrateMbps = float32((float64(totalBytes) * 8.0) / (spanSec * 1e6))
	return fps, bitrateMbps
}

// writeTelemetry serializes the 96-byte Little-Endian TELEM_OUT struct into dst.
func (m *metricsState) writeTelemetry(
	dst []byte,
	nowUs uint64,
	width, height uint32,
	flags uint32,
	profileIdc, levelIdc uint32,
) uint32 {
	if len(dst) < TelemetrySize {
		return 0
	}

	fps, bitrateMbps := m.rollingRates(nowUs)

	binary.LittleEndian.PutUint32(dst[0:4], width)
	binary.LittleEndian.PutUint32(dst[4:8], height)
	binary.LittleEndian.PutUint32(dst[8:12], math.Float32bits(fps))
	binary.LittleEndian.PutUint32(dst[12:16], math.Float32bits(bitrateMbps))
	binary.LittleEndian.PutUint32(dst[16:20], math.Float32bits(float32(m.jitterMs)))
	binary.LittleEndian.PutUint32(dst[20:24], math.Float32bits(float32(m.decodeMs)))
	binary.LittleEndian.PutUint32(dst[24:28], m.gopFrames())
	binary.LittleEndian.PutUint32(dst[28:32], m.lastFrameBytes)
	binary.LittleEndian.PutUint64(dst[32:40], m.framesTotal)
	binary.LittleEndian.PutUint64(dst[40:48], m.bytesTotal)
	binary.LittleEndian.PutUint32(dst[48:52], m.idrCount)
	binary.LittleEndian.PutUint32(dst[52:56], m.spsCount)
	binary.LittleEndian.PutUint32(dst[56:60], m.ppsCount)
	binary.LittleEndian.PutUint32(dst[60:64], m.nonAnnexBCount)
	binary.LittleEndian.PutUint32(dst[64:68], m.droppedBeforeIDR)
	binary.LittleEndian.PutUint32(dst[68:72], flags)
	binary.LittleEndian.PutUint32(dst[72:76], profileIdc)
	binary.LittleEndian.PutUint32(dst[76:80], levelIdc)
	binary.LittleEndian.PutUint32(dst[80:84], m.stallCount)
	binary.LittleEndian.PutUint32(dst[84:88], m.maxGapMs)
	binary.LittleEndian.PutUint32(dst[88:92], m.reconfigCount)
	binary.LittleEndian.PutUint32(dst[92:96], m.lastGapMs)
	return TelemetrySize
}
