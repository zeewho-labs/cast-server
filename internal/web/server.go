package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/hu"
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

const (
	defaultMetricsPeriod  = 200 * time.Millisecond // 5 Hz
	defaultLogFlushPeriod = 100 * time.Millisecond // 10 Hz
	wsMaxReadBytes        = 64 << 10               // 64 KiB for control/touch/ping frames
)

// Options configures the HTTP + WebSocket bridge server.
type Options struct {
	// StaticDir overrides the embedded frontend/dist filesystem when non-empty.
	StaticDir string
	// AllowOrigins specifies extra allowed CORS / WebSocket origins (exact origin,
	// "*", or wildcard host like "https://*.example.com").
	AllowOrigins []string
	// MetricsPeriod sets the compact binary 0x02 metrics broadcast interval (default 200ms / 5Hz).
	MetricsPeriod time.Duration
	// LogFlushPeriod sets the bridge log batch flush interval (default 100ms / 10Hz).
	LogFlushPeriod time.Duration
	// ListEndpoints allows tests to inject deterministic network interface lists.
	ListEndpoints func(port int) []EndpointInfo
	// ListInterfaces allows tests to inject deterministic selectable NIC lists.
	ListInterfaces func() []NetIfaceInfo
	// WifiSSID overrides host OS Wi-Fi SSID auto-detection for the official QR link.
	WifiSSID string
	// WifiPassword supplies an optional Wi-Fi password for the official QR link.
	WifiPassword string
	// WifiAuth configures the QR auth query parameter (defaults to "wpa2-psk").
	WifiAuth string
	// QRSN configures the QR sn query parameter (defaults to "ZEEHO-CAST").
	QRSN string
	// QRMAC overrides primary non-tunnel LAN NIC MAC detection for the QR link.
	QRMAC string
	// DetectSSID allows tests to inject deterministic host Wi-Fi SSID lookup.
	DetectSSID func(ctx context.Context) (string, session.SSIDState)
}

// Server bridges an internal/engine.Engine to browser clients over HTTP + WebSocket.
type Server struct {
	eng            *engine.Engine
	hub            *Hub
	logs           *LogBuffer
	opts           Options
	allowOrigins   []string
	listEndpoints  func(port int) []EndpointInfo
	listInterfaces func() []NetIfaceInfo
	upgrader       websocket.Upgrader
	mux            *http.ServeMux

	isLoopback atomic.Bool

	// cmdMu serializes WebSocket control commands (start/stop/mode/connect/config/reset).
	cmdMu            sync.Mutex
	prefMu           sync.RWMutex
	userPhoneHost    string
	defaultMDNS      bool
	huPullIntervalMs int
	wifiSSID         string
	wifiSSIDSource   string
	wifiPassword     string
	wifiAuth         string
	qrMAC            string
	qrSN             string

	stateMu       sync.Mutex
	lastStateHash string

	stopCtx    context.Context
	stopCancel context.CancelFunc
	stopCh     chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup
}

// NewServer constructs a Server, attaches non-blocking hooks to eng, and starts
// the compact metrics ticker (<=5 Hz). Call Close() during shutdown.
func NewServer(eng *engine.Engine, opts Options) *Server {
	if opts.MetricsPeriod <= 0 {
		opts.MetricsPeriod = defaultMetricsPeriod
	}
	if opts.LogFlushPeriod <= 0 {
		opts.LogFlushPeriod = defaultLogFlushPeriod
	}
	listFn := opts.ListEndpoints
	if listFn == nil {
		listFn = discoverLocalEndpoints
	}
	listIfacesFn := opts.ListInterfaces
	if listIfacesFn == nil {
		listIfacesFn = discoverNetInterfaces
	}
	detectSSIDFn := opts.DetectSSID
	if detectSSIDFn == nil {
		detectSSIDFn = discovery.CurrentSSID
	}

	cfg := eng.Config()
	userPhoneHost := ""
	defaultMDNS := true
	huPullMs := 4
	if cfg.Mode == session.ModeHU {
		userPhoneHost = cfg.PhoneHost
		defaultMDNS = cfg.AdvertiseMDNS
		if cfg.PullIntervalMs > 0 {
			huPullMs = cfg.PullIntervalMs
		}
	}

	var normalizedOrigins []string
	for _, raw := range opts.AllowOrigins {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			normalizedOrigins = append(normalizedOrigins, trimmed)
		}
	}

	wifiSSID := strings.TrimSpace(opts.WifiSSID)
	wifiSSIDSource := "empty"
	if wifiSSID != "" {
		wifiSSIDSource = "manual"
	}
	wifiAuth := strings.TrimSpace(opts.WifiAuth)
	if wifiAuth == "" {
		wifiAuth = DefaultQRAuth
	}
	qrMAC := strings.TrimSpace(opts.QRMAC)
	if qrMAC != "" {
		qrMAC = normalizeQRMAC(qrMAC)
	} else {
		qrMAC = primaryLANMAC()
	}
	qrSN := strings.TrimSpace(opts.QRSN)
	if qrSN == "" {
		qrSN = DefaultQRSN
	}

	stopCtx, stopCancel := context.WithCancel(context.Background())

	s := &Server{
		eng:              eng,
		hub:              NewHub(),
		logs:             NewLogBuffer(logRingCap),
		opts:             opts,
		allowOrigins:     normalizedOrigins,
		listEndpoints:    listFn,
		listInterfaces:   listIfacesFn,
		userPhoneHost:    userPhoneHost,
		defaultMDNS:      defaultMDNS,
		huPullIntervalMs: huPullMs,
		wifiSSID:         wifiSSID,
		wifiSSIDSource:   wifiSSIDSource,
		wifiPassword:     opts.WifiPassword,
		wifiAuth:         wifiAuth,
		qrMAC:            qrMAC,
		qrSN:             qrSN,
		stopCtx:          stopCtx,
		stopCancel:       stopCancel,
		stopCh:           make(chan struct{}),
	}
	s.isLoopback.Store(cfg.Mode == session.ModeLoopback)

	s.upgrader = websocket.Upgrader{
		ReadBufferSize:    16 << 10,
		WriteBufferSize:   128 << 10,
		EnableCompression: false,
		CheckOrigin:       s.checkOrigin,
	}

	// Wire minimal additive engine callbacks.
	eng.OnFrame = func(au []byte, tsUs int64, isIDR bool) {
		s.hub.BroadcastFrame(au, tsUs, isIDR, s.isLoopback.Load())
	}
	eng.OnStreamStart = func() {
		s.hub.BeginStream()
	}
	eng.OnStreamEnd = func() {
		s.hub.ClearCache()
	}
	eng.OnSnapshot = func(snap session.Snapshot) {
		s.onEngineSnapshot(snap)
	}

	s.mux = s.buildMux()

	s.wg.Add(1)
	go s.metricsLoop()

	s.wg.Add(1)
	go s.logFlushLoop()

	if wifiSSID == "" {
		s.wg.Add(1)
		go s.detectInitialSSID(detectSSIDFn)
	}

	return s
}

