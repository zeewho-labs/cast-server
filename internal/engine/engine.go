// Package engine 编排「车机(HU)模拟器 / 手机模拟器 / loopback 自测」三种角色，
// 是 Wails 层与协议角色层之间唯一的门面。
package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/hu"
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/phone"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// Engine 管理一次运行（含双角色 loopback）。
type Engine struct {
	reporter *obs.Reporter
	// OnSnapshot 由宿主设置，用于把状态推给 UI；设置后不应再变更。
	OnSnapshot func(session.Snapshot)
	// OnFrame 由宿主设置，在 HU 收到每个非空 H.264 Access Unit 时回调（非阻塞）。
	OnFrame func(au []byte, tsUs int64, isIDR bool)
	// OnStreamStart 在每次新的 Mirror Data 流建立时回调。
	OnStreamStart func()
	// OnStreamEnd 在每次 Mirror Data 流结束时回调。
	OnStreamEnd func()

	mu        sync.Mutex
	cfg       session.Config
	running   bool
	startedAt time.Time
	lastError string
	discovery []session.MDNSRecord

	huRole     *hu.Simulator
	phoneRole  *phone.Simulator
	collector  *media.Collector
	recorder   *media.Recorder
	advertiser *discovery.Advertiser

	gateway gatewayDiscovery
	phones  phoneRegistry

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New 创建引擎。reporter 的回调由宿主（Wails App / CLI）提供。
func New(reporter *obs.Reporter) *Engine {
	return &Engine{reporter: reporter, cfg: session.DefaultConfig(), collector: media.NewCollector()}
}

// Config 返回当前配置副本。
func (e *Engine) Config() session.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// SetConfig 校验并保存配置；运行中不允许修改。
func (e *Engine) SetConfig(cfg session.Config) (session.Config, error) {
	if err := cfg.Normalize(); err != nil {
		return session.Config{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running {
		return e.cfg, errors.New("engine: 运行中不能改配置，请先停止")
	}
	e.cfg = cfg
	return e.cfg, nil
}

// Running 返回是否在运行。
func (e *Engine) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

// Start 按当前配置启动角色。
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return errors.New("engine: 已在运行")
	}
	cfg := e.cfg
	e.mu.Unlock()

	if err := cfg.Normalize(); err != nil {
		return err
	}
	e.reporter.SetMinLevel(obs.Level(cfg.LogLevel))

	collector := media.NewCollector()
	var recorder *media.Recorder
	if cfg.RecordStream && cfg.Mode != session.ModePhone {
		limit := uint64(cfg.MaxStreamMB) << 20
		rec, err := media.NewRecorder(cfg.OutputDir, limit)
		if err != nil {
			return err
		}
		recorder = rec
		collector.SetStream(rec.Path(), 0)
		if limit > 0 {
			e.reporter.Logf(obs.Info, obs.TagMedia, "码流将写入 %s（上限 %d MB，写满自动停止录制）",
				rec.Path(), cfg.MaxStreamMB)
		} else {
			e.reporter.Logf(obs.Warn, obs.TagMedia, "码流将写入 %s（未设上限，注意磁盘）", rec.Path())
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.cfg = cfg
	e.running = true
	e.startedAt = time.Now()
	e.lastError = ""
	e.collector = collector
	e.recorder = recorder
	e.cancel = cancel
	e.mu.Unlock()

	e.reporter.Logf(obs.Info, obs.TagSys,
		"启动模式=%s 端口变体=%s 探针=%d PXC=%d Ctrl=%d Data=%d xorKey=0x%08x trailer=%s",
		cfg.Mode, cfg.PortVariant, cfg.ProbePort, cfg.PXCPort, cfg.CtrlPort, cfg.DataPort,
		cfg.XorKey, cfg.TrailerPolicy)

	if err := e.startRoles(ctx, cfg); err != nil {
		cancel()
		e.teardown()
		e.setLastError(err)
		return err
	}
	return nil
}

func (e *Engine) startRoles(ctx context.Context, cfg session.Config) error {
	runPhone := cfg.Mode == session.ModePhone || cfg.Mode == session.ModeLoopback
	runHU := cfg.Mode == session.ModeHU || cfg.Mode == session.ModeLoopback

	if runPhone {
		role, err := phone.New(cfg, phone.Deps{
			Reporter:      e.reporter,
			OnStateChange: e.pushState,
			OnScan:        e.setGatewayScan,
		})
		if err != nil {
			return err
		}
		if err := role.Start(ctx); err != nil {
			return err
		}
		e.mu.Lock()
		e.phoneRole = role
		e.mu.Unlock()
	}

	if runHU {
		var advertiser hu.Advertiser
		if cfg.AdvertiseMDNS {
			ad := discovery.NewAdvertiser()
			if cfg.DialBindHost != "" {
				if target, err := discovery.ResolveBindHost(cfg.DialBindHost); err == nil && target.Pinned() {
					ad.SetBind(target.Iface, target.Addr.AsSlice())
				}
			}
			advertiser = ad
			e.mu.Lock()
			e.advertiser = ad
			e.mu.Unlock()
		}
		e.mu.Lock()
		collector, recorder := e.collector, e.recorder
		e.mu.Unlock()
		role := hu.New(cfg, hu.Deps{
			Reporter:      e.reporter,
			Collector:     collector,
			Recorder:      recorder,
			Advertiser:    advertiser,
			OnStateChange: e.pushState,
			OnLearnPhone:  e.learnPhone,
			KnownPhone:    e.KnownPhone,
			PhoneHistory:  e.PhoneHistory,
			OnFrame:       e.OnFrame,
			OnStreamStart: e.OnStreamStart,
			OnStreamEnd:   e.OnStreamEnd,
		})
		if err := role.Start(ctx); err != nil {
			return err
		}
		e.mu.Lock()
		e.huRole = role
		e.mu.Unlock()
	}

	// loopback 下由手机模拟器主动探针，把「手机发现车机」这一步也跑真。
	if runPhone && runHU && cfg.PhoneAutoProbe {
		e.mu.Lock()
		role := e.phoneRole
		e.mu.Unlock()
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			// 车机探针口在 Start 里已同步 bind 完成，这里直接探。
			if err := role.ProbeVehicle(ctx, cfg.PhoneProbeHost, cfg.ProbePort); err != nil && ctx.Err() == nil {
				e.reporter.Logf(obs.Warn, obs.TagProbe, "手机模拟器探针失败: %v", err)
			}
		}()
	}
	e.pushState()
	return nil
}

// Stop 停止全部角色。
func (e *Engine) Stop() error {
	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		return nil
	}
	cancel := e.cancel
	e.cancel = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	e.teardown()
	e.reporter.Logf(obs.Info, obs.TagSys, "已停止")
	e.pushState()
	return nil
}

func (e *Engine) teardown() {
	e.mu.Lock()
	huRole, phoneRole := e.huRole, e.phoneRole
	recorder, advertiser := e.recorder, e.advertiser
	e.huRole, e.phoneRole = nil, nil
	e.recorder, e.advertiser = nil, nil
	e.running = false
	e.mu.Unlock()

	if huRole != nil {
		huRole.Stop()
	}
	if phoneRole != nil {
		phoneRole.Stop()
	}
	if advertiser != nil {
		advertiser.Stop()
	}
	e.wg.Wait()
	if recorder != nil {
		if err := recorder.Close(); err != nil {
			e.reporter.Logf(obs.Warn, obs.TagMedia, "关闭码流文件失败: %v", err)
		} else {
			e.reporter.Logf(obs.Info, obs.TagMedia, "码流已保存 %s（%d 字节）", recorder.Path(), recorder.Written())
		}
	}
}

func (e *Engine) setLastError(err error) {
	e.mu.Lock()
	e.lastError = err.Error()
	e.mu.Unlock()
}

// Snapshot 返回整体状态。
func (e *Engine) Snapshot() session.Snapshot {
	e.mu.Lock()
	cfg := e.cfg
	running := e.running
	startedAt := e.startedAt
	lastError := e.lastError
	huRole, phoneRole := e.huRole, e.phoneRole
	collector, recorder := e.collector, e.recorder
	records := make([]session.MDNSRecord, len(e.discovery))
	copy(records, e.discovery)
	e.mu.Unlock()

	ports := protocol.Ports(cfg.PortVariant)
	// 探针口报「实际 bind 到的那个」而不是配置值：bind 冲突会 +1 顺延，静默顺延
	// 等于让手机对着一个没人听的端口探（session.ProbePortStatus 说明了代价）。
	boundProbe := 0
	if huRole != nil {
		boundProbe = huRole.BoundProbePort()
	}
	actualProbe, probeShifted := session.ProbePortStatus(cfg.ProbePort, boundProbe)
	snapshot := session.Snapshot{
		Running:   running,
		Mode:      cfg.Mode,
		LastError: lastError,
		Discovery: records,
		Gateway:   e.GatewayScan(),
		PhoneAddr: e.PhoneAddr(),
		Ports: session.PortsInfo{
			Variant:      string(ports.Variant),
			Probe:        cfg.ProbePort,
			ProbeActual:  actualProbe,
			ProbeShifted: probeShifted,
			PXC:          cfg.PXCPort,
			Ctrl:         cfg.CtrlPort,
			Data:         cfg.DataPort,
			CtrlName:     ports.CtrlName,
			DataName:     ports.DataName,
		},
	}
	if !startedAt.IsZero() {
		snapshot.StartedAt = startedAt.UnixMilli()
	}
	if collector != nil {
		stats := collector.Snapshot()
		if recorder != nil {
			stats.StreamPath = recorder.Path()
			stats.StreamBytes = recorder.Written()
		}
		snapshot.Stats = stats
	}
	if huRole != nil {
		state := huRole.State()
		snapshot.HU = &state
	}
	if phoneRole != nil {
		state := phoneRole.State()
		snapshot.Phone = &state
	}
	return snapshot
}

// SendTouch 让车机模拟器回注一个触摸事件（像素坐标，由角色层按协商尺寸归一化）。
func (e *Engine) SendTouch(action string, x, y int) error {
	e.mu.Lock()
	role := e.huRole
	e.mu.Unlock()
	if role == nil {
		return errors.New("engine: 车机模拟器未运行")
	}
	return role.SendTouch(action, x, y)
}

// SendKey 让车机模拟器回注一个按键事件（IPT_KEY）。
func (e *Engine) SendKey(keyValue int) error {
	e.mu.Lock()
	role := e.huRole
	e.mu.Unlock()
	if role == nil {
		return errors.New("engine: 车机模拟器未运行")
	}
	return role.SendKey(keyValue)
}

// SendScreenEvent 直接向车机模拟器回注已归一化的触摸/按键事件（0..10000 坐标系）。
func (e *Engine) SendScreenEvent(event protocol.ScreenEvent) error {
	e.mu.Lock()
	role := e.huRole
	e.mu.Unlock()
	if role == nil {
		return errors.New("engine: 车机模拟器未运行")
	}
	return role.SendScreenEvent(event)
}

// CaptureSize 返回当前协商后的采集尺寸；未运行或未协商时返回配置中的请求尺寸。
func (e *Engine) CaptureSize() (int, int) {
	e.mu.Lock()
	role := e.huRole
	w, h := e.cfg.Width, e.cfg.Height
	e.mu.Unlock()
	if role != nil {
		return role.CaptureSize()
	}
	return w, h
}

// Recording 返回当前是否正在录制 H.264 码流。
func (e *Engine) Recording() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.recorder != nil && !e.recorder.LimitReached()
}

