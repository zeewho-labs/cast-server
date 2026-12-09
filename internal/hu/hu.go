// Package hu 实现车机（Head Unit）模拟器：listen 探针口、主动 connect 手机的
// PXC / Mirror Ctrl / Mirror Data 三口，按 docs/01easyconn_cast/03-线协议速查.md §5
// 的会话时序驱动整场投屏握手，并把 H.264 码流拉回来。
package hu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// 时序步骤 key，与前端时序图一一对应。
const (
	StepMDNS       = "mdns"
	StepProbe      = "probe"
	StepPXC        = "pxc"
	StepConnectTyp = "connectType"
	StepClientInfo = "clientInfo"
	StepHUIDProof  = "huidProof"
	StepP2C        = "p2c"
	StepAuthResult = "authResult"
	StepExtra      = "extra"
	StepHeartbeat  = "heartbeat"
	StepCtrl       = "ctrl"
	StepConfig     = "config"
	StepExtend     = "configExtend"
	StepStart      = "dataStart"
	StepData       = "dataConn"
	StepFirstFrame = "firstFrame"
)

func timelineLabels() [][2]string {
	return [][2]string{
		{StepMDNS, "mDNS 广告 _EasyConn._tcp"},
		{StepProbe, "探针 10930 ← 0x70000010 / → 0x70000011"},
		{StepPXC, "connect 手机 PXC"},
		{StepConnectTyp, "ConnectType 0x10000 → 0x10001"},
		{StepClientInfo, "ClientInfo 0x10010 → 0x10011"},
		{StepHUIDProof, "encryptedHUID RSA 公钥校验"},
		{StepP2C, "connect 手机 P2C 0x20000 → 0x20001"},
		{StepAuthResult, "P2C 收 authResult authOk=true"},
		{StepExtra, "Extra/FTP 0x10690 → 0x10691"},
		{StepHeartbeat, "PXC 心跳 0x70000000 → 0x70000001"},
		{StepCtrl, "connect Mirror Ctrl"},
		{StepConfig, "config 16 → 17"},
		{StepExtend, "configExtend 96 → 97"},
		{StepStart, "start 112 → 113"},
		{StepData, "connect Mirror Data"},
		{StepFirstFrame, "114 拉流 → 首个 H.264 Access Unit"},
	}
}

// Advertiser 是 mDNS 广告器的抽象，便于在测试与 loopback 里关掉。
type Advertiser interface {
	Advertise(instance, hostname string, port int, txt []string) error
	Stop()
}

// Deps 是车机模拟器的外部依赖。
type Deps struct {
	Reporter   *obs.Reporter
	Collector  *media.Collector
	Recorder   *media.Recorder
	Advertiser Advertiser
	// OnStateChange 在阶段/连接变化时触发一次快照推送。
	OnStateChange func()
	// OnLearnPhone 上报从探针入站连接学到的手机地址。宿主负责跨会话记住它，
	// 这样停止再启动不用让手机重新探一次。
	OnLearnPhone func(session.LearnedPhone)
	// KnownPhone 返回宿主记住的最近一次学习结果，供本次会话直接复用。
	KnownPhone func() (session.LearnedPhone, bool)
	// PhoneHistory 返回最近探过的地址列表，只用于 UI 展示。
	PhoneHistory func() []session.LearnedPhone
	// OnFrame 在收到每个非空 H.264 Access Unit 时回调（非阻塞，不得修改 au）。
	OnFrame func(au []byte, tsUs int64, isIDR bool)
	// OnStreamStart 在新的 Mirror Data 拉流会话建立时回调。
	OnStreamStart func()
	// OnStreamEnd 在 Mirror Data 拉流会话结束（断链/锁屏/停止）时回调。
	OnStreamEnd func()
}

