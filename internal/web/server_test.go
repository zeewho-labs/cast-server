package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/media"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

func reserveFreePorts(t *testing.T, count int) []int {
	t.Helper()
	listeners := make([]net.Listener, 0, count)
	ports := make([]int, 0, count)
	for i := 0; i < count; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			for _, l := range listeners {
				_ = l.Close()
			}
			t.Fatalf("reserve free port: %v", err)
		}
		listeners = append(listeners, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	for _, ln := range listeners {
		_ = ln.Close()
	}
	return ports
}

func newTestServer(t *testing.T, configure func(*session.Config), opts Options) (*Server, *engine.Engine, *httptest.Server) {
	t.Helper()
	ports := reserveFreePorts(t, 4)

	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.PhoneHost = ""
	cfg.PhoneAddrPolicy = session.PolicyLearnFirst
	cfg.ProbeBindHost = "127.0.0.1"
	cfg.PhoneListenHost = "127.0.0.1"
	cfg.ProbePort = ports[0]
	cfg.PXCPort = ports[1]
	cfg.CtrlPort = ports[2]
	cfg.DataPort = ports[3]
	cfg.AdvertiseMDNS = false
	cfg.AutoProbeGateway = false
	cfg.PhoneProbeGateway = false
	cfg.AllowSelfProbe = true
	cfg.AutoReconnect = true
	cfg.ReconnectDelayMs = 200
	cfg.PullIntervalMs = 16
	cfg.RecordStream = false
	cfg.OutputDir = t.TempDir()
	cfg.LogLevel = "warn"
	if configure != nil {
		configure(&cfg)
	}

	eng := engine.New(obs.New("test"))
	if _, err := eng.SetConfig(cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if opts.MetricsPeriod == 0 {
		opts.MetricsPeriod = 50 * time.Millisecond
	}
	if opts.ListEndpoints == nil {
		opts.ListEndpoints = func(port int) []EndpointInfo {
			return []EndpointInfo{
				{Iface: "en1", IP: "192.168.1.10", Port: port, Tunnel: false},
				{Iface: "utun4", IP: "100.64.0.9", Port: port, Tunnel: true},
			}
		}
	}
	if opts.DetectSSID == nil {
		opts.DetectSSID = func(context.Context) (string, session.SSIDState) {
			return "", session.SSIDUnavailable
		}
	}

	srv := NewServer(eng, opts)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
		_ = eng.Stop()
	})
	return srv, eng, ts
}

func dialTestWS(t *testing.T, ts *httptest.Server, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	hdr := http.Header{}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	return websocket.DefaultDialer.Dial(wsURL, hdr)
}

func readNextState(t *testing.T, conn *websocket.Conn, timeout time.Duration, pred func(StateMessage) bool) StateMessage {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read WS message waiting for state: %v", err)
		}
		if mt != websocket.TextMessage {
			continue
		}
		var env struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(data, &env); err != nil || env.Type != "state" {
			continue
		}
		var st StateMessage
		if err := json.Unmarshal(data, &st); err != nil {
			t.Fatalf("unmarshal state: %v", err)
		}
		if pred == nil || pred(st) {
			return st
		}
	}
	t.Fatalf("timed out waiting for matching WS state message")
	return StateMessage{}
}

func readNextError(t *testing.T, conn *websocket.Conn, timeout time.Duration) ErrorMessage {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read WS message waiting for error: %v", err)
		}
		if mt != websocket.TextMessage {
			continue
		}
		var em ErrorMessage
		if err := json.Unmarshal(data, &em); err == nil && em.Type == "error" {
			return em
		}
	}
	t.Fatalf("timed out waiting for WS error message")
	return ErrorMessage{}
}

func TestBinaryProtocolEncodeDecode(t *testing.T) {
	// 0x01 Video AU
	payload := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84}
	flags := FlagIDR | FlagStreamReset | FlagLoopback
	rawAU := EncodeVideoAU(flags, 42, 1733720000123456, payload)
	if len(rawAU) != VideoHeaderSize+len(payload) {
		t.Fatalf("VideoAU len = %d, want %d", len(rawAU), VideoHeaderSize+len(payload))
	}
	hdr, gotPayload, err := DecodeVideoAU(rawAU)
	if err != nil {
		t.Fatalf("DecodeVideoAU: %v", err)
	}
	if hdr.Flags != flags || hdr.Seq != 42 || hdr.TsUs != 1733720000123456 {
		t.Fatalf("VideoAU header mismatch: %+v", hdr)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Fatalf("VideoAU payload mismatch")
	}

	// 0x02 Compact Metrics (48B exact)
	wantM := CompactMetrics{
		Status:        StatusStreaming,
		Flags:         MetricFlagRunning | MetricFlagRecording | MetricFlagProbeShifted | MetricFlagLoopback | MetricFlagMDNSActive,
		CaptureW:      1024,
		CaptureH:      592,
		ProbePort:     10931,
		FPSx10:        598,
		BitrateKbps:   4210,
		FirstFrameMs:  37,
		FramesTotal:   123456,
		BytesTotal:    987654321,
		RecordedBytes: 654321,
	}
	rawM := EncodeMetrics(wantM)
	if len(rawM) != MetricsMsgSize {
		t.Fatalf("Metrics len = %d, want %d", len(rawM), MetricsMsgSize)
	}
	gotM, err := DecodeMetrics(rawM)
	if err != nil {
		t.Fatalf("DecodeMetrics: %v", err)
	}
	if gotM != wantM {
		t.Fatalf("Metrics mismatch: got %+v, want %+v", gotM, wantM)
	}

	// 0x11 / 0x12 Ping / Pong (12B exact)
	rawPing := EncodePingPong(MsgPing, 7, 9988776655)
	if len(rawPing) != PingPongMsgSize {
		t.Fatalf("Ping len = %d, want %d", len(rawPing), PingPongMsgSize)
	}
	seq, ts, err := DecodePingPong(rawPing, MsgPing)
	if err != nil || seq != 7 || ts != 9988776655 {
		t.Fatalf("DecodePingPong: seq=%d ts=%d err=%v", seq, ts, err)
	}

	// 0x10 Touch (22B with timespan & 14B without timespan)
	wantEv := protocol.ScreenEvent{
		EventType:    protocol.TouchDown,
		X:            5000,
		Y:            7500,
		Slot:         1,
		KeyValue:     0,
		Timespan:     1733720000123,
		WithTimespan: true,
	}
	rawTouch := EncodeTouchFrame(wantEv)
	if len(rawTouch) != 22 {
		t.Fatalf("Touch 18B payload frame len = %d, want 22", len(rawTouch))
	}
	gotEv, err := DecodeTouchFrame(rawTouch)
	if err != nil || gotEv != wantEv {
		t.Fatalf("DecodeTouchFrame 22B: got=%+v err=%v", gotEv, err)
	}

	shortEv := protocol.ScreenEvent{EventType: protocol.TouchKey, KeyValue: 3}
	rawShort := EncodeTouchFrame(shortEv)
	if len(rawShort) != 14 {
		t.Fatalf("Touch 10B payload frame len = %d, want 14", len(rawShort))
	}
	gotShort, err := DecodeTouchFrame(rawShort)
	if err != nil || gotShort != shortEv {
		t.Fatalf("DecodeTouchFrame 14B: got=%+v err=%v", gotShort, err)
	}

	// Invalid coordinates and event type rejected
	badTouch := EncodeTouchFrame(protocol.ScreenEvent{EventType: protocol.TouchMove, X: 10001, Y: 500})
	if _, err := DecodeTouchFrame(badTouch); err == nil {
		t.Fatal("expected out-of-range X=10001 to be rejected")
	}
	badType := EncodeTouchFrame(protocol.ScreenEvent{EventType: 99, X: 100, Y: 100})
	if _, err := DecodeTouchFrame(badType); err == nil {
		t.Fatal("expected unknown eventType=99 to be rejected")
	}
}