// SetRecording 运行中热开关码流录制而不中断投屏会话；未运行时仅更新配置。
func (e *Engine) SetRecording(enabled bool) (string, error) {
	e.mu.Lock()
	e.cfg.RecordStream = enabled
	if !e.running || e.cfg.Mode == session.ModePhone {
		e.mu.Unlock()
		e.pushState()
		return "", nil
	}
	if enabled {
		if e.recorder != nil && !e.recorder.LimitReached() {
			path := e.recorder.Path()
			e.mu.Unlock()
			return path, nil
		}
		outDir := e.cfg.OutputDir
		maxMB := e.cfg.MaxStreamMB
		e.mu.Unlock()

		limit := uint64(maxMB) << 20
		rec, err := media.NewRecorder(outDir, limit)
		if err != nil {
			return "", err
		}

		e.mu.Lock()
		if !e.running {
			e.mu.Unlock()
			_ = rec.Close()
			return "", nil
		}
		old := e.recorder
		e.recorder = rec
		huRole := e.huRole
		collector := e.collector
		e.mu.Unlock()

		if huRole != nil {
			huRole.SetRecorder(rec)
		}
		if collector != nil {
			collector.SetStream(rec.Path(), 0)
		}
		if old != nil {
			_ = old.Close()
		}
		e.reporter.Logf(obs.Info, obs.TagMedia, "开始录制码流 %s（上限 %d MB）", rec.Path(), maxMB)
		e.pushState()
		return rec.Path(), nil
	}

	old := e.recorder
	e.recorder = nil
	huRole := e.huRole
	collector := e.collector
	e.mu.Unlock()

	if huRole != nil {
		huRole.SetRecorder(nil)
	}
	if old != nil {
		if err := old.Close(); err != nil {
			e.reporter.Logf(obs.Warn, obs.TagMedia, "关闭码流文件失败: %v", err)
		} else {
			e.reporter.Logf(obs.Info, obs.TagMedia, "已停止录制，码流保存至 %s（%d 字节）", old.Path(), old.Written())
		}
		if collector != nil {
			collector.SetStream(old.Path(), old.Written())
		}
	}
	e.pushState()
	return "", nil
}

