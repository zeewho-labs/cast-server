package media

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrStreamLimitReached 表示码流文件写到了上限，之后的帧不再落盘。
var ErrStreamLimitReached = errors.New("media: 码流文件已达上限，已停止录制")

// Recorder 把收到的 Access Unit 原样追加写入 .h264 文件，便于用 ffplay/VLC 复现。
type Recorder struct {
	mu      sync.Mutex
	file    *os.File
	writer  *bufio.Writer
	path    string
	written uint64
	// limit 是硬上限，0 表示不限。拉流没配速时一分钟就能写几个 GB，
	// 没有上限的话很容易把用户磁盘写满。
	limit   uint64
	stopped bool
}

// NewRecorder 在 dir 下创建带时间戳的码流文件。dir 为空时用系统临时目录，
// limitBytes 为 0 时不限制大小。
func NewRecorder(dir string, limitBytes uint64) (*Recorder, error) {
	if dir == "" {
		dir = DefaultOutputDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("media: 创建码流目录 %s: %w", dir, err)
	}
	name := fmt.Sprintf("zeeho-cast-%s.h264", time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	file, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("media: 创建码流文件 %s: %w", path, err)
	}
	return &Recorder{
		file:   file,
		writer: bufio.NewWriterSize(file, 256<<10),
		path:   path,
		limit:  limitBytes,
	}, nil
}

// LimitReached 报告是否已经因为写满上限而停止录制。
func (r *Recorder) LimitReached() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopped
}

// DefaultOutputDir 返回默认码流目录，跨平台落在用户主目录下。
func DefaultOutputDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "zeeho-cast-server")
	}
	return filepath.Join(home, "zeeho-cast-server", "streams")
}

// Path 返回码流文件路径。
func (r *Recorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Written 返回已写字节数。
func (r *Recorder) Written() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.written
}

// Write 追加一个 Access Unit。
func (r *Recorder) Write(au []byte) error {
	if r == nil || len(au) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writer == nil || r.stopped {
		return nil
	}
	if r.limit > 0 && r.written+uint64(len(au)) > r.limit {
		// 只报一次：拉流循环每帧都会调进来，不能每帧刷一条错误。
		r.stopped = true
		_ = r.writer.Flush()
		return fmt.Errorf("%w（%d 字节，路径 %s）", ErrStreamLimitReached, r.written, r.path)
	}
	n, err := r.writer.Write(au)
	r.written += uint64(n)
	if err != nil {
		return fmt.Errorf("media: 写码流失败: %w", err)
	}
	return nil
}

// Flush 把缓冲刷到磁盘，便于运行中直接用播放器打开。
func (r *Recorder) Flush() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writer != nil {
		_ = r.writer.Flush()
	}
}

// Close 刷盘并关闭文件。
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writer != nil {
		_ = r.writer.Flush()
		r.writer = nil
	}
	if r.file != nil {
		err := r.file.Close()
		r.file = nil
		return err
	}
	return nil
}