// Simulator 是一次车机模拟器会话。
type Simulator struct {
	cfg      session.Config
	deps     Deps
	reporter *obs.Reporter
	timeline *obs.Timeline

	mu        sync.Mutex
	phase     string
	detail    string
	lastError string
	listening []session.ListenInfo
	peers     map[string]session.PeerInfo
	// probedHost 是最近一次成功探针的来源 IP —— 车机知道手机在哪的唯一途径。
	probedHost      string
	probePort       int
	probeAcceptorUp bool
	// unreachable 记住本次运行里连不上的手机地址：拿同一个地址一遍遍空转没有意义，
	// 要等它重新探进来（探针到达才证明它此刻活着）。
	unreachable map[string]bool
	// probeBind / dialBind 是解析后的本地绑定目标，见 bind.go。
	probeBind discovery.BindTarget
	dialBind  discovery.BindTarget
	// captureW/H 是 config(16) 协商后手机实际采集的尺寸（已按 16 对齐）。
	captureW, captureH int
	// recorder 运行中可通过 SetRecorder 热切换而不中断会话。
	recorder *media.Recorder
	// mdnsOK / mdnsDetail 记录本轮生命期内 mDNS 广告是否成功，重连重建时序表时保留状态。
	mdnsOK     bool
	mdnsDetail string

	probeListener net.Listener
	ctrlLink      *ctrlConn
	pxcLink       *pxcConn
	// p2cLink 是第二条到手机 10922 的连接（首帧 0x20000）。手机只在这条连接上
	// 下发 authResult，而 authResult 是 10921/10920 的通行证，见 p2c.go。
	p2cLink *pxcConn
	// auth 是本场会话的 authResult 门闩；每场会话换一个，上一场的授权不算数。
	auth *authGate
	// dataConn 单独存一份：拉流读超时可能有数秒，停止时必须主动关掉它，
	// 否则 Stop() 要等一个 pullTimeout 才返回。
	dataConn net.Conn
	touchCh  chan protocol.ScreenEvent
	// learnCh 是「又学到一次手机地址」的唤醒信号（只当信号用，地址仍从状态里读）。
	learnCh chan struct{}

	running  bool
	cancel   context.CancelFunc
	finished chan struct{}
}

// New 创建车机模拟器。
func New(cfg session.Config, deps Deps) *Simulator {
	reporter := deps.Reporter.WithRole("hu")
	return &Simulator{
		cfg:         cfg,
		deps:        deps,
		reporter:    reporter,
		timeline:    obs.NewTimeline(reporter, timelineLabels()),
		peers:       map[string]session.PeerInfo{},
		unreachable: map[string]bool{},
		recorder:    deps.Recorder,
		touchCh:     make(chan protocol.ScreenEvent, 64),
		learnCh:     make(chan struct{}, 1),
		finished:    make(chan struct{}),
	}
}

// Start 启动会话（非阻塞）。探针监听在这里同步完成，便于把 bind 失败立刻报给 UI。
func (s *Simulator) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	s.running = true
	s.cancel = cancel
	s.mu.Unlock()

	s.setPhase("starting", "初始化车机模拟器")
	// 绑定决策要排在 listen 之前：监听地址本身就是它解出来的。
	if err := s.prepareBinds(); err != nil {
		s.timeline.Fail(StepProbe, err.Error())
		s.fail(err)
		cancel()
		close(s.finished)
		return err
	}
	listener, port, err := s.listenProbe()
	if err != nil {
		s.timeline.Fail(StepProbe, err.Error())
		s.fail(err)
		cancel()
		close(s.finished)
		return err
	}
	s.probeListener = listener
	s.mu.Lock()
	s.probePort = port
	// 宿主记得上次学到的手机：会话重启不必让手机再探一遍。
	if s.deps.KnownPhone != nil {
		if known, ok := s.deps.KnownPhone(); ok && known.IP != "" {
			s.probedHost = known.IP
		}
	}
	s.mu.Unlock()
	s.addListening("探针 (probe)", listener.Addr().String())
	// 探针口是车机学到手机地址的唯一入口，所以在本角色下无条件监听、不做开关。
	s.reporter.Logf(obs.Info, obs.TagProbe, "探针监听 %s（bind 失败会 +1 重试，最多 %d 次）",
		listener.Addr(), protocol.ProbeBindRetries)

	s.startAdvertise(port)

	go func() {
		defer close(s.finished)
		s.run(ctx, listener)
	}()
	return nil
}