// SetMaxStreamMB 允许在运行中更新码流上限（对下一次开启录制生效），不中断当前会话。
func (e *Engine) SetMaxStreamMB(maxMB int) {
	if maxMB < 0 || maxMB > 100_000 {
		return
	}
	e.mu.Lock()
	e.cfg.MaxStreamMB = maxMB
	e.mu.Unlock()
}

// Browse 浏览局域网 _EasyConn._tcp 服务并缓存结果。
func (e *Engine) Browse(timeout time.Duration) ([]session.MDNSRecord, error) {
	e.reporter.Logf(obs.Info, obs.TagMDNS, "开始浏览 %s（%s）", protocol.ServiceType, timeout)
	records, err := discovery.Browse(context.Background(), timeout)
	e.mu.Lock()
	e.discovery = records
	e.mu.Unlock()
	for _, record := range records {
		e.reporter.Logf(obs.Info, obs.TagMDNS, "发现 %s @ %v:%d TXT=%v", record.Instance, record.Addrs, record.Port, record.TXT)
	}
	if len(records) == 0 {
		e.reporter.Logf(obs.Warn, obs.TagMDNS, "没有发现任何 EasyConn 服务")
	}
	e.pushState()
	return records, err
}

// StreamPath 返回当前码流文件路径。
func (e *Engine) StreamPath() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.recorder == nil {
		return ""
	}
	return e.recorder.Path()
}

// FlushRecorder 把码流缓冲落盘，便于运行中用播放器打开。
func (e *Engine) FlushRecorder() {
	e.mu.Lock()
	recorder := e.recorder
	e.mu.Unlock()
	recorder.Flush()
}

func (e *Engine) pushState() {
	if e.OnSnapshot != nil {
		e.OnSnapshot(e.Snapshot())
	}
}
