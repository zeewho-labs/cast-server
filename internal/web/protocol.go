// Package web implements the lean headless HTTP + binary WebSocket bridge
// between internal/engine and the browser Wasm/WebCodecs frontend.
package web

import (
	"encoding/binary"
	"errors"
	"fmt"

	"zeeho-cast-server/internal/protocol"
)

// Frozen binary wire protocol constants (Little-Endian, magic 0x5A).
const (
	WireMagic byte = 0x5A // 'Z'

	MsgVideoAU byte = 0x01 // Server -> Browser: 16B header + Annex-B H.264 AU payload
	MsgMetrics byte = 0x02 // Server -> Browser: 48B fixed compact server metrics
	MsgTouch   byte = 0x10 // Browser -> Server: 4B header + 10|18B ScreenEvent (22B typical)
	MsgPing    byte = 0x11 // Browser -> Server: 12B fixed ping
	MsgPong    byte = 0x12 // Server -> Browser: 12B fixed pong echo

	// Video AU flags (byte 2 of MsgVideoAU).
	FlagIDR         byte = 1 << 0 // 0x01: IDR keyframe
	FlagStreamReset byte = 1 << 1 // 0x02: first frame of a new sessionEpoch
	FlagLoopback    byte = 1 << 2 // 0x04: loopback mode

	// Compact Metrics status enum (byte 2 of MsgMetrics).
	StatusIdle       byte = 0
	StatusListening  byte = 1
	StatusConnecting byte = 2
	StatusStreaming  byte = 3
	StatusError      byte = 4

	// Compact Metrics flags (byte 3 of MsgMetrics).
	MetricFlagRunning      byte = 1 << 0 // b0: running
	MetricFlagRecording    byte = 1 << 1 // b1: recording
	MetricFlagProbeShifted byte = 1 << 2 // b2: probeShifted
	MetricFlagLoopback     byte = 1 << 3 // b3: loopback
	MetricFlagMDNSActive   byte = 1 << 4 // b4: mdnsActive

	VideoHeaderSize = 16
	MetricsMsgSize  = 48
	PingPongMsgSize = 12
	TouchHeaderSize = 4
)

var (
	ErrBadMagic   = errors.New("web: invalid binary magic")
	ErrBadMsgType = errors.New("web: unexpected binary message type")
	ErrBadLength  = errors.New("web: invalid binary message length")
	ErrBadEvent   = errors.New("web: invalid screen event")
)

// VideoAUHeader is the decoded 16-byte header of a MsgVideoAU (0x01) frame.
type VideoAUHeader struct {
	Flags byte
	Seq   uint32
	TsUs  int64
}

// EncodeVideoAU packs an Annex-B H.264 Access Unit into a single immutable
// binary WebSocket message (16B LE header + payload).
func EncodeVideoAU(flags byte, seq uint32, tsUs int64, payload []byte) []byte {
	out := make([]byte, VideoHeaderSize+len(payload))
	out[0] = WireMagic
	out[1] = MsgVideoAU
	out[2] = flags
	out[3] = 0
	binary.LittleEndian.PutUint32(out[4:8], seq)
	binary.LittleEndian.PutUint64(out[8:16], uint64(tsUs))
	copy(out[16:], payload)
	return out
}

// DecodeVideoAU parses a MsgVideoAU (0x01) binary message.
func DecodeVideoAU(b []byte) (VideoAUHeader, []byte, error) {
	if len(b) < VideoHeaderSize {
		return VideoAUHeader{}, nil, fmt.Errorf("%w: got %d, want >= %d", ErrBadLength, len(b), VideoHeaderSize)
	}
	if b[0] != WireMagic {
		return VideoAUHeader{}, nil, fmt.Errorf("%w: 0x%02x", ErrBadMagic, b[0])
	}
	if b[1] != MsgVideoAU {
		return VideoAUHeader{}, nil, fmt.Errorf("%w: 0x%02x", ErrBadMsgType, b[1])
	}
	hdr := VideoAUHeader{
		Flags: b[2],
		Seq:   binary.LittleEndian.Uint32(b[4:8]),
		TsUs:  int64(binary.LittleEndian.Uint64(b[8:16])),
	}
	return hdr, b[16:], nil
}