func TestHubBackpressureIDRCacheAndSessionEpoch(t *testing.T) {
	hub := NewHub()

	sps := []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0xC0, 0x1F}
	pps := []byte{0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x3C, 0x80}
	idr := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x21}
	nonIDR := []byte{0x00, 0x00, 0x00, 0x01, 0x41, 0x9A, 0x22, 0x11}

	// Start epoch 1
	if ep := hub.BeginStream(); ep != 1 {
		t.Fatalf("epoch = %d, want 1", ep)
	}

	slow := NewClient(nil)
	hub.Register(slow)
	defer hub.Unregister(slow)

	// Send SPS, PPS, then IDR separately (like iOS VideoToolbox)
	hub.BroadcastFrame(sps, 1000, false, false)
	hub.BroadcastFrame(pps, 2000, false, false)
	hub.BroadcastFrame(idr, 3000, true, false)

	// First frame of epoch 1 MUST carry FlagStreamReset; subsequent ones must not.
	firstMsg := <-slow.videoCh
	h1, _, err := DecodeVideoAU(firstMsg.payload)
	if err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if h1.Flags&FlagStreamReset == 0 {
		t.Fatalf("first frame of epoch 1 missing FlagStreamReset: flags=0x%02x", h1.Flags)
	}
	secondMsg := <-slow.videoCh
	h2, _, _ := DecodeVideoAU(secondMsg.payload)
	if h2.Flags&FlagStreamReset != 0 {
		t.Fatalf("second frame should not set FlagStreamReset: flags=0x%02x", h2.Flags)
	}
	thirdMsg := <-slow.videoCh
	h3, _, _ := DecodeVideoAU(thirdMsg.payload)
	if h3.Flags&FlagIDR == 0 {
		t.Fatalf("third frame missing FlagIDR: flags=0x%02x", h3.Flags)
	}

	// Late-joining tab must immediately receive cached SPS + PPS + IDR with FlagIDR|FlagStreamReset.
	late := NewClient(nil)
	hub.Register(late)
	select {
	case cached := <-late.videoCh:
		hc, payload, err := DecodeVideoAU(cached.payload)
		if err != nil {
			t.Fatalf("decode cached IDR: %v", err)
		}
		if hc.Flags&(FlagIDR|FlagStreamReset) != (FlagIDR | FlagStreamReset) {
			t.Fatalf("cached IDR flags = 0x%02x, want IDR|StreamReset", hc.Flags)
		}
		nals := media.SplitNALs(payload)
		var sawSPS, sawPPS, sawIDR bool
		for _, n := range nals {
			if n.Type == media.NALSPS {
				sawSPS = true
			}
			if n.Type == media.NALPPS {
				sawPPS = true
			}
			if n.Type == media.NALSliceIDR {
				sawIDR = true
			}
		}
		if !sawSPS || !sawPPS || !sawIDR {
			t.Fatalf("cached instant-paint AU missing NALs: sps=%v pps=%v idr=%v", sawSPS, sawPPS, sawIDR)
		}
	default:
		t.Fatal("late-joining client did not receive cached IDR frame immediately")
	}
	hub.Unregister(late)

	// Backpressure: flood videoQueueCap+12 non-IDR frames into unread slow client — must never block and must drop excess.
	const overflowFrames = 12
	for i := 0; i < videoQueueCap+overflowFrames; i++ {
		hub.BroadcastFrame(nonIDR, int64(4000+i*1000), false, false)
	}
	if len(slow.videoCh) != videoQueueCap {
		t.Fatalf("slow queue len = %d, want %d", len(slow.videoCh), videoQueueCap)
	}
	if slow.DroppedFrames() != overflowFrames {
		t.Fatalf("slow dropped = %d, want %d", slow.DroppedFrames(), overflowFrames)
	}

	// Once a P-frame was dropped, even if one slot frees up, further non-IDR frames
	// of the broken GOP must be skipped until a fresh IDR restores reference state.
	<-slow.videoCh
	hub.BroadcastFrame(nonIDR, 88888, false, false)
	if len(slow.videoCh) != videoQueueCap-1 {
		t.Fatalf("broken GOP P-frame should be skipped while waiting for IDR, queue len = %d", len(slow.videoCh))
	}
	if slow.DroppedFrames() != overflowFrames+1 {
		t.Fatalf("slow dropped = %d, want %d", slow.DroppedFrames(), overflowFrames+1)
	}

	// Sending a fresh IDR must drain stale queued frames and deliver a self-contained
	// recovery IDR carrying FlagIDR | FlagStreamReset.
	hub.BroadcastFrame(idr, 99999, true, false)
	if len(slow.videoCh) != 1 {
		t.Fatalf("after IDR drain queue len = %d, want 1", len(slow.videoCh))
	}
	fresh := <-slow.videoCh
	hf, _, _ := DecodeVideoAU(fresh.payload)
	if hf.TsUs != 99999 || hf.Flags&(FlagIDR|FlagStreamReset) != (FlagIDR|FlagStreamReset) {
		t.Fatalf("expected fresh recovery IDR ts=99999 with IDR|StreamReset, got %+v", hf)
	}

	// ClearCache on stop/reset must prevent new tabs from receiving dead-session IDR.
	hub.ClearCache()
	afterStop := NewClient(nil)
	hub.Register(afterStop)
	select {
	case unexpected := <-afterStop.videoCh:
		t.Fatalf("expected no cached IDR after ClearCache, got %dB", len(unexpected.payload))
	default:
	}
	hub.Unregister(afterStop)

	// Epoch 2 (lock-screen reconnect) sets FlagStreamReset again on its first frame.
	if ep := hub.BeginStream(); ep != 2 {
		t.Fatalf("epoch = %d, want 2", ep)
	}
	hub.BroadcastFrame(idr, 200000, true, true)
	ep2 := <-slow.videoCh
	hEp2, _, _ := DecodeVideoAU(ep2.payload)
	if hEp2.Flags&(FlagIDR|FlagStreamReset|FlagLoopback) != (FlagIDR | FlagStreamReset | FlagLoopback) {
		t.Fatalf("epoch 2 first frame flags = 0x%02x, want IDR|StreamReset|Loopback", hEp2.Flags)
	}
}

