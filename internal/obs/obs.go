// Package obs 提供角色实现向 UI 上报日志、时序步骤与统计的统一出口。
// 这里不依赖 Wails，便于协议/角色层被 CLI 与单测复用。
package obs

import (
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Level 是日志级别。
type Level string

const (
	Debug Level = "debug"
	Info  Level = "info"
	Warn  Level = "warn"
	Error Level = "error"
)

// Direction 标记帧方向，便于前端着色。
type Direction string

const (
	DirNone Direction = ""
	DirTx   Direction = "tx"
	DirRx   Direction = "rx"
)

// 日志 Tag，与前端过滤器一一对应。
const (
	TagSys   = "SYS"
	TagMDNS  = "MDNS"
	TagProbe = "PROBE"
	TagPXC   = "PXC"
	TagCtrl  = "CTRL"
	TagData  = "DATA"
	TagMedia = "MEDIA"
	TagPhone = "PHONE"
	TagTouch = "TOUCH"
)

// Record 是一条日志。
type Record struct {
	Seq   uint64    `json:"seq"`
	At    int64     `json:"at"` // Unix 毫秒
	Level Level     `json:"level"`
	Role  string    `json:"role"` // hu | phone
	Tag   string    `json:"tag"`
	Dir   Direction `json:"dir"`
	Msg   string    `json:"msg"`
	Hex   string    `json:"hex"`
}

// StepStatus 是时序步骤状态。
type StepStatus string

const (
	StepPending StepStatus = "pending"
	StepActive  StepStatus = "active"
	StepOK      StepStatus = "ok"
	StepFail    StepStatus = "fail"
	StepSkipped StepStatus = "skipped"
)

// Step 是协议时序可视化里的一格。
type Step struct {
	Key        string     `json:"key"`
	Label      string     `json:"label"`
	Status     StepStatus `json:"status"`
	StartedAt  int64      `json:"startedAt"`
	DurationMs int64      `json:"durationMs"`
	Detail     string     `json:"detail"`
}

// HexPreviewLimit 是十六进制预览的最大字节数，避免把整帧码流灌进日志。
const HexPreviewLimit = 48

// Reporter 把角色层的事件转发给宿主（Wails App 或 CLI）。所有方法都是 nil 安全的。
type Reporter struct {
	Role string

	OnLog   func(Record)
	OnSteps func(role string, steps []Step)
	OnPhase func(role string, phase string, detail string)

	seq      *uint64
	minLevel Level
}

var globalSeq uint64

// New 创建一个 Reporter。
func New(role string) *Reporter {
	return &Reporter{Role: role, seq: &globalSeq, minLevel: Debug}
}

// WithRole 派生一个同宿主但角色不同的 Reporter，用于 loopback 下区分双方日志。
func (r *Reporter) WithRole(role string) *Reporter {
	if r == nil {
		return nil
	}
	clone := *r
	clone.Role = role
	return &clone
}

// SetMinLevel 设置最低上报级别。
func (r *Reporter) SetMinLevel(level Level) {
	if r != nil {
		r.minLevel = level
	}
}

var levelRank = map[Level]int{Debug: 0, Info: 1, Warn: 2, Error: 3}

func (r *Reporter) enabled(level Level) bool {
	if r == nil || r.OnLog == nil {
		return false
	}
	return levelRank[level] >= levelRank[r.minLevel]
}

// Logf 上报一条格式化日志。
func (r *Reporter) Logf(level Level, tag, format string, args ...any) {
	r.emit(level, tag, DirNone, fmt.Sprintf(format, args...), nil)
}

// Framef 上报一条带方向与十六进制预览的帧日志。
func (r *Reporter) Framef(level Level, tag string, dir Direction, raw []byte, format string, args ...any) {
	r.emit(level, tag, dir, fmt.Sprintf(format, args...), raw)
}

func (r *Reporter) emit(level Level, tag string, dir Direction, msg string, raw []byte) {
	if !r.enabled(level) {
		return
	}
	record := Record{
		Seq:   atomic.AddUint64(r.seq, 1),
		At:    time.Now().UnixMilli(),
		Level: level,
		Role:  r.Role,
		Tag:   tag,
		Dir:   dir,
		Msg:   msg,
	}
	if len(raw) > 0 {
		record.Hex = HexPreview(raw)
	}
	r.OnLog(record)
}

// HexPreview 生成分组的十六进制预览，超长时带截断标记。
func HexPreview(raw []byte) string {
	limit := min(len(raw), HexPreviewLimit)
	var b strings.Builder
	for i := 0; i < limit; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteString(hex.EncodeToString(raw[i : i+1]))
	}
	if len(raw) > limit {
		fmt.Fprintf(&b, " …(+%dB)", len(raw)-limit)
	}
	return b.String()
}

