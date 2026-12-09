// Package phone 实现手机侧模拟器：listen PXC / Mirror Ctrl / Mirror Data 三口，
// 按协议应答车机模拟器的全部请求，并用本地 H.264 码流回帧。
//
// 行为对齐 easyconn-pi/src/easyconn.rs（真机跑通过的 Rust 手机端）：
// 同样的短命令分发表、同样的 capture 应答布局、同样的「一次 114 换一帧」，
// 以及同样的「绝不回空包」约束。
package phone

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// 时序步骤 key。
const (
	StepListen     = "listen"
	StepProbeOut   = "probeOut"
	StepClientInfo = "clientInfo"
	StepCtrlAccept = "ctrlAccept"
	StepConfig     = "config"
	StepStart      = "dataStart"
	StepDataAccept = "dataAccept"
	StepFirstPull  = "firstPull"
)

func timelineLabels() [][2]string {
	return [][2]string{
		{StepListen, "listen PXC / Ctrl / Data"},
		{StepProbeOut, "探针 → 车机 10930"},
		{StepClientInfo, "应答 ClientInfo 0x10011"},
		{StepCtrlAccept, "车机接入 Mirror Ctrl"},
		{StepConfig, "应答 config 17"},
		{StepStart, "应答 start 113"},
		{StepDataAccept, "车机接入 Mirror Data"},
		{StepFirstPull, "应答首个 114 → Access Unit"},
	}
}

// Deps 是手机模拟器的外部依赖。
type Deps struct {
	Reporter      *obs.Reporter
	OnStateChange func()
	// OnScan 让宿主把手机侧发起的网关探测结果并进全局快照。
	OnScan func(session.GatewayScan)
}

// Simulator 是一次手机模拟器会话。
type Simulator struct {
	cfg      session.Config
	deps     Deps
	reporter *obs.Reporter
	timeline *obs.Timeline

	source *media.Source
	key    *rsa.PrivateKey
	pubKey string

	mu        sync.Mutex
	phase     string
	detail    string
	lastError string
	listening []session.ListenInfo
	peers     map[string]session.PeerInfo
	running   bool
	// captureSize 记录车机 config(16) 里协商出的采集尺寸。
	captureW, captureH int
	pullCount          uint64
	// discovered 是网关探针命中的车机。
	discovered session.ProbeResult

	listeners []net.Listener
	// accepted 记录已接入的连接：停止时必须主动关掉，否则阻塞在 Read 的
	// 处理协程要等真车先断开才会退出，Stop() 会挂住。
	accepted map[net.Conn]struct{}
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// New 创建手机模拟器；会立即加载码流并生成 RSA 身份。
func New(cfg session.Config, deps Deps) (*Simulator, error) {
	reporter := deps.Reporter.WithRole("phone")
	source, err := media.NewSourceFromFile(cfg.PhoneSourcePath)
	if err != nil {
		return nil, err
	}
	s := &Simulator{
		cfg:      cfg,
		deps:     deps,
		reporter: reporter,
		timeline: obs.NewTimeline(reporter, timelineLabels()),
		source:   source,
		peers:    map[string]session.PeerInfo{},
		accepted: map[net.Conn]struct{}{},
		captureW: protocol.AlignDown16(cfg.PhoneCaptureWidth),
		captureH: protocol.AlignDown16(cfg.PhoneCaptureHeight),
	}
	if cfg.PhoneEmitHUIDProof {
		key, err := protocol.GenerateHUIDKey()
		if err != nil {
			return nil, err
		}
		pub, err := protocol.EncodePublicKey(key)
		if err != nil {
			return nil, err
		}
		s.key = key
		s.pubKey = pub
	}
	return s, nil
}

// Start 启动三口监听（非阻塞）。
func (s *Simulator) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	s.running = true
	s.cancel = cancel
	s.mu.Unlock()

	s.setPhase("starting", "启动手机模拟器监听")
	s.reporter.Logf(obs.Info, obs.TagPhone, "码流源 %s", s.source.Describe())

	s.timeline.Begin(StepListen)
	specs := []struct {
		label   string
		port    int
		handler func(context.Context, net.Conn)
	}{
		{"PXC", s.cfg.PXCPort, s.servePXC},
		{"Mirror Ctrl", s.cfg.CtrlPort, s.serveCtrl},
		{"Mirror Data", s.cfg.DataPort, s.serveData},
	}
	for _, spec := range specs {
		addr := net.JoinHostPort(s.cfg.PhoneListenHost, strconv.Itoa(spec.port))
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			s.timeline.Fail(StepListen, err.Error())
			s.closeListeners()
			cancel()
			wrapped := fmt.Errorf("手机模拟器监听 %s(%s) 失败: %w", spec.label, addr, err)
			s.fail(wrapped)
			return wrapped
		}
		s.listeners = append(s.listeners, listener)
		s.addListening(spec.label, listener.Addr().String())
		s.reporter.Logf(obs.Info, obs.TagPhone, "%s 监听 %s", spec.label, listener.Addr())
		s.wg.Add(1)
		go s.acceptLoop(ctx, listener, spec.label, spec.handler)
	}
	s.timeline.Done(StepListen, fmt.Sprintf("%d/%d/%d", s.cfg.PXCPort, s.cfg.CtrlPort, s.cfg.DataPort))
	s.setPhase("listening", "等车机连入")

	// 手机侧才该主动去探车机（03 速查 §5：手机先探 HU:10930，车机再回连 10922）。
	// loopback 下跳过：那里由 engine 用固定 host 探本机 HU 模拟器，保持确定性。
	if s.cfg.PhoneProbeGateway && s.cfg.Mode != session.ModeLoopback {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.discoverVehicle(ctx)
		}()
	}
	return nil
}

