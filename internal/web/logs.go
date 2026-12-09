package web

import (
	"sync"

	"zeeho-cast-server/internal/obs"
)

const logRingCap = 200

// LogEntry is a single structured bridge log line streamed to browser clients.
type LogEntry struct {
	Seq   uint64 `json:"seq"`
	Ts    int64  `json:"ts"`
	Level string `json:"level"`
	Role  string `json:"role"`
	Tag   string `json:"tag"`
	Msg   string `json:"msg"`
}

// LogsMessage is the Server -> Browser JSON batch for bridge logs (TextMessage).
type LogsMessage struct {
	Type    string     `json:"type"`
	Entries []LogEntry `json:"entries"`
	Append  bool       `json:"append"`
}

// LogBuffer is a bounded, mutex-isolated ring buffer + pending batch queue for
// browser log streaming. It uses its own mutex so logging never contends with
// the binary video fan-out hub.
type LogBuffer struct {
	mu      sync.Mutex
	ring    []LogEntry
	pending []LogEntry
	cap     int
}

// NewLogBuffer creates a LogBuffer with capacity cap (defaults to 200).
func NewLogBuffer(cap int) *LogBuffer {
	if cap <= 0 {
		cap = logRingCap
	}
	return &LogBuffer{
		ring:    make([]LogEntry, 0, cap),
		pending: make([]LogEntry, 0, 32),
		cap:     cap,
	}
}

// Push records an obs.Record into both the backlog ring and the pending live batch.
func (b *LogBuffer) Push(rec obs.Record) {
	entry := LogEntry{
		Seq:   rec.Seq,
		Ts:    rec.At,
		Level: string(rec.Level),
		Role:  rec.Role,
		Tag:   rec.Tag,
		Msg:   oneLine(rec.Msg),
	}

	b.mu.Lock()
	if len(b.ring) >= b.cap {
		copy(b.ring, b.ring[1:])
		b.ring[len(b.ring)-1] = entry
	} else {
		b.ring = append(b.ring, entry)
	}
	if len(b.pending) >= b.cap {
		copy(b.pending, b.pending[1:])
		b.pending[len(b.pending)-1] = entry
	} else {
		b.pending = append(b.pending, entry)
	}
	b.mu.Unlock()
}

// Snapshot returns a copy of all retained ring entries (oldest first, never nil).
func (b *LogBuffer) Snapshot() []LogEntry {
	b.mu.Lock()
	out := make([]LogEntry, len(b.ring))
	copy(out, b.ring)
	b.mu.Unlock()
	return out
}

// DrainPending returns all entries pushed since the previous drain and clears
// the pending queue. Returns nil when no new entries exist.
func (b *LogBuffer) DrainPending() []LogEntry {
	b.mu.Lock()
	if len(b.pending) == 0 {
		b.mu.Unlock()
		return nil
	}
	out := b.pending
	b.pending = make([]LogEntry, 0, 32)
	b.mu.Unlock()
	return out
}

// Clear empties both the backlog ring and any unsent pending entries.
func (b *LogBuffer) Clear() {
	b.mu.Lock()
	b.ring = b.ring[:0]
	b.pending = b.pending[:0]
	b.mu.Unlock()
}
