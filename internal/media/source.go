package media

import (
	"embed"
	"fmt"
	"os"
	"sync"
)

//go:embed assets/standby-1024x600.h264
var embedded embed.FS

// StandbyAssetName 是内置码流的来源说明，写在日志里方便追溯。
const StandbyAssetName = "easyconn-pi/src/assets/standby-1024x600.h264"

// StandbyStream 返回内置的 1024x600 待机码流（与 easyconn-pi 复用同一份资源）。
func StandbyStream() []byte {
	data, err := embedded.ReadFile("assets/standby-1024x600.h264")
	if err != nil {
		// 编译期 embed 过的文件读不出来说明二进制被破坏，直接 panic 更容易定位。
		panic(fmt.Sprintf("media: 内置码流缺失: %v", err))
	}
	return data
}

// Source 循环提供 Access Unit，供手机模拟器应答 114 拉流请求。
//
// 关键约束（docs/projection-protocol.md §7.4）：车机的 114 没有重试机制，
// 一次空应答就会让整场会话报废。所以 Next 永远返回非空帧：没有新帧时重发 lastAU。
type Source struct {
	mu     sync.Mutex
	units  [][]byte
	cursor int
	lastAU []byte
	origin string
}

// NewSourceFromFile 从磁盘 .h264 读取码流；path 为空时用内置待机帧。
func NewSourceFromFile(path string) (*Source, error) {
	if path == "" {
		return NewSource(StandbyStream(), StandbyAssetName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("media: 读取码流 %s: %w", path, err)
	}
	return NewSource(data, path)
}

// NewSource 把一段 Annex-B 码流切成 Access Unit 序列。
func NewSource(data []byte, origin string) (*Source, error) {
	if !IsAnnexB(data) {
		return nil, fmt.Errorf("media: %s 不是 Annex-B 码流（缺少起始码）", origin)
	}
	units := SplitAccessUnits(data)
	if len(units) == 0 {
		return nil, fmt.Errorf("media: %s 里没有解析出 Access Unit", origin)
	}
	return &Source{units: units, origin: origin}, nil
}

// Origin 返回码流来源描述。
func (s *Source) Origin() string { return s.origin }

// UnitCount 返回可循环的 Access Unit 数量。
func (s *Source) UnitCount() int { return len(s.units) }

// Next 取下一个 Access Unit，走完一轮后从头循环。
func (s *Source) Next() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.units) == 0 {
		return s.lastAU
	}
	au := s.units[s.cursor]
	s.cursor = (s.cursor + 1) % len(s.units)
	s.lastAU = au
	return au
}

// Last 返回上一次发出的 Access Unit；从未发过时退回第一个。
// 车机拉流时宁可重发旧帧也不能回空包。
func (s *Source) Last() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastAU != nil {
		return s.lastAU
	}
	if len(s.units) > 0 {
		return s.units[0]
	}
	return nil
}

// Describe 返回给日志用的一行摘要。
func (s *Source) Describe() string {
	var total int
	var idr int
	for _, au := range s.units {
		total += len(au)
		if ContainsIDR(au) {
			idr++
		}
	}
	return fmt.Sprintf("%s: %d 个 Access Unit / %d 字节 / %d 个含 IDR", s.origin, len(s.units), total, idr)
}