// DiscoveredVehicle 返回网关探测命中的车机地址。
func (s *Simulator) DiscoveredVehicle() (session.ProbeResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discovered, s.discovered.Hit
}

// discoverVehicle 用网关探针找真实车机，并把结果写进时序与日志。
//
// 探到只说明「这台设备是 EasyConn 车机」，后续投屏仍要等车机主动回连本机
// 10922/10921/10920，所以这里不做任何连接动作。
func (s *Simulator) discoverVehicle(ctx context.Context) {
	s.timeline.Begin(StepProbeOut)
	scan := discovery.Scan(ctx, discovery.ScanOptionsFor(s.cfg, "phoneStart"))
	if s.deps.OnScan != nil {
		s.deps.OnScan(scan)
	}
	if ctx.Err() != nil {
		s.timeline.Fail(StepProbeOut, "已取消")
		return
	}
	for _, result := range scan.Results {
		if result.Hit {
			s.reporter.Logf(obs.Info, obs.TagProbe, "命中车机 %s:%d（%s，RTT %dms，status=%q）",
				result.IP, result.Port, result.Source.Label(), result.RTTMs, result.Status)
			continue
		}
		s.reporter.Logf(obs.Debug, obs.TagProbe, "候选 %s（%s）未命中：%s",
			result.IP, result.Source.Label(), result.Error)
	}
	hit, ok := scan.FirstHit()
	if !ok {
		s.timeline.Fail(StepProbeOut, "未发现车机")
		s.reporter.Logf(obs.Warn, obs.TagProbe, "网关探针未发现车机（%d 个候选 / %d..%d / %dms 超时）：%s",
			len(scan.Results), scan.PortFrom, scan.PortTo, scan.TimeoutMs, scan.Hint)
		return
	}
	s.mu.Lock()
	s.discovered = hit
	s.mu.Unlock()
	s.timeline.Done(StepProbeOut, fmt.Sprintf("%s:%d（%s）", hit.IP, hit.Port, hit.Source.Label()))
	s.setPhase("listening", fmt.Sprintf("已发现车机 %s:%d，等它回连", hit.IP, hit.Port))
	s.notify()
}