func TestHTTPHealthMetricsStandbyCORSAndStaticWasm(t *testing.T) {
	staticDir := t.TempDir()
	wasmBytes := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	if err := os.WriteFile(filepath.Join(staticDir, "cast-core.wasm"), wasmBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><title>ZEEHO Cast</title>"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, ts := newTestServer(t, nil, Options{StaticDir: staticDir})

	// 1. CORS + Private Network Access preflight from GitHub Pages origin
	ghOrigin := "https://zeewho-labs.github.io"
	req, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/metrics", nil)
	req.Header.Set("Origin", ghOrigin)
	req.Header.Set("Access-Control-Request-Private-Network", "true")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("OPTIONS /api/metrics: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != ghOrigin {
		t.Fatalf("ACAO = %q, want %q", got, ghOrigin)
	}
	if got := resp.Header.Get("Access-Control-Allow-Private-Network"); got != "true" {
		t.Fatalf("ACAPN = %q, want true", got)
	}

	// Disallowed origin rejected on preflight
	badReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/health", nil)
	badReq.Header.Set("Origin", "https://evil.example.com")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("OPTIONS bad origin: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad origin OPTIONS status = %d, want 403", badResp.StatusCode)
	}

	// 2. GET /api/health
	hReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/health", nil)
	hReq.Header.Set("Origin", ghOrigin)
	hResp, err := http.DefaultClient.Do(hReq)
	if err != nil {
		t.Fatalf("GET /api/health: %v", err)
	}
	defer hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		t.Fatalf("/api/health status = %d", hResp.StatusCode)
	}
	if hResp.Header.Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatal("missing Access-Control-Allow-Private-Network on /api/health")
	}
	var health HealthResponse
	if err := json.NewDecoder(hResp.Body).Decode(&health); err != nil {
		t.Fatalf("decode /api/health: %v", err)
	}
	if !health.OK || health.ServiceName != "EasyConn" || health.ServiceType != "_EasyConn._tcp" {
		t.Fatalf("unexpected health: %+v", health)
	}
	if !strings.HasPrefix(health.Endpoint, "192.168.1.10:") {
		t.Fatalf("expected non-tunnel primary endpoint 192.168.1.10:*, got %q", health.Endpoint)
	}

	// 3. GET /api/metrics — verify every required field key from #10 exists
	mResp, err := http.Get(ts.URL + "/api/metrics")
	if err != nil {
		t.Fatalf("GET /api/metrics: %v", err)
	}
	defer mResp.Body.Close()
	bodyBytes, _ := io.ReadAll(mResp.Body)
	var rawMap map[string]any
	if err := json.Unmarshal(bodyBytes, &rawMap); err != nil {
		t.Fatalf("unmarshal /api/metrics: %v", err)
	}
	requiredKeys := []string{
		"status", "phase", "mode", "running", "mdnsActive", "serviceName",
		"endpoint", "phoneAddr", "phoneSource", "captureW", "captureH",
		"frames", "bytes", "idrCount", "spsCount", "ppsCount", "fps",
		"bitrateKbps", "firstFrameMs", "emptyResponses", "timeouts",
		"pulls", "wsClients", "sessionEpoch", "lastError",
	}
	for _, k := range requiredKeys {
		if _, ok := rawMap[k]; !ok {
			t.Fatalf("/api/metrics missing required key %q in %s", k, string(bodyBytes))
		}
	}

	// 4. GET /api/standby.h264
	sResp, err := http.Get(ts.URL + "/api/standby.h264")
	if err != nil {
		t.Fatalf("GET /api/standby.h264: %v", err)
	}
	defer sResp.Body.Close()
	standbyBytes, _ := io.ReadAll(sResp.Body)
	if !bytes.Equal(standbyBytes, media.StandbyStream()) {
		t.Fatalf("/api/standby.h264 mismatch: len=%d want=%d", len(standbyBytes), len(media.StandbyStream()))
	}

	// 5. Static .wasm served with application/wasm
	wResp, err := http.Get(ts.URL + "/cast-core.wasm")
	if err != nil {
		t.Fatalf("GET /cast-core.wasm: %v", err)
	}
	defer wResp.Body.Close()
	if ct := wResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/wasm") {
		t.Fatalf("/cast-core.wasm Content-Type = %q, want application/wasm", ct)
	}
}

func TestWSCheckOrigin(t *testing.T) {
	_, _, ts := newTestServer(t, nil, Options{})

	allowed := []string{
		"",
		"http://localhost:5173",
		"http://127.0.0.1:8080",
		"http://[::1]:5173",
		"https://zeewho-labs.github.io",
		ts.URL, // same-origin
	}
	for _, orig := range allowed {
		conn, _, err := dialTestWS(t, ts, orig)
		if err != nil {
			t.Fatalf("origin %q should be allowed, got err=%v", orig, err)
		}
		_ = conn.Close()
	}

	disallowed := []string{
		"https://evil.example.com",
		"http://zeewho-labs.github.io", // non-HTTPS github.io rejected
	}
	for _, orig := range disallowed {
		conn, resp, err := dialTestWS(t, ts, orig)
		if err == nil {
			_ = conn.Close()
			t.Fatalf("origin %q should be rejected", orig)
		}
		if resp != nil && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("origin %q rejected with status %d, want 403", orig, resp.StatusCode)
		}
	}
}

