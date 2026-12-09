package media

import (
	"sort"
	"sync"
	"time"
)

// NALCount 是一个 NAL 类型的计数，便于以数组形式发给前端（避免 JSON map 键为字符串）。
type NALCount struct {
	Type  int    `json:"type"`
	Name  string `json:"name"`
	Count uint64 `json:"count"`
}

// Stats 是发给 UI 的码流统计快照。
type Stats struct {
	Frames         uint64     `json:"frames"`
	Bytes          uint64     `json:"bytes"`
	IDRCount       uint64     `json:"idrCount"`
	SPSCount       uint64     `json:"spsCount"`
	PPSCount       uint64     `json:"ppsCount"`
	NonAnnexB      uint64     `json:"nonAnnexB"`
	EmptyResponses uint64     `json:"emptyResponses"`
	Timeouts       uint64     `json:"timeouts"`
	Pulls          uint64     `json:"pulls"`
	FPS            float64    `json:"fps"`
	BitrateKbps    float64    `json:"bitrateKbps"`
	AvgBitrateKbps float64    `json:"avgBitrateKbps"`
	FirstFrameMs   int64      `json:"firstFrameMs"`
	LastFrameBytes int        `json:"lastFrameBytes"`
	MaxFrameBytes  int        `json:"maxFrameBytes"`
	ElapsedMs      int64      `json:"elapsedMs"`
	SawSPS         bool       `json:"sawSps"`
	SawPPS         bool       `json:"sawPps"`
	SawIDR         bool       `json:"sawIdr"`
	NALTypes       []NALCount `json:"nalTypes"`
	StreamPath     string     `json:"streamPath"`
	StreamBytes    uint64     `json:"streamBytes"`
}

const statsWindow = 2 * time.Second

type sample struct {
	at    time.Time
	bytes int
}

// Collector 汇总拉流过程中的媒体统计，并发安全。
type Collector struct {
	mu sync.Mutex

	startedAt time.Time
	firstAt   time.Time

	frames         uint64
	bytes          uint64
	idr, sps, pps  uint64
	nonAnnexB      uint64
	emptyResponses uint64
	timeouts       uint64
	pulls          uint64
	lastBytes      int
	maxBytes       int
	nalTypes       map[int]uint64
	window         []sample

	streamPath  string
	streamBytes uint64
}

// NewCollector 创建统计器并把起始时刻定为现在（用于首帧延迟）。
func NewCollector() *Collector {
	return &Collector{startedAt: time.Now(), nalTypes: map[int]uint64{}}
}

// MarkPullStart 记录会话真正开始拉流的时刻，首帧延迟以它为基准。
func (c *Collector) MarkPullStart() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.startedAt = time.Now()
}

// CountPull 记录一次 114 请求。
func (c *Collector) CountPull() {
	c.mu.Lock()
	c.pulls++
	c.mu.Unlock()
}

// CountTimeout 记录一次拉流超时。
func (c *Collector) CountTimeout() {
	c.mu.Lock()
	c.timeouts++
	c.mu.Unlock()
}

// CountEmpty 记录一次空应答（N=0），这是会话报废的前兆。
func (c *Collector) CountEmpty() {
	c.mu.Lock()
	c.emptyResponses++
	c.mu.Unlock()
}

// AddAccessUnit 记录一个收到的 Access Unit，返回该帧是否含 IDR。
func (c *Collector) AddAccessUnit(au []byte) bool {
	now := time.Now()
	nals := SplitNALs(au)

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(nals) == 0 {
		c.nonAnnexB++
		return false
	}
	c.frames++
	c.bytes += uint64(len(au))
	c.lastBytes = len(au)
	if len(au) > c.maxBytes {
		c.maxBytes = len(au)
	}
	if c.firstAt.IsZero() {
		c.firstAt = now
	}
	hasIDR := false
	for _, nal := range nals {
		c.nalTypes[nal.Type]++
		switch nal.Type {
		case NALSliceIDR:
			c.idr++
			hasIDR = true
		case NALSPS:
			c.sps++
		case NALPPS:
			c.pps++
		}
	}
	c.window = append(c.window, sample{at: now, bytes: len(au)})
	cutoff := now.Add(-statsWindow)
	trim := 0
	for trim < len(c.window) && c.window[trim].at.Before(cutoff) {
		trim++
	}
	c.window = c.window[trim:]
	return hasIDR
}

// SetStream 记录码流落盘路径与已写字节。
func (c *Collector) SetStream(path string, bytes uint64) {
	c.mu.Lock()
	c.streamPath = path
	c.streamBytes = bytes
	c.mu.Unlock()
}

// Snapshot 返回统计快照。
func (c *Collector) Snapshot() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := Stats{
		Frames:         c.frames,
		Bytes:          c.bytes,
		IDRCount:       c.idr,
		SPSCount:       c.sps,
		PPSCount:       c.pps,
		NonAnnexB:      c.nonAnnexB,
		EmptyResponses: c.emptyResponses,
		Timeouts:       c.timeouts,
		Pulls:          c.pulls,
		LastFrameBytes: c.lastBytes,
		MaxFrameBytes:  c.maxBytes,
		SawSPS:         c.sps > 0,
		SawPPS:         c.pps > 0,
		SawIDR:         c.idr > 0,
		StreamPath:     c.streamPath,
		StreamBytes:    c.streamBytes,
	}
	if !c.firstAt.IsZero() {
		stats.FirstFrameMs = c.firstAt.Sub(c.startedAt).Milliseconds()
		elapsed := time.Since(c.firstAt)
		stats.ElapsedMs = elapsed.Milliseconds()
		if seconds := elapsed.Seconds(); seconds > 0 {
			stats.AvgBitrateKbps = float64(c.bytes) * 8 / 1000 / seconds
		}
	}
	if len(c.window) > 0 {
		span := time.Since(c.window[0].at).Seconds()
		if span < 0.2 {
			span = 0.2
		}
		var windowBytes int
		for _, s := range c.window {
			windowBytes += s.bytes
		}
		stats.FPS = float64(len(c.window)) / span
		stats.BitrateKbps = float64(windowBytes) * 8 / 1000 / span
	}
	stats.NALTypes = make([]NALCount, 0, len(c.nalTypes))
	for t, count := range c.nalTypes {
		stats.NALTypes = append(stats.NALTypes, NALCount{Type: t, Name: NALTypeName(t), Count: count})
	}
	sort.Slice(stats.NALTypes, func(i, j int) bool { return stats.NALTypes[i].Type < stats.NALTypes[j].Type })
	return stats
}