// CompactMetrics is the 48-byte fixed binary metrics payload (MsgMetrics 0x02).
type CompactMetrics struct {
	Status        byte
	Flags         byte
	CaptureW      uint16
	CaptureH      uint16
	ProbePort     uint16
	FPSx10        uint32
	BitrateKbps   uint32
	FirstFrameMs  uint32
	FramesTotal   uint64
	BytesTotal    uint64
	RecordedBytes uint64
}

// EncodeMetrics serializes CompactMetrics into a 48-byte Little-Endian binary frame.
func EncodeMetrics(m CompactMetrics) []byte {
	out := make([]byte, MetricsMsgSize)
	out[0] = WireMagic
	out[1] = MsgMetrics
	out[2] = m.Status
	out[3] = m.Flags
	binary.LittleEndian.PutUint16(out[4:6], m.CaptureW)
	binary.LittleEndian.PutUint16(out[6:8], m.CaptureH)
	binary.LittleEndian.PutUint16(out[8:10], m.ProbePort)
	binary.LittleEndian.PutUint16(out[10:12], 0)
	binary.LittleEndian.PutUint32(out[12:16], m.FPSx10)
	binary.LittleEndian.PutUint32(out[16:20], m.BitrateKbps)
	binary.LittleEndian.PutUint32(out[20:24], m.FirstFrameMs)
	binary.LittleEndian.PutUint64(out[24:32], m.FramesTotal)
	binary.LittleEndian.PutUint64(out[32:40], m.BytesTotal)
	binary.LittleEndian.PutUint64(out[40:48], m.RecordedBytes)
	return out
}

// DecodeMetrics parses a 48-byte MsgMetrics (0x02) binary frame.
func DecodeMetrics(b []byte) (CompactMetrics, error) {
	if len(b) != MetricsMsgSize {
		return CompactMetrics{}, fmt.Errorf("%w: got %d, want %d", ErrBadLength, len(b), MetricsMsgSize)
	}
	if b[0] != WireMagic {
		return CompactMetrics{}, fmt.Errorf("%w: 0x%02x", ErrBadMagic, b[0])
	}
	if b[1] != MsgMetrics {
		return CompactMetrics{}, fmt.Errorf("%w: 0x%02x", ErrBadMsgType, b[1])
	}
	return CompactMetrics{
		Status:        b[2],
		Flags:         b[3],
		CaptureW:      binary.LittleEndian.Uint16(b[4:6]),
		CaptureH:      binary.LittleEndian.Uint16(b[6:8]),
		ProbePort:     binary.LittleEndian.Uint16(b[8:10]),
		FPSx10:        binary.LittleEndian.Uint32(b[12:16]),
		BitrateKbps:   binary.LittleEndian.Uint32(b[16:20]),
		FirstFrameMs:  binary.LittleEndian.Uint32(b[20:24]),
		FramesTotal:   binary.LittleEndian.Uint64(b[24:32]),
		BytesTotal:    binary.LittleEndian.Uint64(b[32:40]),
		RecordedBytes: binary.LittleEndian.Uint64(b[40:48]),
	}, nil
}

// EncodePingPong encodes a 12-byte MsgPing (0x11) or MsgPong (0x12) frame.
func EncodePingPong(msgType byte, seq uint16, clientTsUs uint64) []byte {
	out := make([]byte, PingPongMsgSize)
	out[0] = WireMagic
	out[1] = msgType
	binary.LittleEndian.PutUint16(out[2:4], seq)
	binary.LittleEndian.PutUint64(out[4:12], clientTsUs)
	return out
}

// DecodePingPong parses a 12-byte MsgPing (0x11) or MsgPong (0x12) frame.
func DecodePingPong(b []byte, expectedType byte) (seq uint16, clientTsUs uint64, err error) {
	if len(b) != PingPongMsgSize {
		return 0, 0, fmt.Errorf("%w: got %d, want %d", ErrBadLength, len(b), PingPongMsgSize)
	}
	if b[0] != WireMagic {
		return 0, 0, fmt.Errorf("%w: 0x%02x", ErrBadMagic, b[0])
	}
	if b[1] != expectedType {
		return 0, 0, fmt.Errorf("%w: 0x%02x", ErrBadMsgType, b[1])
	}
	return binary.LittleEndian.Uint16(b[2:4]), binary.LittleEndian.Uint64(b[4:12]), nil
}