func TestWSCommandsPingConnectConfigAndLoopbackStream(t *testing.T) {
	_, eng, ts := newTestServer(t, func(cfg *session.Config) {
		// Verify AllowSelfProbe defaults to false in session.DefaultConfig()
		if session.DefaultConfig().AllowSelfProbe {
			t.Fatal("session.DefaultConfig().AllowSelfProbe must remain false")
		}
		cfg.AllowSelfProbe = true
		cfg.AdvertiseMDNS = false
	}, Options{})

	conn, _, err := dialTestWS(t, ts, "https://zeewho-labs.github.io")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()

	// Initial state arrives on connect
	initState := readNextState(t, conn, 2*time.Second, nil)
	if initState.Mode != "hu" || initState.Running || initState.ServiceName != "EasyConn" {
		t.Fatalf("unexpected initial state: %+v", initState)
	}
	if !strings.HasPrefix(initState.Endpoint, "192.168.1.10:") || len(initState.Endpoints) != 2 {
		t.Fatalf("unexpected endpoints in initial state: endpoint=%q endpoints=%+v", initState.Endpoint, initState.Endpoints)
	}

	// 1. Binary 0x11 Ping -> 0x12 Pong exact echo
	ping := EncodePingPong(MsgPing, 123, 1733720123456)
	if err := conn.WriteMessage(websocket.BinaryMessage, ping); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	gotPong := false
	for !gotPong && time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read pong: %v", err)
		}
		if mt == websocket.BinaryMessage && len(data) == PingPongMsgSize && data[1] == MsgPong {
			seq, tsUs, err := DecodePingPong(data, MsgPong)
			if err != nil || seq != 123 || tsUs != 1733720123456 {
				t.Fatalf("pong mismatch: seq=%d ts=%d err=%v", seq, tsUs, err)
			}
			gotPong = true
		}
	}
	if !gotPong {
		t.Fatal("did not receive binary 0x12 pong")
	}

	// 2. Invalid connect host returns one-line error JSON without mutating config
	if err := conn.WriteJSON(map[string]any{"cmd": "connect", "phoneHost": "192.168.1.25:10922"}); err != nil {
		t.Fatal(err)
	}
	errMsg := readNextError(t, conn, 2*time.Second)
	if errMsg.Code != "invalid_host" || errMsg.Message == "" || strings.Contains(errMsg.Message, "\n") {
		t.Fatalf("unexpected error msg for invalid host: %+v", errMsg)
	}

	// 3. Connect with explicit phoneHost -> ModeHU + PolicyManualFirst + starts HU immediately
	if err := conn.WriteJSON(map[string]any{"cmd": "connect", "phoneHost": "192.0.2.55"}); err != nil {
		t.Fatal(err)
	}
	connState := readNextState(t, conn, 3*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "hu" && st.Config.PhoneHost == "192.0.2.55"
	})
	if connState.PhoneSource != "manual" || connState.PhoneAddr != "192.0.2.55" {
		t.Fatalf("expected manual phoneAddr 192.0.2.55, got addr=%q source=%q", connState.PhoneAddr, connState.PhoneSource)
	}
	if gotPolicy := eng.Config().PhoneAddrPolicy; gotPolicy != session.PolicyManualFirst {
		t.Fatalf("PhoneAddrPolicy = %s, want %s", gotPolicy, session.PolicyManualFirst)
	}

	// 4. Connect with empty phoneHost "" -> restores PolicyLearnFirst
	if err := conn.WriteJSON(map[string]any{"cmd": "connect", "phoneHost": ""}); err != nil {
		t.Fatal(err)
	}
	autoState := readNextState(t, conn, 3*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "hu" && st.Config.PhoneHost == ""
	})
	if autoState.PhoneSource != "pending" {
		t.Fatalf("expected pending after clearing phoneHost, got %q", autoState.PhoneSource)
	}
	if gotPolicy := eng.Config().PhoneAddrPolicy; gotPolicy != session.PolicyLearnFirst {
		t.Fatalf("PhoneAddrPolicy = %s, want %s", gotPolicy, session.PolicyLearnFirst)
	}

	// 5. Switch to Loopback mode -> streams real H.264 0x01 frames + 0x02 metrics + live record toggle + 0x10 touch!
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "loopback"}); err != nil {
		t.Fatal(err)
	}
	lbState := readNextState(t, conn, 5*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "loopback" && st.Status == "streaming"
	})
	if lbState.Endpoint != "127.0.0.1:"+itoa(lbState.ProbePort) {
		t.Fatalf("loopback endpoint = %q, want 127.0.0.1:%d", lbState.Endpoint, lbState.ProbePort)
	}
	lbCfg := eng.Config()
	if lbCfg.AdvertiseMDNS || lbCfg.PullIntervalMs != 16 || lbCfg.PhoneHost != "127.0.0.1" {
		t.Fatalf("loopback config wrong: mdns=%v pull=%d phoneHost=%q", lbCfg.AdvertiseMDNS, lbCfg.PullIntervalMs, lbCfg.PhoneHost)
	}

	// Verify we receive at least one binary 0x01 Video AU (with FlagLoopback) and one binary 0x02 Metrics
	var sawVideo, sawMetrics bool
	streamDeadline := time.Now().Add(4 * time.Second)
	for (!sawVideo || !sawMetrics) && time.Now().Before(streamDeadline) {
		_ = conn.SetReadDeadline(streamDeadline)
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("reading loopback stream: %v", err)
		}
		if mt != websocket.BinaryMessage || len(data) < 2 {
			continue
		}
		switch data[1] {
		case MsgVideoAU:
			hdr, payload, err := DecodeVideoAU(data)
			if err != nil {
				t.Fatalf("DecodeVideoAU: %v", err)
			}
			if hdr.Flags&FlagLoopback == 0 || !media.IsAnnexB(payload) {
				t.Fatalf("unexpected loopback VideoAU: flags=0x%02x len=%d", hdr.Flags, len(payload))
			}
			sawVideo = true
		case MsgMetrics:
			m, err := DecodeMetrics(data)
			if err != nil {
				t.Fatalf("DecodeMetrics: %v", err)
			}
			if m.Flags&MetricFlagRunning == 0 || m.Flags&MetricFlagLoopback == 0 {
				t.Fatalf("unexpected loopback metrics flags: 0x%02x", m.Flags)
			}
			sawMetrics = true
		}
	}
	if !sawVideo || !sawMetrics {
		t.Fatalf("loopback stream incomplete: sawVideo=%v sawMetrics=%v", sawVideo, sawMetrics)
	}

	// 6. Send 22B Binary 0x10 Touch during active loopback streaming + verify malformed touch returns error
	touchFrame := EncodeTouchFrame(protocol.ScreenEvent{
		EventType:    protocol.TouchDown,
		X:            5000,
		Y:            5000,
		Slot:         0,
		Timespan:     uint64(time.Now().UnixMilli()),
		WithTimespan: true,
	})
	if err := conn.WriteMessage(websocket.BinaryMessage, touchFrame); err != nil {
		t.Fatalf("write 0x10 touch: %v", err)
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{WireMagic, MsgTouch, 0, 5, 1, 2, 3, 4, 5}); err != nil {
		t.Fatalf("write malformed touch: %v", err)
	}
	badTouchErr := readNextError(t, conn, 2*time.Second)
	if badTouchErr.Code != "invalid_touch" {
		t.Fatalf("expected invalid_touch error, got %+v", badTouchErr)
	}

	// 7. Live record toggle ON -> OFF without dropping session
	if err := conn.WriteJSON(map[string]any{"cmd": "record", "enabled": true}); err != nil {
		t.Fatal(err)
	}
	recOn := readNextState(t, conn, 3*time.Second, func(st StateMessage) bool {
		return st.Recording && st.Running && st.Status == "streaming"
	})
	if !recOn.Recording {
		t.Fatal("expected recording=true")
	}
	time.Sleep(100 * time.Millisecond)
	if err := conn.WriteJSON(map[string]any{"cmd": "record", "enabled": false}); err != nil {
		t.Fatal(err)
	}
	recOff := readNextState(t, conn, 3*time.Second, func(st StateMessage) bool {
		return !st.Recording && st.Running
	})
	if recOff.RecordedBytes == 0 {
		t.Fatalf("expected recordedBytes > 0 after live recording, got %d", recOff.RecordedBytes)
	}

	// 8. Check /api/metrics reflects active loopback streaming frames + wsClients + sessionEpoch >= 1
	mResp, err := http.Get(ts.URL + "/api/metrics")
	if err != nil {
		t.Fatalf("GET /api/metrics during stream: %v", err)
	}
	var m MetricsResponse
	_ = json.NewDecoder(mResp.Body).Decode(&m)
	_ = mResp.Body.Close()
	if m.Frames == 0 || m.WSClients < 1 || m.SessionEpoch < 1 {
		t.Fatalf("unexpected live /api/metrics: frames=%d wsClients=%d epoch=%d", m.Frames, m.WSClients, m.SessionEpoch)
	}

	// 9. Config partial patch while running (maxStreamMb live update without dropping stream)
	if err := conn.WriteJSON(map[string]any{"cmd": "config", "maxStreamMb": 256}); err != nil {
		t.Fatal(err)
	}
	cfgState := readNextState(t, conn, 3*time.Second, func(st StateMessage) bool {
		return st.Config.MaxStreamMB == 256
	})
	if !cfgState.Running || cfgState.Mode != "loopback" {
		t.Fatalf("non-network config patch should not drop session: %+v", cfgState)
	}

	// 10. Stop command cleanly stops engine and clears cache
	if err := conn.WriteJSON(map[string]any{"cmd": "stop"}); err != nil {
		t.Fatal(err)
	}
	stopped := readNextState(t, conn, 3*time.Second, func(st StateMessage) bool {
		return !st.Running && st.Status == "idle"
	})
	if stopped.Running {
		t.Fatal("expected engine stopped")
	}
}