// ProbeVehicle 主动向车机探针口发 0x70000010，模拟真机手机的发现动作。
func (s *Simulator) ProbeVehicle(ctx context.Context, host string, port int) error {
	s.timeline.Begin(StepProbeOut)
	if err := s.probe(ctx, host, port); err != nil {
		s.timeline.Fail(StepProbeOut, err.Error())
		return err
	}
	s.timeline.Done(StepProbeOut, "车机回 status=true")
	return nil
}

// Stop 关闭全部监听并等待会话收尾。
func (s *Simulator) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.closeListeners()
	s.closeAccepted()
	s.wg.Wait()
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	s.setPhase("stopped", "已停止")
}

// State 返回角色快照。
func (s *Simulator) State() session.RoleState {
	s.mu.Lock()
	defer s.mu.Unlock()
	peers := make([]session.PeerInfo, 0, len(s.peers))
	for _, p := range s.peers {
		peers = append(peers, p)
	}
	listening := make([]session.ListenInfo, len(s.listening))
	copy(listening, s.listening)
	return session.RoleState{
		Role:      "phone",
		Running:   s.running,
		Phase:     s.phase,
		Detail:    s.detail,
		Steps:     s.timeline.Snapshot(),
		Listening: listening,
		Peers:     peers,
		Error:     s.lastError,
	}
}

func (s *Simulator) closeListeners() {
	for _, listener := range s.listeners {
		_ = listener.Close()
	}
	s.listeners = nil
}

func (s *Simulator) closeAccepted() {
	s.mu.Lock()
	conns := make([]net.Conn, 0, len(s.accepted))
	for conn := range s.accepted {
		conns = append(conns, conn)
	}
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (s *Simulator) trackConn(conn net.Conn) {
	s.mu.Lock()
	s.accepted[conn] = struct{}{}
	s.mu.Unlock()
}

func (s *Simulator) untrackConn(conn net.Conn) {
	s.mu.Lock()
	delete(s.accepted, conn)
	s.mu.Unlock()
}

func (s *Simulator) acceptLoop(ctx context.Context, listener net.Listener, label string, handler func(context.Context, net.Conn)) {
	defer s.wg.Done()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				s.reporter.Logf(obs.Warn, obs.TagPhone, "%s accept 失败: %v", label, err)
			}
			return
		}
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.SetNoDelay(true)
		}
		s.reporter.Logf(obs.Info, obs.TagPhone, "%s 接入 %s", label, conn.RemoteAddr())
		s.addPeer(label, conn)
		s.trackConn(conn)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				_ = conn.Close()
				s.untrackConn(conn)
				s.dropPeer(label)
				s.reporter.Logf(obs.Info, obs.TagPhone, "%s 断开 %s", label, conn.RemoteAddr())
			}()
			handler(ctx, conn)
		}()
	}
}

func (s *Simulator) setPhase(phase, detail string) {
	s.mu.Lock()
	s.phase = phase
	s.detail = detail
	s.mu.Unlock()
	s.reporter.Phase(phase, detail)
	s.notify()
}

func (s *Simulator) fail(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.lastError = err.Error()
	s.phase = "failed"
	s.detail = err.Error()
	s.mu.Unlock()
	s.reporter.Logf(obs.Error, obs.TagPhone, "%v", err)
	s.notify()
}

func (s *Simulator) notify() {
	if s.deps.OnStateChange != nil {
		s.deps.OnStateChange()
	}
}

func (s *Simulator) addListening(label, addr string) {
	s.mu.Lock()
	s.listening = append(s.listening, session.ListenInfo{Label: label, Addr: addr})
	s.mu.Unlock()
	s.notify()
}

func (s *Simulator) addPeer(label string, conn net.Conn) {
	s.mu.Lock()
	s.peers[label] = session.PeerInfo{Label: label, Local: conn.LocalAddr().String(), Remote: conn.RemoteAddr().String()}
	s.mu.Unlock()
	s.notify()
}

func (s *Simulator) dropPeer(label string) {
	s.mu.Lock()
	delete(s.peers, label)
	s.mu.Unlock()
	s.notify()
}