// Stop 结束会话并等待收尾。
func (s *Simulator) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if s.probeListener != nil {
		_ = s.probeListener.Close()
	}
	if link := s.currentCtrl(); link != nil {
		link.Close()
	}
	if link := s.currentPXC(); link != nil {
		link.Close()
	}
	if link := s.currentP2C(); link != nil {
		link.Close()
	}
	s.mu.Lock()
	dataConn := s.dataConn
	s.dataConn = nil
	s.mu.Unlock()
	if dataConn != nil {
		_ = dataConn.Close()
	}
	if s.deps.Advertiser != nil {
		s.deps.Advertiser.Stop()
	}
	<-s.finished
	s.mu.Lock()
	s.running = false
	s.mdnsOK = false
	s.mdnsDetail = ""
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
		Role:      "hu",
		Running:   s.running,
		Phase:     s.phase,
		Detail:    s.detail,
		Steps:     s.timeline.Snapshot(),
		Listening: listening,
		Peers:     peers,
		Error:     s.lastError,
	}
}

// SendTouch 把一个像素坐标的触摸事件排队，由 Ctrl 连接发出。
//
// 归一化用的是 config(16) **协商后**的采集尺寸而不是配置里的请求尺寸：
// 手机端会把宽高按 16 向下对齐（1024x600 → 1024x592），按请求尺寸算会有偏移。
func (s *Simulator) SendTouch(action string, x, y int) error {
	var eventType uint16
	switch action {
	case "down":
		eventType = protocol.TouchDown
	case "up":
		eventType = protocol.TouchUp
	case "move":
		eventType = protocol.TouchMove
	default:
		return fmt.Errorf("未知触摸动作 %q（down/up/move）", action)
	}
	width, height := s.captureSize()
	return s.enqueueTouch(protocol.ScreenEvent{
		EventType:    eventType,
		X:            protocol.NormalizeCoordinate(x, width),
		Y:            protocol.NormalizeCoordinate(y, height),
		WithTimespan: true,
		Timespan:     uint64(time.Now().UnixMilli()),
	})
}

// SendKey 排队一个按键事件（EIPT 的 IPT_KEY）。
func (s *Simulator) SendKey(keyValue int) error {
	return s.enqueueTouch(protocol.ScreenEvent{
		EventType:    protocol.TouchKey,
		KeyValue:     uint16(keyValue),
		WithTimespan: true,
		Timespan:     uint64(time.Now().UnixMilli()),
	})
}

// SendScreenEvent 直接排队一个已归一化的触摸/按键事件（0..10000 坐标系），
// 供 Wasm/WebSocket 桥接复用，避免重复归一化漂移。
func (s *Simulator) SendScreenEvent(event protocol.ScreenEvent) error {
	return s.enqueueTouch(event)
}

// CaptureSize 返回当前协商后的采集宽高；尚未协商完成时回落到配置请求的宽高。
func (s *Simulator) CaptureSize() (int, int) {
	return s.captureSize()
}

// SetRecorder 运行中热切换码流录制器（传 nil 停止录制），不中断投屏会话。
func (s *Simulator) SetRecorder(rec *media.Recorder) {
	s.mu.Lock()
	s.recorder = rec
	s.mu.Unlock()
}

func (s *Simulator) currentRecorder() *media.Recorder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recorder
}

func (s *Simulator) enqueueTouch(event protocol.ScreenEvent) error {
	if s.currentCtrl() == nil {
		return errors.New("Mirror Ctrl 尚未建立，无法回注触控")
	}
	select {
	case s.touchCh <- event:
		return nil
	default:
		return errors.New("触控队列已满")
	}
}

func (s *Simulator) captureSize() (int, int) {
	s.mu.Lock()
	width, height := s.captureW, s.captureH
	s.mu.Unlock()
	if width <= 0 {
		width = s.cfg.Width
	}
	if height <= 0 {
		height = s.cfg.Height
	}
	return width, height
}