func TestModeSwitchRestoresMDNSAndUserPhoneHost(t *testing.T) {
	_, eng, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.Mode = session.ModeHU
		cfg.AdvertiseMDNS = true
		cfg.PhoneHost = "192.0.2.88"
		cfg.PhoneAddrPolicy = session.PolicyManualFirst
	}, Options{})

	conn, _, err := dialTestWS(t, ts, "")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()
	_ = readNextState(t, conn, 2*time.Second, nil)

	// Switch HU -> Loopback (stopped, no network sockets opened)
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "loopback"}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 2*time.Second, func(st StateMessage) bool { return st.Mode == "loopback" })
	if eng.Config().AdvertiseMDNS || eng.Config().PhoneHost != "127.0.0.1" || eng.Config().PullIntervalMs != 16 {
		t.Fatalf("loopback config mismatch: %+v", eng.Config())
	}

	// Switch Loopback -> HU restores AdvertiseMDNS=true and user phoneHost + PolicyManualFirst
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "hu"}); err != nil {
		t.Fatal(err)
	}
	huState := readNextState(t, conn, 2*time.Second, func(st StateMessage) bool { return st.Mode == "hu" })
	if !eng.Config().AdvertiseMDNS || eng.Config().PhoneHost != "192.0.2.88" || eng.Config().PhoneAddrPolicy != session.PolicyManualFirst {
		t.Fatalf("restored HU config mismatch: mdns=%v host=%q policy=%s",
			eng.Config().AdvertiseMDNS, eng.Config().PhoneHost, eng.Config().PhoneAddrPolicy)
	}
	if huState.Config.PhoneHost != "192.0.2.88" {
		t.Fatalf("state config phoneHost = %q, want 192.0.2.88", huState.Config.PhoneHost)
	}
}