// PushLog records an obs.Record into the bounded 200-entry browser log buffer
// without contending with the video hub. Per-frame DATA debug logs are dropped
// unless the engine's LogLevel is explicitly "debug".
func (s *Server) PushLog(rec obs.Record) {
	if rec.Level == obs.Debug && rec.Tag == obs.TagData && s.eng.Config().LogLevel != string(obs.Debug) {
		return
	}
	s.logs.Push(rec)
}

func (s *Server) logFlushLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.opts.LogFlushPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			entries := s.logs.DrainPending()
			if len(entries) == 0 || s.hub.ClientCount() == 0 {
				continue
			}
			raw, err := json.Marshal(LogsMessage{
				Type:    "logs",
				Entries: entries,
				Append:  true,
			})
			if err != nil {
				continue
			}
			s.hub.BroadcastDroppableText(raw)
		}
	}
}

func (s *Server) detectInitialSSID(detect func(ctx context.Context) (string, session.SSIDState)) {
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(s.stopCtx, 2*time.Second)
	defer cancel()
	ssid, _ := detect(ctx)
	ssid = strings.TrimSpace(ssid)
	if ssid == "" || s.stopCtx.Err() != nil {
		return
	}
	s.prefMu.Lock()
	updated := false
	if s.wifiSSIDSource == "empty" && s.wifiSSID == "" {
		s.wifiSSID = ssid
		s.wifiSSIDSource = "auto"
		updated = true
	}
	s.prefMu.Unlock()
	if updated {
		s.broadcastState(true)
	}
}

// Hub returns the underlying WebSocket fan-out hub.
func (s *Server) Hub() *Hub { return s.hub }

// Handler returns the root http.Handler serving /ws, /api/*, and static SPA assets.
func (s *Server) Handler() http.Handler { return s.mux }

// Close stops background tickers and closes all active WebSocket clients.
func (s *Server) Close() {
	s.stopOnce.Do(func() {
		s.stopCancel()
		close(s.stopCh)
	})
	s.wg.Wait()
	s.hub.CloseAll()
}

func (s *Server) buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/api/health", s.withCORS(s.handleHealth))
	mux.HandleFunc("/api/metrics", s.withCORS(s.handleMetrics))
	mux.HandleFunc("/api/standby.h264", s.withCORS(s.handleStandby))
	mux.Handle("/", s.staticHandler())
	return mux
}

func (s *Server) metricsLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.opts.MetricsPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			if s.hub.ClientCount() == 0 {
				continue
			}
			snap := s.eng.Snapshot()
			if !snap.Running {
				continue
			}
			frame := EncodeMetrics(s.buildCompactMetrics(snap))
			s.hub.BroadcastMetrics(frame)
		}
	}
}

func (s *Server) syncLoopbackFlag() {
	s.isLoopback.Store(s.eng.Config().Mode == session.ModeLoopback)
}

func (s *Server) getUserPhoneHost() string {
	s.prefMu.RLock()
	defer s.prefMu.RUnlock()
	return s.userPhoneHost
}

func (s *Server) setUserPhoneHost(host string) {
	s.prefMu.Lock()
	s.userPhoneHost = host
	s.prefMu.Unlock()
}