func (s *Simulator) run(ctx context.Context, listener net.Listener) {
	attempt := 0
	for {
		attempt++
		err := s.runSession(ctx, listener)
		if ctx.Err() != nil {
			s.setPhase("stopped", "会话已取消")
			return
		}
		if err != nil {
			s.fail(err)
			s.timeline.FailPending("会话中断")
		} else {
			s.setPhase("finished", "会话正常结束")
		}

		// 「连不上手机」不等于该收摊。真机联调里手机常常比车机晚上线，手填地址也可能是
		// 上一台设备的旧值；会话就此结束的话，探针口虽然还开着，却没有会话去回连后来才
		// 探进来的手机（生效地址在会话开始时定一次，§7.7）—— 那才是真正的死局。
		// 所以这类失败一律回到「等探针」，其余失败仍按 autoReconnect 的既有语义处理。
		var unreachable unreachableError
		if errors.As(err, &unreachable) {
			s.markUnreachable(unreachable.host)
			s.reporter.Logf(obs.Warn, obs.TagProbe,
				"连不上手机 %s；探针口 %d 仍在监听，回到等探针状态 —— 手机（重新）探进来就再连一次",
				unreachable.host, s.probeBoundPort())
			s.resetForRetry(true)
			continue
		}
		if !s.cfg.AutoReconnect {
			return
		}
		delay := time.Duration(s.cfg.ReconnectDelayMs) * time.Millisecond
		s.reporter.Logf(obs.Warn, obs.TagSys, "第 %d 次会话结束，%s 后重连", attempt, delay)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
		s.resetForRetry(false)
	}
}

// resetForRetry 为下一轮会话清场。
//
// keepError 为真时保留上一次的失败原因：回到等探针状态后 UI 上不能只剩一句
// 「等手机来探」，用户得能看出上一次为什么没连上。
func (s *Simulator) resetForRetry(keepError bool) {
	timeline := obs.NewTimeline(s.reporter, timelineLabels())
	s.mu.Lock()
	// 时序对象会被探针协程与心跳协程并发读，换新的这一下必须在锁里做。
	s.timeline = timeline
	mdnsOK, mdnsDetail := s.mdnsOK, s.mdnsDetail
	if !keepError {
		s.lastError = ""
	}
	for key := range s.peers {
		delete(s.peers, key)
	}
	s.mu.Unlock()
	if mdnsOK {
		timeline.Done(StepMDNS, mdnsDetail)
	}
	timeline.Done(StepProbe, "探针口保持监听")
	s.notify()
}

// track 返回当前时序对象，供探针 / 心跳等其它协程安全取用。
func (s *Simulator) track() *obs.Timeline {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timeline
}

func (s *Simulator) runSession(ctx context.Context, listener net.Listener) error {
	host, err := s.resolvePhoneHost(ctx, listener)
	if err != nil {
		return err
	}

	if err := s.runPXC(ctx, host); err != nil {
		return err
	}
	defer func() {
		if link := s.currentPXC(); link != nil {
			link.Close()
		}
		if link := s.currentP2C(); link != nil {
			link.Close()
		}
		s.mu.Lock()
		s.pxcLink = nil
		s.p2cLink = nil
		s.mu.Unlock()
		s.dropPeer("PXC")
		s.dropPeer("P2C")
	}()

	// Mirror Ctrl 的第一帧必须在拿到 authResult 之后才发得出去，否则手机会直接
	// cancel 掉那条 socket（见 awaitAuthResult 的依据）。
	if err := s.awaitAuthResult(ctx); err != nil {
		return err
	}

	if err := s.runMirror(ctx, host); err != nil {
		return err
	}
	return nil
}