// EncodeTouchFrame encodes a protocol.ScreenEvent into a MsgTouch (0x10) binary frame.
func EncodeTouchFrame(ev protocol.ScreenEvent) []byte {
	raw := ev.Encode()
	out := make([]byte, TouchHeaderSize+len(raw))
	out[0] = WireMagic
	out[1] = MsgTouch
	out[2] = 0
	out[3] = byte(len(raw))
	copy(out[4:], raw)
	return out
}

// DecodeTouchFrame validates and decodes a Browser -> Server MsgTouch (0x10) frame.
func DecodeTouchFrame(b []byte) (protocol.ScreenEvent, error) {
	if len(b) < TouchHeaderSize {
		return protocol.ScreenEvent{}, fmt.Errorf("%w: got %d, want >= %d", ErrBadLength, len(b), TouchHeaderSize)
	}
	if b[0] != WireMagic {
		return protocol.ScreenEvent{}, fmt.Errorf("%w: 0x%02x", ErrBadMagic, b[0])
	}
	if b[1] != MsgTouch {
		return protocol.ScreenEvent{}, fmt.Errorf("%w: 0x%02x", ErrBadMsgType, b[1])
	}
	payloadLen := int(b[3])
	if payloadLen != 10 && payloadLen != 18 {
		return protocol.ScreenEvent{}, fmt.Errorf("%w: screenEvent len %d (want 10 or 18)", ErrBadLength, payloadLen)
	}
	if len(b) < TouchHeaderSize+payloadLen {
		return protocol.ScreenEvent{}, fmt.Errorf("%w: got %d, want >= %d", ErrBadLength, len(b), TouchHeaderSize+payloadLen)
	}
	ev, err := protocol.DecodeScreenEvent(b[TouchHeaderSize : TouchHeaderSize+payloadLen])
	if err != nil {
		return protocol.ScreenEvent{}, err
	}
	switch ev.EventType {
	case protocol.TouchUp, protocol.TouchDown, protocol.TouchMove, protocol.TouchKey:
	default:
		return protocol.ScreenEvent{}, fmt.Errorf("%w: unknown eventType %d", ErrBadEvent, ev.EventType)
	}
	if ev.X > 10000 || ev.Y > 10000 {
		return protocol.ScreenEvent{}, fmt.Errorf("%w: coordinate out of range (%d, %d)", ErrBadEvent, ev.X, ev.Y)
	}
	return ev, nil
}

// StatusString maps the compact status enum to its canonical JSON string.
func StatusString(code byte) string {
	switch code {
	case StatusListening:
		return "listening"
	case StatusConnecting:
		return "connecting"
	case StatusStreaming:
		return "streaming"
	case StatusError:
		return "error"
	default:
		return "idle"
	}
}

// EndpointInfo describes a discoverable local network endpoint.
type EndpointInfo struct {
	Iface  string `json:"iface"`
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	Tunnel bool   `json:"tunnel"`
}

// NetIfaceInfo describes an active local IPv4 network interface selectable in the UI.
type NetIfaceInfo struct {
	Name   string `json:"name"`
	IP     string `json:"ip"`
	CIDR   string `json:"cidr"`
	MAC    string `json:"mac"`
	Tunnel bool   `json:"tunnel"`
}

// ConfigSummary is the compact config block embedded inside JSON state messages.
type ConfigSummary struct {
	Mode         string `json:"mode"`
	ProbePort    int    `json:"probePort"`
	PhoneHost    string `json:"phoneHost"`
	DialBind     string `json:"dialBind"`
	MaxStreamMB  int    `json:"maxStreamMb"`
	RecordStream bool   `json:"recordStream"`
}