func TestStreamingClearsStaleHUErrorAndSameModeReplaysKey(t *testing.T) {
	srv, _, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.Mode = session.ModeHU
		cfg.AdvertiseMDNS = false
	}, Options{})

	// 1. Stale snap.HU.Error must be suppressed in StateMessage once streaming.
	st := srv.buildStateMessage(session.Snapshot{
		Running: true,
		Mode:    session.ModeHU,
		HU: &session.RoleState{
			Role:    "hu",
			Running: true,
			Phase:   "streaming",
			Error:   "previous dial timeout",
		},
	})
	if st.Status != "streaming" || st.Error != "" {
		t.Fatalf("streaming state should clear stale HU error: status=%q error=%q", st.Status, st.Error)
	}

	// 2. Same-mode switch (e.g. Demo -> already-active HU) replays cached SPS/PPS+IDR immediately.
	standby := media.StandbyStream()
	srv.Hub().BeginStream()
	srv.Hub().BroadcastFrame(standby, 123456, true, false)

	conn, _, err := dialTestWS(t, ts, "")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()

	// Drain initial state + initial cached IDR sent on Register.
	_ = readNextState(t, conn, 2*time.Second, nil)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	mt, data, err := conn.ReadMessage()
	if err != nil || mt != websocket.BinaryMessage || len(data) < VideoHeaderSize || data[1] != MsgVideoAU {
		t.Fatalf("expected initial cached IDR on connect, got mt=%d len=%d err=%v", mt, len(data), err)
	}

	// Now send same-mode {"cmd":"mode","mode":"hu"} (simulating return from Demo).
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "hu"}); err != nil {
		t.Fatal(err)
	}
	var replayed bool
	deadline := time.Now().Add(2 * time.Second)
	for !replayed && time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for replayed IDR: %v", err)
		}
		if mt == websocket.BinaryMessage && len(data) >= VideoHeaderSize && data[1] == MsgVideoAU {
			hdr, _, err := DecodeVideoAU(data)
			if err != nil {
				t.Fatalf("DecodeVideoAU: %v", err)
			}
			if hdr.Flags&(FlagIDR|FlagStreamReset) == (FlagIDR | FlagStreamReset) {
				replayed = true
			}
		}
	}
	if !replayed {
		t.Fatal("same-mode switch did not replay cached IDR frame")
	}
}

func TestLoopbackToHUAndClearPhoneHostForgetLearnedPhones(t *testing.T) {
	_, eng, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.Mode = session.ModeHU
		cfg.PullIntervalMs = 4
		cfg.AdvertiseMDNS = false
	}, Options{})

	conn, _, err := dialTestWS(t, ts, "")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()
	_ = readNextState(t, conn, 2*time.Second, nil)

	// 1. Run Loopback until streaming so embedded phone probes and learns 127.0.0.1.
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "loopback"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{"cmd": "start"}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 5*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "loopback" && st.Status == "streaming"
	})
	if known, ok := eng.KnownPhone(); !ok || known.IP != "127.0.0.1" {
		t.Fatalf("expected loopback to learn 127.0.0.1, got known=%+v ok=%v", known, ok)
	}

	// 2. Switching Loopback -> HU must forget 127.0.0.1 and restore HU PullIntervalMs (4ms).
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "hu"}); err != nil {
		t.Fatal(err)
	}
	huState := readNextState(t, conn, 4*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "hu"
	})
	if known, ok := eng.KnownPhone(); ok {
		t.Fatalf("Loopback -> HU left stale learned phone %+v", known)
	}
	if huState.PhoneAddr != "" || huState.PhoneSource != "pending" {
		t.Fatalf("expected pending HU state after Loopback -> HU, got addr=%q source=%q",
			huState.PhoneAddr, huState.PhoneSource)
	}
	if gotPull := eng.Config().PullIntervalMs; gotPull != 4 {
		t.Fatalf("restored HU PullIntervalMs = %d, want 4", gotPull)
	}

	// 3. Verify explicit connect("") forgets any learned phone.
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "loopback"}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 5*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "loopback" && st.Status == "streaming"
	})
	if _, ok := eng.KnownPhone(); !ok {
		t.Fatal("expected 127.0.0.1 learned in second loopback run")
	}
	if err := conn.WriteJSON(map[string]any{"cmd": "connect", "phoneHost": ""}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 4*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "hu" && st.PhoneSource == "pending"
	})
	if known, ok := eng.KnownPhone(); ok {
		t.Fatalf("connect(\"\") left stale learned phone %+v", known)
	}

	// 4. Verify explicit config({phoneHost: ""}) also forgets any learned phone.
	if err := conn.WriteJSON(map[string]any{"cmd": "mode", "mode": "loopback"}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 5*time.Second, func(st StateMessage) bool {
		return st.Running && st.Mode == "loopback" && st.Status == "streaming"
	})
	if _, ok := eng.KnownPhone(); !ok {
		t.Fatal("expected 127.0.0.1 learned in third loopback run")
	}
	if err := conn.WriteJSON(map[string]any{"cmd": "stop"}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 3*time.Second, func(st StateMessage) bool { return !st.Running })
	if err := conn.WriteJSON(map[string]any{"cmd": "config", "phoneHost": ""}); err != nil {
		t.Fatal(err)
	}
	_ = readNextState(t, conn, 3*time.Second, func(st StateMessage) bool { return st.Config.PhoneHost == "" })
	if known, ok := eng.KnownPhone(); ok {
		t.Fatalf("config(phoneHost=\"\") left stale learned phone %+v", known)
	}
}

func TestLoopbackDeadlinePacingReaches60FPS(t *testing.T) {
	_, eng, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.Mode = session.ModeLoopback
		cfg.PhoneHost = "127.0.0.1"
		cfg.PhoneProbeHost = "127.0.0.1"
		cfg.PullIntervalMs = 16
		cfg.AdvertiseMDNS = false
	}, Options{})

	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start: %v", err)
	}

	// Wait until streaming starts.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if eng.Snapshot().Stats.Frames >= 5 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	startFrames := eng.Snapshot().Stats.Frames
	if startFrames < 5 {
		t.Fatalf("loopback did not start streaming (frames=%d)", startFrames)
	}

	t0 := time.Now()
	time.Sleep(500 * time.Millisecond)
	elapsed := time.Since(t0).Seconds()
	endFrames := eng.Snapshot().Stats.Frames
	fps := float64(endFrames-startFrames) / elapsed

	// Keep ts referenced and verify deadline pacing yields ~60fps (well above old 53fps).
	if ts.URL == "" {
		t.Fatal("empty test server URL")
	}
	if fps < 56.0 {
		t.Fatalf("deadline-paced loopback FPS = %.2f (frames=%d over %.3fs), want >= 56.0 fps",
			fps, endFrames-startFrames, elapsed)
	}
}