// resolvePhoneHost 决定连哪台手机。
//
// 默认「自动学习优先」：车机只能从探针入站连接的源地址得知手机在哪，所以学到的地址
// 比手填的更可信（手填的可能是上一台设备的旧地址）。策略可在配置里改，见
// session.PhoneAddrPolicy。拿不到可用地址时就在这里阻塞等手机来探，每来一次探针
// 就重新走一遍策略 —— 选址逻辑只保留 session.ResolvePhoneAddr 这一份。
func (s *Simulator) resolvePhoneHost(ctx context.Context, listener net.Listener) (string, error) {
	// 探针接收协程先起来：它既是学习手机地址的唯一入口，也是下面等待的信号源。
	s.startProbeAcceptorOnce(ctx, listener)
	announced := false
	for {
		state := s.PhoneAddr()
		host, source, note := s.reachableAddr(state)
		if host != "" {
			detail := fmt.Sprintf("%s（%s）", host, source.Label())
			if source == session.AddrLearned {
				s.timeline.Done(StepProbe, "手机 "+detail)
			} else {
				s.timeline.Detail(StepProbe, "用"+detail+"，探针仍在后台监听")
			}
			s.reporter.Logf(obs.Info, obs.TagProbe, "本次会话回连手机 %s；%s；本地源地址 %s",
				detail, note, s.dialBindTarget().Describe())
			return host, nil
		}

		if !announced {
			announced = true
			s.setPhase("awaitProbe", "等手机连探针口上报来源地址")
			s.timeline.Begin(StepProbe)
			bind := s.probeBindTarget().Host()
			if blocked := state.Effective; blocked != "" {
				s.reporter.Logf(obs.Info, obs.TagProbe,
					"暂时不再用连不上的 %s；等手机探 %s:%d 再决定连谁",
					blocked, bind, s.probeBoundPort())
			} else {
				s.reporter.Logf(obs.Info, obs.TagProbe,
					"没有可用手机地址，等手机探 %s:%d —— 车机只能从这条入站连接得知手机 IP，"+
						"也可以用 %s 直接点名",
					bind, s.probeBoundPort(), session.EnvPhoneHost)
			}
		}
		if err := s.awaitLearn(ctx); err != nil {
			return "", err
		}
	}
}

// reachableAddr 在生效地址已被判定连不上时退到另一个来源的地址，返回选中的地址、
// 它的来源，以及一句解释这次选择的话。
//
// 「连不上」是本次运行里 dial 失败留下的标记，会一直挂到那台手机重新探进来为止。
// 手填优先策略下如果不退：生效值永远是那个连不上的手填地址，后来真探进来的手机
// 反而没人去连 —— 手动指定地址本来是为了绕开探针，不该反过来把自己锁死。
func (s *Simulator) reachableAddr(state session.PhoneAddrState) (string, session.PhoneAddrSource, string) {
	if state.Effective != "" && !s.isUnreachable(state.Effective) {
		return state.Effective, state.Source, state.Note
	}
	alt, source := state.Alternate()
	if alt == "" || s.isUnreachable(alt) {
		return "", state.Source, state.Note
	}
	return alt, source, fmt.Sprintf("本次连不上 %s，改用%s的 %s", state.Effective, source.Label(), alt)
}

// awaitLearn 等下一次成功的探针学习。
func (s *Simulator) awaitLearn(ctx context.Context) error {
	select {
	case <-s.learnCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// notifyLearn 叫醒可能在等地址的会话。信号会合并：连着来的多次探针唤醒一次就够，
// 醒来后读的是当前状态而不是这个信号里的内容。
func (s *Simulator) notifyLearn() {
	select {
	case s.learnCh <- struct{}{}:
	default:
	}
}

func (s *Simulator) markUnreachable(host string) {
	if host == "" {
		return
	}
	s.mu.Lock()
	s.unreachable[host] = true
	s.mu.Unlock()
}

func (s *Simulator) isUnreachable(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unreachable[host]
}

// PhoneAddr 返回当前生效的手机地址及其来源，UI 直接展示这份结果。
func (s *Simulator) PhoneAddr() session.PhoneAddrState {
	s.mu.Lock()
	learned := session.LearnedPhone{IP: s.probedHost}
	s.mu.Unlock()
	var history []session.LearnedPhone
	if s.deps.KnownPhone != nil {
		if known, ok := s.deps.KnownPhone(); ok {
			if known.IP == learned.IP {
				learned = known
			}
		}
	}
	if s.deps.PhoneHistory != nil {
		history = s.deps.PhoneHistory()
	}
	return session.ResolvePhoneAddr(s.cfg.PhoneAddrPolicy, s.cfg.PhoneHost, learned, history)
}

// startProbeAcceptorOnce 保证后台探针接收协程只起一份（自动重连会多次走到这里）。
func (s *Simulator) startProbeAcceptorOnce(ctx context.Context, listener net.Listener) {
	s.mu.Lock()
	already := s.probeAcceptorUp
	s.probeAcceptorUp = true
	s.mu.Unlock()
	if already {
		return
	}
	go s.acceptProbes(ctx, listener)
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
	s.reporter.Logf(obs.Error, obs.TagSys, "会话失败: %v", err)
	s.reporter.Phase("failed", err.Error())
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
	s.peers[label] = session.PeerInfo{
		Label:  label,
		Local:  conn.LocalAddr().String(),
		Remote: conn.RemoteAddr().String(),
	}
	s.mu.Unlock()
	s.notify()
}

func (s *Simulator) dropPeer(label string) {
	s.mu.Lock()
	delete(s.peers, label)
	s.mu.Unlock()
	s.notify()
}

func (s *Simulator) currentCtrl() *ctrlConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctrlLink
}

func (s *Simulator) currentPXC() *pxcConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pxcLink
}