// StateMessage is the Server -> Browser JSON state snapshot (TextMessage).
type StateMessage struct {
	Type            string         `json:"type"`
	Status          string         `json:"status"`
	Running         bool           `json:"running"`
	Mode            string         `json:"mode"`
	Recording       bool           `json:"recording"`
	RecordedBytes   uint64         `json:"recordedBytes"`
	ServiceName     string         `json:"serviceName"`
	ServiceType     string         `json:"serviceType"`
	MDNSActive      bool           `json:"mdnsActive"`
	Endpoint        string         `json:"endpoint"`
	Endpoints       []EndpointInfo `json:"endpoints"`
	DialBind        string         `json:"dialBind"`
	Interfaces      []NetIfaceInfo `json:"interfaces"`
	ProbePort       int            `json:"probePort"`
	ProbeShifted    bool           `json:"probeShifted"`
	PhoneAddr       string         `json:"phoneAddr"`
	PhoneSource     string         `json:"phoneSource"`
	CaptureW        int            `json:"captureW"`
	CaptureH        int            `json:"captureH"`
	WifiSSID        string         `json:"wifiSsid"`
	WifiSSIDSource  string         `json:"wifiSsidSource"`
	WifiPasswordSet bool           `json:"wifiPasswordSet"`
	QRMAC           string         `json:"qrMac"`
	QRPayload       string         `json:"qrPayload"`
	Config          ConfigSummary  `json:"config"`
	Error           string         `json:"error"`
}

// ErrorMessage is the Server -> Browser single-line JSON error message (TextMessage).
type ErrorMessage struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ControlCommand is the Browser -> Server JSON control message (TextMessage).
type ControlCommand struct {
	Cmd          string  `json:"cmd"`
	Mode         string  `json:"mode,omitempty"`
	PhoneHost    *string `json:"phoneHost,omitempty"`
	DialBind     *string `json:"dialBind,omitempty"`
	Enabled      *bool   `json:"enabled,omitempty"`
	ProbePort    *int    `json:"probePort,omitempty"`
	MaxStreamMB  *int    `json:"maxStreamMb,omitempty"`
	RecordStream *bool   `json:"recordStream,omitempty"`
	KeyValue     *int    `json:"keyValue,omitempty"`
	WifiSSID     *string `json:"wifiSsid,omitempty"`
	WifiPassword *string `json:"wifiPassword,omitempty"`
}

// MetricsResponse is the JSON body returned by GET /api/metrics.
// Security hygiene: never exposes raw wifiPassword or qrPayload.
type MetricsResponse struct {
	Status         string         `json:"status"`
	Phase          string         `json:"phase"`
	Mode           string         `json:"mode"`
	Running        bool           `json:"running"`
	MDNSActive     bool           `json:"mdnsActive"`
	ServiceName    string         `json:"serviceName"`
	ServiceType    string         `json:"serviceType"`
	Endpoint       string         `json:"endpoint"`
	Endpoints      []EndpointInfo `json:"endpoints"`
	DialBind       string         `json:"dialBind"`
	Interfaces     []NetIfaceInfo `json:"interfaces"`
	ProbePort      int            `json:"probePort"`
	ProbeShifted   bool           `json:"probeShifted"`
	PhoneAddr      string         `json:"phoneAddr"`
	PhoneSource    string         `json:"phoneSource"`
	CaptureW       int            `json:"captureW"`
	CaptureH       int            `json:"captureH"`
	WifiSSID       string         `json:"wifiSsid"`
	WifiSSIDSource string         `json:"wifiSsidSource"`
	QRReady        bool           `json:"qrReady"`
	Frames         uint64         `json:"frames"`
	Bytes          uint64         `json:"bytes"`
	IDRCount       uint64         `json:"idrCount"`
	SPSCount       uint64         `json:"spsCount"`
	PPSCount       uint64         `json:"ppsCount"`
	FPS            float64        `json:"fps"`
	BitrateKbps    float64        `json:"bitrateKbps"`
	FirstFrameMs   int64          `json:"firstFrameMs"`
	EmptyResponses uint64         `json:"emptyResponses"`
	Timeouts       uint64         `json:"timeouts"`
	Pulls          uint64         `json:"pulls"`
	WSClients      int            `json:"wsClients"`
	SessionEpoch   uint64         `json:"sessionEpoch"`
	LastError      string         `json:"lastError"`
	Recording      bool           `json:"recording"`
	RecordedBytes  uint64         `json:"recordedBytes"`
}

// HealthResponse is the JSON body returned by GET /api/health.
type HealthResponse struct {
	OK          bool   `json:"ok"`
	Status      string `json:"status"`
	Running     bool   `json:"running"`
	Mode        string `json:"mode"`
	ServiceName string `json:"serviceName"`
	ServiceType string `json:"serviceType"`
	MDNSActive  bool   `json:"mdnsActive"`
	Endpoint    string `json:"endpoint"`
	ProbePort   int    `json:"probePort"`
	WSClients   int    `json:"wsClients"`
}