// checkOrigin enforces safe WebSocket Origin validation while supporting local
// dev servers, same-origin bridge pages, and GitHub Pages HTTPS hosts.
func (s *Server) checkOrigin(r *http.Request) bool {
	return s.isOriginAllowed(r, r.Header.Get("Origin"))
}

func (s *Server) isOriginAllowed(r *http.Request, origin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	for _, pat := range s.allowOrigins {
		if pat == "*" || strings.EqualFold(pat, origin) {
			return true
		}
	}

	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())

	// Same-origin (exact host[:port] match against HTTP Host header).
	if r != nil && r.Host != "" && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	// Localhost / loopback origins (http or https, any port).
	if (scheme == "http" || scheme == "https") && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return true
	}
	// GitHub Pages HTTPS origins (https://*.github.io).
	if scheme == "https" && (host == "github.io" || strings.HasSuffix(host, ".github.io")) {
		return true
	}
	// Custom wildcard patterns from -allow-origins.
	for _, pat := range s.allowOrigins {
		if matchOriginPattern(pat, scheme, host, u.Host) {
			return true
		}
	}
	return false
}

func matchOriginPattern(pattern, scheme, hostname, hostPort string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	if pattern == "" {
		return false
	}
	patScheme := ""
	patHost := pattern
	if idx := strings.Index(pattern, "://"); idx >= 0 {
		patScheme = pattern[:idx]
		patHost = pattern[idx+3:]
	}
	patHost = strings.TrimSuffix(patHost, "/")
	if patScheme != "" && patScheme != scheme {
		return false
	}
	if strings.HasPrefix(patHost, "*.") {
		suffix := patHost[1:] // ".example.com"
		return strings.HasSuffix(hostname, suffix) && len(hostname) > len(suffix)
	}
	return patHost == hostPort || patHost == hostname
}

