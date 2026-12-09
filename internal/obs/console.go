package obs

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// Console 把 Record 打成一行行文本，给无 UI 的入口用。
//
// 放在 obs 里而不是各个 cmd 里各写一份：日志的字段与级别语义只有一处定义，
// CLI 与 Wails 前端看到的是同一批记录。
type Console struct {
	mu    sync.Mutex
	out   io.Writer
	start time.Time
	// Absolute 为真时打绝对时钟（常驻进程适用），否则打相对启动的偏移（短跑适用）。
	absolute bool
	quiet    bool
}

// NewConsole 创建控制台输出器。absolute 决定时间戳形态。
func NewConsole(out io.Writer, absolute bool) *Console {
	return &Console{out: out, start: time.Now(), absolute: absolute}
}

// SetQuiet 关闭逐条输出（只留调用方自己打的摘要）。
func (c *Console) SetQuiet(quiet bool) {
	c.mu.Lock()
	c.quiet = quiet
	c.mu.Unlock()
}

// Log 是给 Reporter.OnLog 用的回调。
func (c *Console) Log(record Record) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.quiet {
		return
	}
	stamp := fmt.Sprintf("%8.3fs", time.UnixMilli(record.At).Sub(c.start).Seconds())
	if c.absolute {
		stamp = time.UnixMilli(record.At).Format("15:04:05.000")
	}
	dir := " "
	switch record.Dir {
	case DirTx:
		dir = ">"
	case DirRx:
		dir = "<"
	}
	line := fmt.Sprintf("%s %-5s %-5s %-5s %s %s", stamp, record.Level, record.Role, record.Tag, dir, record.Msg)
	if record.Hex != "" {
		line += "  [" + record.Hex + "]"
	}
	fmt.Fprintln(c.out, line)
}

// Printf 打一行不走 Reporter 的普通信息，与日志共用同一把锁避免交错。
func (c *Console) Printf(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(c.out, format+"\n", args...)
}