func TestQRWifiHotConfigAndMetricsSecurityHygiene(t *testing.T) {
	_, eng, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.Mode = session.ModeHU
		cfg.AdvertiseMDNS = false
	}, Options{
		QRMAC: "aa:bb:cc:dd:ee:ff",
		DetectSSID: func(context.Context) (string, session.SSIDState) {
			return "AutoOffice", session.SSIDOther
		},
	})

	if err := eng.Start(); err != nil {
		t.Fatalf("eng.Start: %v", err)
	}
	startedAt := eng.Snapshot().StartedAt
	if startedAt == 0 {
		t.Fatal("expected non-zero StartedAt")
	}

	conn, _, err := dialTestWS(t, ts, "")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()

	// 1. Auto-detected OS SSID arrives with default 00000000 password placeholder.
	autoSt := readNextState(t, conn, 2*time.Second, func(st StateMessage) bool {
		return st.WifiSSID == "AutoOffice"
	})
	if autoSt.WifiSSIDSource != "auto" || autoSt.WifiPasswordSet || autoSt.QRMAC != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("unexpected auto QR state: ssid=%q src=%q passSet=%v mac=%q",
			autoSt.WifiSSID, autoSt.WifiSSIDSource, autoSt.WifiPasswordSet, autoSt.QRMAC)
	}
	wantAutoQR := "https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=ZEEHO-CAST&action=9&ssid=AutoOffice&pwd=00000000&auth=wpa2-psk&mac=AA%3ABB%3ACC%3ADD%3AEE%3AFF&name=AutoOffice"
	if autoSt.QRPayload != wantAutoQR {
		t.Fatalf("auto qrPayload mismatch:\n  got:  %s\n  want: %s", autoSt.QRPayload, wantAutoQR)
	}

	// 2. Hot update wifiSsid + wifiPassword while HU is running -> must NOT restart HU.
	const secretPass = "test+pass#1"
	if err := conn.WriteJSON(map[string]any{
		"cmd":          "config",
		"wifiSsid":     "ZEEHO-DEV",
		"wifiPassword": secretPass,
	}); err != nil {
		t.Fatal(err)
	}
	hotSt := readNextState(t, conn, 2*time.Second, func(st StateMessage) bool {
		return st.WifiSSID == "ZEEHO-DEV" && st.WifiPasswordSet
	})
	if hotSt.WifiSSIDSource != "manual" || !hotSt.Running {
		t.Fatalf("unexpected hot QR state: %+v", hotSt)
	}
	wantHotQR := "https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=ZEEHO-CAST&action=9&ssid=ZEEHO-DEV&pwd=test%2Bpass%231&auth=wpa2-psk&mac=AA%3ABB%3ACC%3ADD%3AEE%3AFF&name=ZEEHO-DEV"
	if hotSt.QRPayload != wantHotQR {
		t.Fatalf("hot qrPayload mismatch:\n  got:  %s\n  want: %s", hotSt.QRPayload, wantHotQR)
	}
	if !eng.Running() || eng.Snapshot().StartedAt != startedAt {
		t.Fatalf("hot wifiSsid/wifiPassword config restarted HU! before=%d after=%d running=%v",
			startedAt, eng.Snapshot().StartedAt, eng.Running())
	}

	// 3. Security hygiene: /api/metrics exposes wifiSsid, wifiSsidSource, qrReady ONLY (no qrPayload / password).
	mResp, err := http.Get(ts.URL + "/api/metrics")
	if err != nil {
		t.Fatalf("GET /api/metrics: %v", err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	_ = mResp.Body.Close()
	mStr := string(mBody)
	for _, forbidden := range []string{"qrPayload", "wifiPassword", secretPass, "test%2Bpass%231"} {
		if strings.Contains(mStr, forbidden) {
			t.Fatalf("/api/metrics leaked forbidden token %q: %s", forbidden, mStr)
		}
	}
	var m MetricsResponse
	if err := json.Unmarshal(mBody, &m); err != nil {
		t.Fatalf("unmarshal /api/metrics: %v", err)
	}
	if m.WifiSSID != "ZEEHO-DEV" || m.WifiSSIDSource != "manual" || !m.QRReady {
		t.Fatalf("unexpected /api/metrics QR fields: ssid=%q src=%q ready=%v", m.WifiSSID, m.WifiSSIDSource, m.QRReady)
	}

	hResp, err := http.Get(ts.URL + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health: %v", err)
	}
	hBody, _ := io.ReadAll(hResp.Body)
	_ = hResp.Body.Close()
	for _, forbidden := range []string{"qrPayload", "wifiPassword", secretPass} {
		if strings.Contains(string(hBody), forbidden) {
			t.Fatalf("/api/health leaked forbidden token %q: %s", forbidden, string(hBody))
		}
	}

	// 4. Clearing wifiSsid + wifiPassword hot clears qrPayload & qrReady without restarting HU.
	if err := conn.WriteJSON(map[string]any{
		"cmd":          "config",
		"wifiSsid":     "",
		"wifiPassword": "",
	}); err != nil {
		t.Fatal(err)
	}
	clearedSt := readNextState(t, conn, 2*time.Second, func(st StateMessage) bool {
		return st.WifiSSID == "" && st.WifiSSIDSource == "empty"
	})
	if clearedSt.QRPayload != "" || clearedSt.WifiPasswordSet {
		t.Fatalf("cleared QR state still populated: payload=%q passSet=%v", clearedSt.QRPayload, clearedSt.WifiPasswordSet)
	}
	if eng.Snapshot().StartedAt != startedAt {
		t.Fatalf("clearing wifiSsid restarted HU! before=%d after=%d", startedAt, eng.Snapshot().StartedAt)
	}
}

func TestNICSelectionDialBindUpdatesEndpointAndQRMAC(t *testing.T) {
	mockIfaces := []NetIfaceInfo{
		{Name: "WLAN", IP: "192.168.17.10", CIDR: "192.168.17.10/24", MAC: "11:22:33:44:55:66", Tunnel: false},
		{Name: "Ethernet 2", IP: "10.0.0.5", CIDR: "10.0.0.5/24", MAC: "AA:BB:CC:DD:EE:02", Tunnel: false},
		{Name: "Meta", IP: "198.18.0.1", CIDR: "198.18.0.1/15", MAC: "00:FF:11:22:33:44", Tunnel: true},
	}

	_, eng, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.Mode = session.ModeHU
		cfg.AdvertiseMDNS = false
	}, Options{
		WifiSSID:       "TestWiFi",
		QRMAC:          "02:00:00:00:00:01",
		ListInterfaces: func() []NetIfaceInfo { return mockIfaces },
	})

	conn, _, err := dialTestWS(t, ts, "")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()

	initSt := readNextState(t, conn, 2*time.Second, nil)
	if len(initSt.Interfaces) != 3 || initSt.DialBind != "" {
		t.Fatalf("unexpected initial NIC state: dialBind=%q ifaces=%+v", initSt.DialBind, initSt.Interfaces)
	}

	// Pin to Ethernet 2 via IP (handles Windows interface names with spaces).
	if err := conn.WriteJSON(map[string]any{"cmd": "config", "dialBind": "10.0.0.5"}); err != nil {
		t.Fatal(err)
	}
	pinnedSt := readNextState(t, conn, 2*time.Second, func(st StateMessage) bool {
		return st.DialBind == "10.0.0.5"
	})
	if pinnedSt.Config.DialBind != "10.0.0.5" || eng.Config().DialBindHost != "10.0.0.5" {
		t.Fatalf("dialBind not persisted: state=%q cfg=%q", pinnedSt.Config.DialBind, eng.Config().DialBindHost)
	}
	if !strings.HasPrefix(pinnedSt.Endpoint, "10.0.0.5:") {
		t.Fatalf("pinned endpoint = %q, want prefix 10.0.0.5:", pinnedSt.Endpoint)
	}
	if pinnedSt.QRMAC != "AA:BB:CC:DD:EE:02" || !strings.Contains(pinnedSt.QRPayload, "mac=AA%3ABB%3ACC%3ADD%3AEE%3A02") {
		t.Fatalf("pinned qrMac/qrPayload not updated: mac=%q payload=%s", pinnedSt.QRMAC, pinnedSt.QRPayload)
	}

	// Verify /api/metrics also includes dialBind and interfaces.
	mResp, err := http.Get(ts.URL + "/api/metrics")
	if err != nil {
		t.Fatalf("GET /api/metrics: %v", err)
	}
	var m MetricsResponse
	_ = json.NewDecoder(mResp.Body).Decode(&m)
	_ = mResp.Body.Close()
	if m.DialBind != "10.0.0.5" || len(m.Interfaces) != 3 {
		t.Fatalf("unexpected /api/metrics NIC fields: dialBind=%q len=%d", m.DialBind, len(m.Interfaces))
	}

	// Reject unknown NIC address cleanly with invalid_nic error.
	if err := conn.WriteJSON(map[string]any{"cmd": "config", "dialBind": "203.0.113.99"}); err != nil {
		t.Fatal(err)
	}
	errMsg := readNextError(t, conn, 2*time.Second)
	if errMsg.Code != "invalid_nic" {
		t.Fatalf("expected invalid_nic error, got %+v", errMsg)
	}

	// Clear dialBind back to "" (Auto).
	if err := conn.WriteJSON(map[string]any{"cmd": "config", "dialBind": ""}); err != nil {
		t.Fatal(err)
	}
	autoSt := readNextState(t, conn, 2*time.Second, func(st StateMessage) bool {
		return st.DialBind == ""
	})
	if eng.Config().DialBindHost != "" || autoSt.QRMAC != "02:00:00:00:00:01" {
		t.Fatalf("clearing dialBind did not restore Auto: host=%q mac=%q", eng.Config().DialBindHost, autoSt.QRMAC)
	}
}