func (s *Server) withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		w.Header().Add("Vary", "Origin")
		w.Header().Add("Vary", "Access-Control-Request-Private-Network")

		allowed := s.isOriginAllowed(r, origin)
		if allowed {
			if origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			} else {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Allow-Private-Network", "true")
		}

		if r.Method == http.MethodOptions {
			if !allowed {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st := s.buildStateMessage(s.eng.Snapshot())
	writeJSON(w, http.StatusOK, HealthResponse{
		OK:          true,
		Status:      st.Status,
		Running:     st.Running,
		Mode:        st.Mode,
		ServiceName: st.ServiceName,
		ServiceType: st.ServiceType,
		MDNSActive:  st.MDNSActive,
		Endpoint:    st.Endpoint,
		ProbePort:   st.ProbePort,
		WSClients:   s.hub.ClientCount(),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.eng.Snapshot()
	st := s.buildStateMessage(snap)
	phase := "idle"
	if snap.HU != nil && snap.HU.Phase != "" {
		phase = snap.HU.Phase
	} else if snap.Running {
		phase = "starting"
	}

	writeJSON(w, http.StatusOK, MetricsResponse{
		Status:         st.Status,
		Phase:          phase,
		Mode:           st.Mode,
		Running:        st.Running,
		MDNSActive:     st.MDNSActive,
		ServiceName:    st.ServiceName,
		ServiceType:    st.ServiceType,
		Endpoint:       st.Endpoint,
		Endpoints:      st.Endpoints,
		DialBind:       st.DialBind,
		Interfaces:     st.Interfaces,
		ProbePort:      st.ProbePort,
		ProbeShifted:   st.ProbeShifted,
		PhoneAddr:      st.PhoneAddr,
		PhoneSource:    st.PhoneSource,
		CaptureW:       st.CaptureW,
		CaptureH:       st.CaptureH,
		WifiSSID:       st.WifiSSID,
		WifiSSIDSource: st.WifiSSIDSource,
		QRReady:        st.QRPayload != "",
		Frames:         snap.Stats.Frames,
		Bytes:          snap.Stats.Bytes,
		IDRCount:       snap.Stats.IDRCount,
		SPSCount:       snap.Stats.SPSCount,
		PPSCount:       snap.Stats.PPSCount,
		FPS:            round1(snap.Stats.FPS),
		BitrateKbps:    round1(snap.Stats.BitrateKbps),
		FirstFrameMs:   snap.Stats.FirstFrameMs,
		EmptyResponses: snap.Stats.EmptyResponses,
		Timeouts:       snap.Stats.Timeouts,
		Pulls:          snap.Stats.Pulls,
		WSClients:      s.hub.ClientCount(),
		SessionEpoch:   s.hub.SessionEpoch(),
		LastError:      st.Error,
		Recording:      st.Recording,
		RecordedBytes:  st.RecordedBytes,
	})
}

func (s *Server) handleStandby(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data := media.StandbyStream()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) staticHandler() http.Handler {
	var staticFS fs.FS
	if s.opts.StaticDir != "" {
		staticFS = os.DirFS(s.opts.StaticDir)
	} else {
		staticFS = EmbeddedStaticFS()
	}
	fileServer := http.FileServer(http.FS(staticFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if strings.HasSuffix(clean, ".wasm") {
			w.Header().Set("Content-Type", "application/wasm")
		} else if strings.HasSuffix(clean, ".h264") {
			w.Header().Set("Content-Type", "application/octet-stream")
		}

		// SPA fallback: if requested path has no extension and does not exist on
		// disk/embed, serve index.html when present.
		rel := strings.TrimPrefix(clean, "/")
		if rel != "" && !strings.Contains(path.Base(rel), ".") {
			if _, err := fs.Stat(staticFS, rel); err != nil {
				if _, idxErr := fs.Stat(staticFS, "index.html"); idxErr == nil {
					r2 := r.Clone(r.Context())
					r2.URL.Path = "/"
					fileServer.ServeHTTP(w, r2)
					return
				}
			}
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	client := NewClient(conn)
	s.hub.Register(client)

	// Send immediate JSON state snapshot + retained bridge log backlog before starting pumps.
	if raw, err := json.Marshal(s.buildStateMessage(s.eng.Snapshot())); err == nil {
		client.SendText(raw)
	}
	if backlog := s.logs.Snapshot(); len(backlog) > 0 {
		if raw, err := json.Marshal(LogsMessage{
			Type:    "logs",
			Entries: backlog,
			Append:  false,
		}); err == nil {
			client.SendText(raw)
		}
	}

	go client.writePump()
	s.readPump(client)
}

func (s *Server) readPump(c *Client) {
	defer s.hub.Unregister(c)
	c.conn.SetReadLimit(wsMaxReadBytes)

	for {
		msgType, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		switch msgType {
		case websocket.BinaryMessage:
			s.handleBinaryMessage(c, data)
		case websocket.TextMessage:
			s.handleControlText(c, data)
		}
	}
}

func (s *Server) handleBinaryMessage(c *Client, data []byte) {
	if len(data) < 2 || data[0] != WireMagic {
		s.sendClientError(c, "invalid_frame", "Invalid binary frame header")
		return
	}
	switch data[1] {
	case MsgPing:
		seq, clientTsUs, err := DecodePingPong(data, MsgPing)
		if err != nil {
			s.sendClientError(c, "invalid_ping", err.Error())
			return
		}
		c.SendBinaryCtrl(EncodePingPong(MsgPong, seq, clientTsUs))
	case MsgTouch:
		ev, err := DecodeTouchFrame(data)
		if err != nil {
			s.sendClientError(c, "invalid_touch", oneLine(err.Error()))
			return
		}
		// Forward directly to HU Ctrl touch queue; ignore transient not-ready errors
		// during lock-screen reconnects to avoid spamming the client Error Pill.
		_ = s.eng.SendScreenEvent(ev)
	default:
		s.sendClientError(c, "unknown_msg", fmt.Sprintf("Unknown binary message 0x%02x", data[1]))
	}
}

func (s *Server) handleControlText(c *Client, data []byte) {
	var cmd ControlCommand
	if err := json.Unmarshal(data, &cmd); err != nil {
		s.sendClientError(c, "invalid_json", "Invalid JSON command")
		return
	}

	s.cmdMu.Lock()
	defer s.cmdMu.Unlock()

	switch cmd.Cmd {
	case "start":
		if !s.eng.Running() {
			s.hub.ClearCache()
			s.syncLoopbackFlag()
			if err := s.eng.Start(); err != nil {
				s.sendClientError(c, "start_failed", oneLine(err.Error()))
			}
		}
		s.broadcastState(true)

	case "stop":
		s.hub.ClearCache()
		_ = s.eng.Stop()
		s.broadcastState(true)

	case "reset":
		wasRunning := s.eng.Running()
		if wasRunning {
			_ = s.eng.Stop()
		}
		s.hub.ClearCache()
		s.eng.ForgetPhones()
		if wasRunning {
			s.syncLoopbackFlag()
			if err := s.eng.Start(); err != nil {
				s.sendClientError(c, "start_failed", oneLine(err.Error()))
			}
		}
		s.broadcastState(true)

	case "mode":
		s.handleModeCmd(c, cmd.Mode)

	case "connect":
		host := ""
		if cmd.PhoneHost != nil {
			host = *cmd.PhoneHost
		}
		s.handleConnectCmd(c, host)

	case "record":
		if cmd.Enabled == nil {
			s.sendClientError(c, "invalid_command", "Missing enabled field")
			return
		}
		if _, err := s.eng.SetRecording(*cmd.Enabled); err != nil {
			s.sendClientError(c, "record_failed", oneLine(err.Error()))
		}
		s.broadcastState(true)

	case "config":
		s.handleConfigCmd(c, cmd)

	case "key":
		if cmd.KeyValue == nil {
			s.sendClientError(c, "invalid_command", "Missing keyValue field")
			return
		}
		if err := s.eng.SendKey(*cmd.KeyValue); err != nil {
			s.sendClientError(c, "key_failed", oneLine(err.Error()))
		}

	case "clearLogs":
		s.logs.Clear()
		if raw, err := json.Marshal(LogsMessage{
			Type:    "logs",
			Entries: make([]LogEntry, 0),
			Append:  false,
		}); err == nil {
			s.hub.BroadcastText(raw)
		}

	default:
		s.sendClientError(c, "unknown_cmd", fmt.Sprintf("Unknown command %q", cmd.Cmd))
	}
}

func (s *Server) handleModeCmd(c *Client, target string) {
	if target != string(session.ModeHU) && target != string(session.ModeLoopback) {
		s.sendClientError(c, "invalid_mode", fmt.Sprintf("Unsupported mode %q", target))
		return
	}
	cfg := s.eng.Config()
	if string(cfg.Mode) == target {
		s.broadcastState(true)
		s.hub.ReplayKey(c)
		return
	}

	wasRunning := s.eng.Running()
	if wasRunning {
		_ = s.eng.Stop()
		s.hub.ClearCache()
	}

	if cfg.Mode == session.ModeHU {
		s.setUserPhoneHost(cfg.PhoneHost)
	}
	prevMode := cfg.Mode

	if target == string(session.ModeLoopback) {
		cfg.Mode = session.ModeLoopback
		cfg.PhoneHost = "127.0.0.1"
		cfg.PhoneProbeHost = "127.0.0.1"
		cfg.PhoneAddrPolicy = session.PolicyLearnFirst
		cfg.AdvertiseMDNS = false
		cfg.PullIntervalMs = 16
	} else {
		if prevMode == session.ModeLoopback {
			// Drop 127.0.0.1 learned from Loopback's embedded phone so HU waits
			// cleanly for real phone probes instead of dialing 127.0.0.1:10922.
			s.eng.ForgetPhones()
		}
		savedHost := s.getUserPhoneHost()
		cfg.Mode = session.ModeHU
		cfg.AdvertiseMDNS = s.defaultMDNS
		cfg.PhoneHost = savedHost
		if savedHost != "" {
			cfg.PhoneAddrPolicy = session.PolicyManualFirst
		} else {
			cfg.PhoneAddrPolicy = session.PolicyLearnFirst
		}
		cfg.PullIntervalMs = s.huPullIntervalMs
	}

	if _, err := s.eng.SetConfig(cfg); err != nil {
		s.sendClientError(c, "config_failed", oneLine(err.Error()))
		return
	}
	s.syncLoopbackFlag()

	if wasRunning {
		if err := s.eng.Start(); err != nil {
			s.sendClientError(c, "start_failed", oneLine(err.Error()))
		}
	}
	s.broadcastState(true)
}

func (s *Server) handleConnectCmd(c *Client, rawHost string) {
	clean, err := session.NormalizeHost("phoneHost", rawHost)
	if err != nil {
		s.sendClientError(c, "invalid_host", oneLine(err.Error()))
		return
	}

	wasRunning := s.eng.Running()
	if wasRunning {
		_ = s.eng.Stop()
		s.hub.ClearCache()
	}

	s.setUserPhoneHost(clean)
	cfg := s.eng.Config()
	cfg.Mode = session.ModeHU
	cfg.AdvertiseMDNS = s.defaultMDNS
	cfg.PhoneHost = clean
	cfg.PullIntervalMs = s.huPullIntervalMs
	if clean != "" {
		cfg.PhoneAddrPolicy = session.PolicyManualFirst
	} else {
		cfg.PhoneAddrPolicy = session.PolicyLearnFirst
		s.eng.ForgetPhones()
	}

	if _, err := s.eng.SetConfig(cfg); err != nil {
		s.sendClientError(c, "config_failed", oneLine(err.Error()))
		return
	}
	s.syncLoopbackFlag()

	// Non-empty phoneHost always starts/restarts HU immediately; empty "" clears
	// to auto-learn PolicyLearnFirst and restarts if it was already running.
	if clean != "" || wasRunning {
		if err := s.eng.Start(); err != nil {
			s.sendClientError(c, "connect_failed", oneLine(err.Error()))
		}
	}
	s.broadcastState(true)
}

func (s *Server) handleConfigCmd(c *Client, cmd ControlCommand) {
	var cleanHost string
	if cmd.PhoneHost != nil {
		var err error
		cleanHost, err = session.NormalizeHost("phoneHost", *cmd.PhoneHost)
		if err != nil {
			s.sendClientError(c, "invalid_host", oneLine(err.Error()))
			return
		}
	}
	if cmd.ProbePort != nil && (*cmd.ProbePort <= 0 || *cmd.ProbePort > 65535) {
		s.sendClientError(c, "invalid_port", "Probe port must be 1..65535")
		return
	}
	if cmd.MaxStreamMB != nil && (*cmd.MaxStreamMB < 0 || *cmd.MaxStreamMB > 100_000) {
		s.sendClientError(c, "invalid_limit", "Max stream MB must be 0..100000")
		return
	}

	var cleanDialBind string
	if cmd.DialBind != nil {
		rawBind := strings.TrimSpace(*cmd.DialBind)
		if rawBind != "" {
			var err error
			cleanDialBind, err = session.NormalizeHost("dialBindHost", rawBind)
			if err != nil {
				s.sendClientError(c, "invalid_nic", oneLine(err.Error()))
				return
			}
			if _, err := discovery.ResolveBindHost(cleanDialBind); err != nil {
				// Allow injected test interfaces when ListInterfaces override is used in unit tests.
				if s.opts.ListInterfaces == nil || !hasInterfaceMatch(s.listInterfaces(), cleanDialBind) {
					s.sendClientError(c, "invalid_nic", oneLine(err.Error()))
					return
				}
			}
		}
	}

	// Hot QR / Wi-Fi metadata updates: apply immediately under prefMu without
	// ever stopping or restarting the HU engine.
	if cmd.WifiSSID != nil || cmd.WifiPassword != nil {
		s.prefMu.Lock()
		if cmd.WifiSSID != nil {
			ssid := strings.TrimSpace(*cmd.WifiSSID)
			s.wifiSSID = ssid
			if ssid != "" {
				s.wifiSSIDSource = "manual"
			} else {
				s.wifiSSIDSource = "empty"
			}
		}
		if cmd.WifiPassword != nil {
			s.wifiPassword = *cmd.WifiPassword
		}
		s.prefMu.Unlock()
	}

	// If only Wi-Fi/QR metadata fields were sent, broadcast updated state right away.
	if cmd.PhoneHost == nil && cmd.DialBind == nil && cmd.ProbePort == nil && cmd.MaxStreamMB == nil && cmd.RecordStream == nil {
		s.broadcastState(true)
		return
	}

	cfg := s.eng.Config()
	wasRunning := s.eng.Running()
	netChanged := false
	startNow := false

	if cmd.ProbePort != nil && *cmd.ProbePort != cfg.ProbePort {
		cfg.ProbePort = *cmd.ProbePort
		netChanged = true
	}
	if cmd.DialBind != nil && cleanDialBind != cfg.DialBindHost {
		cfg.DialBindHost = cleanDialBind
		netChanged = true
	}
	clearedPhoneHost := false
	if cmd.PhoneHost != nil {
		s.setUserPhoneHost(cleanHost)
		if cleanHost != "" {
			if cfg.Mode != session.ModeHU || cfg.PhoneHost != cleanHost || cfg.PhoneAddrPolicy != session.PolicyManualFirst {
				netChanged = true
			}
			cfg.Mode = session.ModeHU
			cfg.AdvertiseMDNS = s.defaultMDNS
			cfg.PhoneHost = cleanHost
			cfg.PhoneAddrPolicy = session.PolicyManualFirst
			cfg.PullIntervalMs = s.huPullIntervalMs
			startNow = true
		} else {
			clearedPhoneHost = true
			if cfg.PhoneHost != "" || cfg.PhoneAddrPolicy != session.PolicyLearnFirst {
				netChanged = true
			}
			if _, hasLearned := s.eng.KnownPhone(); hasLearned {
				netChanged = true
			}
			cfg.PhoneHost = ""
			cfg.PhoneAddrPolicy = session.PolicyLearnFirst
		}
	}
	if cmd.MaxStreamMB != nil {
		cfg.MaxStreamMB = *cmd.MaxStreamMB
	}
	if cmd.RecordStream != nil {
		cfg.RecordStream = *cmd.RecordStream
	}

	if !wasRunning {
		if clearedPhoneHost {
			s.eng.ForgetPhones()
		}
		if _, err := s.eng.SetConfig(cfg); err != nil {
			s.sendClientError(c, "config_failed", oneLine(err.Error()))
			return
		}
		s.syncLoopbackFlag()
		if startNow {
			s.hub.ClearCache()
			if err := s.eng.Start(); err != nil {
				s.sendClientError(c, "start_failed", oneLine(err.Error()))
			}
		}
		s.broadcastState(true)
		return
	}

	if netChanged || startNow {
		_ = s.eng.Stop()
		s.hub.ClearCache()
		if clearedPhoneHost {
			s.eng.ForgetPhones()
		}
		if _, err := s.eng.SetConfig(cfg); err != nil {
			s.sendClientError(c, "config_failed", oneLine(err.Error()))
			return
		}
		s.syncLoopbackFlag()
		if err := s.eng.Start(); err != nil {
			s.sendClientError(c, "start_failed", oneLine(err.Error()))
		}
		s.broadcastState(true)
		return
	}

	// Running with no network parameter change: apply live without interrupting stream.
	if cmd.MaxStreamMB != nil {
		s.eng.SetMaxStreamMB(*cmd.MaxStreamMB)
	}
	if cmd.RecordStream != nil {
		if _, err := s.eng.SetRecording(*cmd.RecordStream); err != nil {
			s.sendClientError(c, "record_failed", oneLine(err.Error()))
		}
	}
	s.broadcastState(true)
}

func (s *Server) sendClientError(c *Client, code, message string) {
	raw, err := json.Marshal(ErrorMessage{
		Type:    "error",
		Code:    code,
		Message: oneLine(message),
	})
	if err == nil {
		c.SendText(raw)
	}
}

func (s *Server) onEngineSnapshot(snap session.Snapshot) {
	if s.hub.ClientCount() == 0 {
		return
	}
	s.broadcastStateForSnapshot(snap, false)
}

func (s *Server) broadcastState(force bool) {
	if s.hub.ClientCount() == 0 {
		return
	}
	s.broadcastStateForSnapshot(s.eng.Snapshot(), force)
}

func (s *Server) broadcastStateForSnapshot(snap session.Snapshot, force bool) {
	msg := s.buildStateMessage(snap)
	// Deduplicate rapid per-frame HU notifications: compare structural state
	// (excluding volatile recordedBytes which flows in 5Hz binary 0x02 metrics).
	keyMsg := msg
	keyMsg.RecordedBytes = 0
	keyRaw, err := json.Marshal(keyMsg)
	if err != nil {
		return
	}
	keyStr := string(keyRaw)

	s.stateMu.Lock()
	changed := force || keyStr != s.lastStateHash
	if changed {
		s.lastStateHash = keyStr
	}
	s.stateMu.Unlock()

	if !changed {
		return
	}

	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	s.hub.BroadcastText(raw)
}

func (s *Server) buildStateMessage(snap session.Snapshot) StateMessage {
	cfg := s.eng.Config()
	statusCode := deriveStatus(snap)
	mdnsActive := isMDNSActive(snap)
	probePort := snap.Ports.ProbeActual
	if probePort <= 0 {
		probePort = cfg.ProbePort
	}

	endpoints := s.listEndpoints(probePort)
	if endpoints == nil {
		endpoints = make([]EndpointInfo, 0)
	}
	interfaces := s.listInterfaces()
	if interfaces == nil {
		interfaces = make([]NetIfaceInfo, 0)
	}

	endpoint := primaryEndpoint(cfg.Mode, probePort, endpoints)
	capW, capH := s.eng.CaptureSize()

	serviceName := cfg.ServiceInstance
	if serviceName == "" {
		serviceName = protocol.ServiceInstance
	}

	phoneSource := string(snap.PhoneAddr.Source)
	if phoneSource == "" {
		phoneSource = string(session.AddrPending)
	}

	errText := snap.LastError
	if errText == "" && snap.HU != nil {
		errText = snap.HU.Error
	}
	if statusCode == StatusStreaming {
		errText = ""
	}

	phoneHostCfg := cfg.PhoneHost
	if cfg.Mode == session.ModeLoopback {
		phoneHostCfg = s.getUserPhoneHost()
	}

	s.prefMu.RLock()
	wifiSSID := s.wifiSSID
	wifiSSIDSource := s.wifiSSIDSource
	wifiPassword := s.wifiPassword
	wifiAuth := s.wifiAuth
	qrMAC := s.qrMAC
	qrSN := s.qrSN
	s.prefMu.RUnlock()

	// When DialBindHost is pinned in HU mode, reflect the chosen NIC's IP in endpoint
	// and its hardware MAC in qrMac / qrPayload.
	if cfg.Mode != session.ModeLoopback && cfg.DialBindHost != "" {
		if pinned, ok := findInterfaceMatch(interfaces, cfg.DialBindHost); ok {
			if pinned.IP != "" {
				endpoint = fmt.Sprintf("%s:%d", pinned.IP, probePort)
			}
			if pinned.MAC != "" {
				qrMAC = pinned.MAC
			}
		} else if target, err := discovery.ResolveBindHost(cfg.DialBindHost); err == nil && target.Pinned() {
			endpoint = fmt.Sprintf("%s:%d", target.Addr.String(), probePort)
		}
	}

	qrPayload := BuildOfficialQRPayload(wifiSSID, wifiPassword, wifiAuth, qrMAC, qrSN)

	return StateMessage{
		Type:            "state",
		Status:          StatusString(statusCode),
		Running:         snap.Running,
		Mode:            string(cfg.Mode),
		Recording:       s.eng.Recording(),
		RecordedBytes:   snap.Stats.StreamBytes,
		ServiceName:     serviceName,
		ServiceType:     protocol.ServiceType,
		MDNSActive:      mdnsActive,
		Endpoint:        endpoint,
		Endpoints:       endpoints,
		DialBind:        cfg.DialBindHost,
		Interfaces:      interfaces,
		ProbePort:       probePort,
		ProbeShifted:    snap.Ports.ProbeShifted,
		PhoneAddr:       snap.PhoneAddr.Effective,
		PhoneSource:     phoneSource,
		CaptureW:        capW,
		CaptureH:        capH,
		WifiSSID:        wifiSSID,
		WifiSSIDSource:  wifiSSIDSource,
		WifiPasswordSet: wifiPassword != "",
		QRMAC:           qrMAC,
		QRPayload:       qrPayload,
		Config: ConfigSummary{
			Mode:         string(cfg.Mode),
			ProbePort:    cfg.ProbePort,
			PhoneHost:    phoneHostCfg,
			DialBind:     cfg.DialBindHost,
			MaxStreamMB:  cfg.MaxStreamMB,
			RecordStream: cfg.RecordStream,
		},
		Error: oneLine(errText),
	}
}

func (s *Server) buildCompactMetrics(snap session.Snapshot) CompactMetrics {
	cfg := s.eng.Config()
	statusCode := deriveStatus(snap)
	var flags byte
	if snap.Running {
		flags |= MetricFlagRunning
	}
	if s.eng.Recording() {
		flags |= MetricFlagRecording
	}
	if snap.Ports.ProbeShifted {
		flags |= MetricFlagProbeShifted
	}
	if cfg.Mode == session.ModeLoopback {
		flags |= MetricFlagLoopback
	}
	if isMDNSActive(snap) {
		flags |= MetricFlagMDNSActive
	}

	capW, capH := s.eng.CaptureSize()
	probePort := snap.Ports.ProbeActual
	if probePort <= 0 {
		probePort = cfg.ProbePort
	}

	return CompactMetrics{
		Status:        statusCode,
		Flags:         flags,
		CaptureW:      clampU16(capW),
		CaptureH:      clampU16(capH),
		ProbePort:     clampU16(probePort),
		FPSx10:        clampU32(math.Round(snap.Stats.FPS * 10)),
		BitrateKbps:   clampU32(math.Round(snap.Stats.BitrateKbps)),
		FirstFrameMs:  clampU32(float64(snap.Stats.FirstFrameMs)),
		FramesTotal:   snap.Stats.Frames,
		BytesTotal:    snap.Stats.Bytes,
		RecordedBytes: snap.Stats.StreamBytes,
	}
}

func deriveStatus(snap session.Snapshot) byte {
	if !snap.Running {
		if snap.LastError != "" || (snap.HU != nil && snap.HU.Error != "") {
			return StatusError
		}
		return StatusIdle
	}
	if snap.HU == nil {
		return StatusListening
	}
	switch snap.HU.Phase {
	case "streaming":
		return StatusStreaming
	case "awaitProbe", "starting", "":
		return StatusListening
	case "failed":
		return StatusError
	case "stopped", "finished":
		return StatusIdle
	default:
		return StatusConnecting
	}
}

func isMDNSActive(snap session.Snapshot) bool {
	if !snap.Running || snap.HU == nil {
		return false
	}
	for _, step := range snap.HU.Steps {
		if step.Key == hu.StepMDNS && step.Status == obs.StepOK {
			return true
		}
	}
	return false
}

func primaryEndpoint(mode session.Mode, probePort int, endpoints []EndpointInfo) string {
	if mode == session.ModeLoopback {
		return fmt.Sprintf("127.0.0.1:%d", probePort)
	}
	for _, ep := range endpoints {
		if !ep.Tunnel && ep.IP != "" {
			return fmt.Sprintf("%s:%d", ep.IP, ep.Port)
		}
	}
	return fmt.Sprintf("127.0.0.1:%d", probePort)
}

func discoverLocalEndpoints(port int) []EndpointInfo {
	ifaces := discoverNetInterfaces()
	out := make([]EndpointInfo, 0, len(ifaces))
	for _, item := range ifaces {
		out = append(out, EndpointInfo{
			Iface:  item.Name,
			IP:     item.IP,
			Port:   port,
			Tunnel: item.Tunnel,
		})
	}
	return out
}

func discoverNetInterfaces() []NetIfaceInfo {
	ifaces, err := net.Interfaces()
	if err != nil {
		return make([]NetIfaceInfo, 0)
	}
	out := make([]NetIfaceInfo, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		mac := ""
		if isUsableMAC(iface.HardwareAddr) {
			mac = strings.ToUpper(iface.HardwareAddr.String())
		}
		virtualName := discovery.IsVirtualIface(iface.Name)
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLoopback() {
				continue
			}
			parsed, ok := netip.AddrFromSlice(ip)
			tunnel := virtualName || (ok && discovery.IsTunnelAddr(parsed))
			ones, _ := ipNet.Mask.Size()
			cidr := ip.String()
			if ones > 0 {
				cidr = fmt.Sprintf("%s/%d", ip.String(), ones)
			}
			out = append(out, NetIfaceInfo{
				Name:   iface.Name,
				IP:     ip.String(),
				CIDR:   cidr,
				MAC:    mac,
				Tunnel: tunnel,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ri := endpointRank(EndpointInfo{Iface: out[i].Name, IP: out[i].IP, Tunnel: out[i].Tunnel})
		rj := endpointRank(EndpointInfo{Iface: out[j].Name, IP: out[j].IP, Tunnel: out[j].Tunnel})
		if ri != rj {
			return ri < rj
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].IP < out[j].IP
	})
	return out
}

func findInterfaceMatch(ifaces []NetIfaceInfo, spec string) (NetIfaceInfo, bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return NetIfaceInfo{}, false
	}
	for _, item := range ifaces {
		if item.IP == spec || strings.EqualFold(item.Name, spec) {
			return item, true
		}
	}
	return NetIfaceInfo{}, false
}

func hasInterfaceMatch(ifaces []NetIfaceInfo, spec string) bool {
	_, ok := findInterfaceMatch(ifaces, spec)
	return ok
}

func endpointRank(ep EndpointInfo) int {
	if ep.Tunnel {
		return 100
	}
	name := strings.ToLower(ep.Iface)
	ip := net.ParseIP(ep.IP)
	isPrivate := ip != nil && ip.IsPrivate()
	isPrimaryNIC := strings.HasPrefix(name, "en") || strings.HasPrefix(name, "eth") ||
		strings.HasPrefix(name, "wl") || strings.HasPrefix(name, "wlan")
	switch {
	case isPrimaryNIC && isPrivate:
		return 0
	case isPrimaryNIC:
		return 10
	case isPrivate:
		return 20
	default:
		return 30
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

func clampU16(v int) uint16 {
	if v < 0 {
		return 0
	}
	if v > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(v)
}

func clampU32(v float64) uint32 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(v)
}