func (s *Simulator) currentP2C() *pxcConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.p2cLink
}

// unreachableError 标记「拨不通手机」这一类失败，与「连上了但握手中途出错」区分开。
//
// 前者说明手机此刻不在这个地址上，拿同一个地址重试没有意义，应该回到等探针；
// 后者是协议问题，按 autoReconnect 的既有语义处理。
type unreachableError struct {
	host string
	err  error
}

func (e unreachableError) Error() string { return e.err.Error() }
func (e unreachableError) Unwrap() error { return e.err }

func (s *Simulator) startAdvertise(port int) {
	if !s.cfg.AdvertiseMDNS || s.deps.Advertiser == nil {
		s.timeline.Skip(StepMDNS, "未启用 mDNS 广告")
		return
	}
	s.timeline.Begin(StepMDNS)
	txt := s.mdnsTXT()
	if err := s.deps.Advertiser.Advertise(s.cfg.ServiceInstance, s.cfg.MDNSHostname, port, txt); err != nil {
		s.timeline.Fail(StepMDNS, err.Error())
		s.reporter.Logf(obs.Warn, obs.TagMDNS, "mDNS 广告失败（不影响手动 IP 联调）: %v", err)
		return
	}
	detail := fmt.Sprintf("%s.%s port=%d", s.cfg.ServiceInstance, protocol.ServiceType, port)
	s.mu.Lock()
	s.mdnsOK = true
	s.mdnsDetail = detail
	s.mu.Unlock()
	s.timeline.Done(StepMDNS, detail)
	s.reporter.Logf(obs.Info, obs.TagMDNS, "广告 %s.%s port=%d TXT=%v",
		s.cfg.ServiceInstance, protocol.ServiceType, port, txt)
}

func (s *Simulator) mdnsTXT() []string {
	return []string{
		"flavor=" + strconv.Itoa(s.cfg.Flavor),
		"huname=" + s.cfg.HUName,
		"huid=" + s.cfg.HUID,
		"channel=" + s.cfg.Channel,
		"packagename=" + s.cfg.Package,
		"ec_name=" + s.cfg.ServiceInstance,
	}
}

// clientInfoBody 组装车→手机 0x10010 的 JSON。
func (s *Simulator) clientInfoBody() protocol.ClientInfo {
	return protocol.ClientInfo{
		HUID:                   s.cfg.HUID,
		UUID:                   s.cfg.UUID,
		HUName:                 s.cfg.HUName,
		PXCVersion:             "1.0.2",
		Package:                s.cfg.Package,
		Channel:                s.cfg.Channel,
		Flavor:                 s.cfg.Flavor,
		CarBrand:               s.cfg.CarBrand,
		CarModel:               s.cfg.CarModel,
		ProductType:            "simulator",
		TransportType:          s.cfg.TransportType,
		SupportConnect:         s.cfg.SupportConnect,
		SupportFunction:        s.cfg.SupportFunction,
		SupportScreenMirroring: true,
		SupportScreenTouch:     true,
		SupportRVHeartBeat:     true,
		SupportH264IFrame:      true,
		MirrorMode:             1,
		ScreenType:             1,
		DPI:                    160,
		CurrentHUTime:          time.Now().Unix(),
	}
}

func marshalConfigExtend() ([]byte, error) {
	// 与 easyconn-pi 的 RV_CONFIG_EXTEND_REPLY 同形；车机侧下发同一模型。
	return json.Marshal(protocol.ConfigExtend{ViewAreaConfig: &protocol.ViewAreaConfig{State: 0}})
}

func prettyJSON(payload []byte) string {
	var out any
	if err := json.Unmarshal(payload, &out); err != nil {
		return string(payload)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return string(payload)
	}
	return string(encoded)
}