func TestBridgeLogBufferStreamingBacklogAndClear(t *testing.T) {
	// 1. Pure ring cap test (200 entries max).
	lb := NewLogBuffer(200)
	for i := uint64(1); i <= 230; i++ {
		lb.Push(obs.Record{Seq: i, At: int64(i * 10), Level: obs.Info, Role: "hu", Tag: obs.TagSys, Msg: "entry"})
	}
	snap := lb.Snapshot()
	if len(snap) != 200 || snap[0].Seq != 31 || snap[199].Seq != 230 {
		t.Fatalf("ring buffer cap wrong: len=%d first=%d last=%d", len(snap), snap[0].Seq, snap[len(snap)-1].Seq)
	}

	// 2. End-to-end WS backlog, live append batching, debug DATA filtering, and clearLogs.
	srv, _, ts := newTestServer(t, func(cfg *session.Config) {
		cfg.LogLevel = "info"
	}, Options{
		LogFlushPeriod: 25 * time.Millisecond,
	})

	// Push pre-connect backlog entries (plus one debug DATA entry that should be filtered out).
	srv.PushLog(obs.Record{Seq: 1, At: 1000, Level: obs.Info, Role: "sys", Tag: obs.TagSys, Msg: "bridge ready"})
	srv.PushLog(obs.Record{Seq: 2, At: 1001, Level: obs.Debug, Role: "hu", Tag: obs.TagData, Msg: "noisy pull"})
	srv.PushLog(obs.Record{Seq: 3, At: 1002, Level: obs.Warn, Role: "hu", Tag: obs.TagProbe, Msg: "probe retry"})

	conn, _, err := dialTestWS(t, ts, "")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer conn.Close()

	readLogsMsg := func(timeout time.Duration, pred func(LogsMessage) bool) LogsMessage {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			_ = conn.SetReadDeadline(deadline)
			mt, data, err := conn.ReadMessage()
			if err != nil {
				t.Fatalf("read WS waiting for logs: %v", err)
			}
			if mt != websocket.TextMessage {
				continue
			}
			var lm LogsMessage
			if err := json.Unmarshal(data, &lm); err == nil && lm.Type == "logs" {
				if pred == nil || pred(lm) {
					return lm
				}
			}
		}
		t.Fatalf("timed out waiting for logs message")
		return LogsMessage{}
	}

	// Initial backlog arrives with append:false and only the 2 non-filtered entries.
	backlog := readLogsMsg(2*time.Second, func(lm LogsMessage) bool { return !lm.Append })
	if len(backlog.Entries) != 2 || backlog.Entries[0].Seq != 1 || backlog.Entries[1].Seq != 3 {
		t.Fatalf("unexpected log backlog: %+v", backlog.Entries)
	}

	// Push live error log -> arrives batched with append:true.
	srv.PushLog(obs.Record{Seq: 4, At: 2000, Level: obs.Error, Role: "hu", Tag: obs.TagPXC, Msg: "dial failed"})
	live := readLogsMsg(2*time.Second, func(lm LogsMessage) bool { return lm.Append })
	foundSeq4 := false
	for _, e := range live.Entries {
		if e.Seq == 4 && e.Level == "error" && e.Tag == obs.TagPXC && e.Msg == "dial failed" {
			foundSeq4 = true
		}
	}
	if !foundSeq4 {
		t.Fatalf("live append batch missing seq=4: %+v", live.Entries)
	}

	// clearLogs command clears ring and broadcasts empty append:false.
	if err := conn.WriteJSON(map[string]any{"cmd": "clearLogs"}); err != nil {
		t.Fatal(err)
	}
	cleared := readLogsMsg(2*time.Second, func(lm LogsMessage) bool { return !lm.Append && len(lm.Entries) == 0 })
	if len(cleared.Entries) != 0 {
		t.Fatalf("expected empty logs after clearLogs: %+v", cleared)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