// Phase 上报角色的粗粒度阶段。
func (r *Reporter) Phase(phase, detail string) {
	if r == nil || r.OnPhase == nil {
		return
	}
	r.OnPhase(r.Role, phase, detail)
}

// Timeline 维护一组有序步骤并把变化推给宿主。
type Timeline struct {
	reporter *Reporter
	mu       sync.Mutex
	order    []string
	steps    map[string]*Step
	starts   map[string]time.Time
}

// NewTimeline 按给定顺序创建全 pending 的时序表。labels 是 key→中文标题的有序列表。
func NewTimeline(reporter *Reporter, labels [][2]string) *Timeline {
	t := &Timeline{
		reporter: reporter,
		steps:    make(map[string]*Step, len(labels)),
		starts:   make(map[string]time.Time, len(labels)),
	}
	for _, kv := range labels {
		t.order = append(t.order, kv[0])
		t.steps[kv[0]] = &Step{Key: kv[0], Label: kv[1], Status: StepPending}
	}
	return t
}

// Begin 把步骤置为进行中并开始计时。
func (t *Timeline) Begin(key string) {
	t.update(key, func(s *Step) {
		s.Status = StepActive
		s.StartedAt = time.Now().UnixMilli()
		s.DurationMs = 0
		t.starts[key] = time.Now()
	})
}

// Done 把步骤置为完成并记录耗时。
func (t *Timeline) Done(key, detail string) {
	t.finish(key, StepOK, detail)
}

// Fail 把步骤置为失败。
func (t *Timeline) Fail(key, detail string) {
	t.finish(key, StepFail, detail)
}

// Skip 把步骤标记为按配置跳过。
func (t *Timeline) Skip(key, detail string) {
	t.update(key, func(s *Step) {
		s.Status = StepSkipped
		s.Detail = detail
	})
}

// Detail 只更新步骤备注，不改状态。
func (t *Timeline) Detail(key, detail string) {
	t.update(key, func(s *Step) { s.Detail = detail })
}

func (t *Timeline) finish(key string, status StepStatus, detail string) {
	t.update(key, func(s *Step) {
		s.Status = status
		s.Detail = detail
		if start, ok := t.starts[key]; ok {
			s.DurationMs = time.Since(start).Milliseconds()
		}
	})
}

func (t *Timeline) update(key string, mutate func(*Step)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	step, ok := t.steps[key]
	if ok {
		mutate(step)
	}
	snapshot := t.snapshotLocked()
	t.mu.Unlock()
	if !ok {
		return
	}
	if t.reporter != nil && t.reporter.OnSteps != nil {
		t.reporter.OnSteps(t.reporter.Role, snapshot)
	}
}

// Snapshot 返回当前所有步骤的副本。
func (t *Timeline) Snapshot() []Step {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshotLocked()
}

func (t *Timeline) snapshotLocked() []Step {
	out := make([]Step, 0, len(t.order))
	for _, key := range t.order {
		out = append(out, *t.steps[key])
	}
	return out
}

// FailPending 把所有还没跑到的步骤标成失败，用于会话异常收尾。
func (t *Timeline) FailPending(detail string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	for _, key := range t.order {
		step := t.steps[key]
		if step.Status == StepPending || step.Status == StepActive {
			step.Status = StepFail
			if step.Detail == "" {
				step.Detail = detail
			}
			if start, ok := t.starts[key]; ok && step.Status == StepActive {
				step.DurationMs = time.Since(start).Milliseconds()
			}
		}
	}
	snapshot := t.snapshotLocked()
	t.mu.Unlock()
	if t.reporter != nil && t.reporter.OnSteps != nil {
		t.reporter.OnSteps(t.reporter.Role, snapshot)
	}
}
