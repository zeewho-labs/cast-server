// Command web runs the lean headless HTTP + binary WebSocket EasyConn bridge
// (zero Wails) that connects real iPhone/Android/Simulator devices to
// the browser Wasm/WebCodecs frontend (local or GitHub Pages), with optional
// native system tray integration on Windows and macOS.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
	"zeeho-cast-server/internal/web"
)

const pagesURL = "https://zeewho-labs.github.io/cast-server/"

type trayConfig struct {
	OpenURL  string
	LocalURL string
	Tooltip  string
}

func main() {
	httpAddr := flag.String("http", ":8080", "HTTP/WebSocket listen address")
	staticDir := flag.String("static", "", "Optional static SPA directory (overrides embedded dist)")
	allowOrigins := flag.String("allow-origins", "", "Comma-separated extra allowed CORS/WS origins")
	autoStart := flag.Bool("autostart", true, "Start EasyConn engine automatically on launch")
	noTray := flag.Bool("no-tray", false, "Disable native system tray icon and run headless")

	mode := flag.String("mode", string(session.ModeHU), "Engine mode: hu|loopback")
	variant := flag.String("variant", string(protocol.VariantMediaProject), "Port variant: mediaProject|rv")
	probeBind := flag.String("probe-bind", "0.0.0.0", "Probe bind IP or interface name (e.g. en0)")
	dialBind := flag.String("dial-bind", "", "Dial source IP or interface name (empty = auto same-subnet)")
	probePort := flag.Int("probe-port", 0, "Probe port (default 10930)")
	pxcPort := flag.Int("pxc-port", 0, "PXC port (default by variant)")
	ctrlPort := flag.Int("ctrl-port", 0, "Mirror Ctrl port (default by variant)")
	dataPort := flag.Int("data-port", 0, "Mirror Data port (default by variant)")
	phoneHost := flag.String("phone-host", "", "Explicit target phone/simulator IP (empty = auto-learn)")

	mdns := flag.Bool("mdns", true, "Advertise mDNS EasyConn._EasyConn._tcp on probe port")
	allowSelfProbe := flag.Bool("allow-self-probe", true, "Allow learning inbound probes from local non-virtual LAN interfaces (for same-Mac iOS Simulator)")
	autoReconnect := flag.Bool("auto-reconnect", true, "Reconnect automatically after disconnect or lock screen")
	reconnectDelay := flag.Duration("reconnect-delay", 500*time.Millisecond, "Delay before auto-reconnect")
	pullInterval := flag.Duration("pull-interval", 4*time.Millisecond, "Pacing interval between Mirror Data 114 pulls in HU mode")

	record := flag.Bool("record", false, "Record H.264 stream to disk on start")
	outDir := flag.String("out", "", "Recording output directory")
	maxStreamMB := flag.Int("max-stream-mb", 512, "Maximum recorded stream size in MB (0 = unlimited)")
	level := flag.String("level", "info", "Log level: debug|info|warn|error")

	wifiSSIDFlag := flag.String("ssid", "", "Explicit Wi-Fi SSID for official QR link (env ZEEHO_CAST_WIFI_SSID)")
	wifiPassFlag := flag.String("wifi-pass", "", "Optional Wi-Fi password for official QR link (env ZEEHO_CAST_WIFI_PASS)")
	wifiAuthFlag := flag.String("wifi-auth", web.DefaultQRAuth, "Wi-Fi auth mode for official QR link")
	flag.Parse()

	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })

	console := obs.NewConsole(os.Stdout, true)

	cfg := defaultWebConfig()
	cfg.Mode = session.Mode(*mode)
	cfg = cfg.ApplyVariant(protocol.PortVariant(*variant))
	if *probePort > 0 {
		cfg.ProbePort = *probePort
	}
	if *pxcPort > 0 {
		cfg.PXCPort = *pxcPort
	}
	if *ctrlPort > 0 {
		cfg.CtrlPort = *ctrlPort
	}
	if *dataPort > 0 {
		cfg.DataPort = *dataPort
	}

	overrides, envErr := cfg.ApplyEnv(os.LookupEnv)
	if given["probe-bind"] {
		cfg.ProbeBindHost = *probeBind
	}
	if given["dial-bind"] {
		cfg.DialBindHost = *dialBind
	}
	if given["phone-host"] {
		cfg.PhoneHost = *phoneHost
		if strings.TrimSpace(*phoneHost) != "" {
			cfg.PhoneAddrPolicy = session.PolicyManualFirst
		} else {
			cfg.PhoneAddrPolicy = session.PolicyLearnFirst
		}
	}

	cfg.AdvertiseMDNS = *mdns
	cfg.AllowSelfProbe = *allowSelfProbe
	cfg.AutoProbeGateway = false
	cfg.PhoneProbeGateway = false
	cfg.AutoReconnect = *autoReconnect
	cfg.ReconnectDelayMs = int(reconnectDelay.Milliseconds())
	cfg.PullIntervalMs = int(pullInterval.Milliseconds())
	cfg.RecordStream = *record
	if *outDir != "" {
		cfg.OutputDir = *outDir
	}
	cfg.MaxStreamMB = *maxStreamMB
	cfg.LogLevel = *level

	if cfg.Mode == session.ModeLoopback {
		if !given["mdns"] {
			cfg.AdvertiseMDNS = false
		}
		if !given["pull-interval"] {
			cfg.PullIntervalMs = 16
		}
		if !given["phone-host"] {
			cfg.PhoneHost = "127.0.0.1"
			cfg.PhoneProbeHost = "127.0.0.1"
			cfg.PhoneAddrPolicy = session.PolicyLearnFirst
		}
	}

	for _, override := range overrides {
		console.Printf("env override: %s", override)
	}
	if envErr != nil {
		console.Printf("invalid environment config: %v", envErr)
		os.Exit(2)
	}
	if err := cfg.Normalize(); err != nil {
		console.Printf("invalid config: %v", err)
		os.Exit(2)
	}

	// Bind HTTP listener early so double-clicking an already-running instance
	// detects the existing bridge cleanly without touching EasyConn ports.
	ln, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		if port := parsePort(*httpAddr); port > 0 && isBridgeAlive(port) {
			openURL, _ := buildBrowserURLs(port)
			console.Printf("bridge already running on 127.0.0.1:%d", port)
			if !*noTray {
				openBrowser(openURL)
			}
			os.Exit(0)
		}
		console.Printf("failed to listen on %s: %v", *httpAddr, err)
		os.Exit(1)
	}

	var bridgePtr atomic.Pointer[web.Server]
	reporter := obs.New("sys")
	reporter.OnLog = func(rec obs.Record) {
		console.Log(rec)
		if b := bridgePtr.Load(); b != nil {
			b.PushLog(rec)
		}
	}

	eng := engine.New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
		_ = ln.Close()
		console.Printf("invalid config: %v", err)
		os.Exit(2)
	}

	var extraOrigins []string
	if strings.TrimSpace(*allowOrigins) != "" {
		for _, part := range strings.Split(*allowOrigins, ",") {
			if p := strings.TrimSpace(part); p != "" {
				extraOrigins = append(extraOrigins, p)
			}
		}
	}

	wifiSSID := strings.TrimSpace(os.Getenv("ZEEHO_CAST_WIFI_SSID"))
	if given["ssid"] {
		wifiSSID = strings.TrimSpace(*wifiSSIDFlag)
	}
	wifiPass := os.Getenv("ZEEHO_CAST_WIFI_PASS")
	if given["wifi-pass"] {
		wifiPass = *wifiPassFlag
	}

	bridge := web.NewServer(eng, web.Options{
		StaticDir:    *staticDir,
		AllowOrigins: extraOrigins,
		WifiSSID:     wifiSSID,
		WifiPassword: wifiPass,
		WifiAuth:     *wifiAuthFlag,
	})
	bridgePtr.Store(bridge)
	defer bridge.Close()

	if *autoStart {
		if err := eng.Start(); err != nil {
			console.Printf("engine autostart warning: %v", err)
		}
	}

	httpSrv := &http.Server{
		Handler:           bridge.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	boundPort := parsePort(ln.Addr().String())
	openURL, localURL := buildBrowserURLs(boundPort)
	printStartupBanner(console, ln.Addr().String(), eng, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			console.Printf("http server error: %v", err)
			cancel()
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-sigCh:
			console.Printf("received %s, shutting down...", sig)
			cancel()
		case <-ctx.Done():
		}
	}()

	if *noTray {
		<-ctx.Done()
	} else {
		runTray(ctx, cancel, trayConfig{
			OpenURL:  openURL,
			LocalURL: localURL,
			Tooltip:  fmt.Sprintf("Cast Bridge (:%d)", boundPort),
		})
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	bridge.Close()
	if err := eng.Stop(); err != nil {
		console.Printf("engine stop error: %v", err)
	}
	console.Printf("stopped.")
}

func defaultWebConfig() session.Config {
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.PhoneHost = ""
	cfg.PhoneAddrPolicy = session.PolicyLearnFirst
	cfg.AdvertiseMDNS = true
	cfg.AutoProbeGateway = false
	cfg.PhoneProbeGateway = false
	cfg.AllowSelfProbe = true
	cfg.AutoReconnect = true
	cfg.ReconnectDelayMs = 500
	cfg.PullIntervalMs = 4
	cfg.RecordStream = false
	cfg.LogLevel = "info"
	return cfg
}

func buildBrowserURLs(port int) (openURL, localURL string) {
	if port <= 0 {
		port = 8080
	}
	localURL = fmt.Sprintf("http://127.0.0.1:%d/", port)
	openURL = pagesURL
	if port != 8080 {
		openURL = fmt.Sprintf("%s?bridge=127.0.0.1:%d", pagesURL, port)
	}
	return openURL, localURL
}

func parsePort(addr string) int {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 {
		return 0
	}
	return p
}

func isBridgeAlive(port int) bool {
	client := &http.Client{Timeout: 400 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var h struct {
		OK bool `json:"ok"`
	}
	return json.NewDecoder(resp.Body).Decode(&h) == nil && h.OK
}

func printStartupBanner(console *obs.Console, listenAddr string, eng *engine.Engine, cfg session.Config) {
	displayHost := listenAddr
	if host, port, err := net.SplitHostPort(listenAddr); err == nil {
		if host == "" || host == "0.0.0.0" || host == "::" {
			displayHost = fmt.Sprintf("127.0.0.1:%s", port)
		}
	}
	snap := eng.Snapshot()
	probePort := snap.Ports.ProbeActual
	if probePort <= 0 {
		probePort = cfg.ProbePort
	}
	console.Printf("=== Cast Web Bridge ===")
	console.Printf("UI / API   http://%s", displayHost)
	console.Printf("WebSocket  ws://%s/ws", displayHost)
	console.Printf("Mode       %s  mDNS=%v (%s.%s)  probe=%d  allowSelfProbe=%v  record=%v",
		cfg.Mode, cfg.AdvertiseMDNS, cfg.ServiceInstance, protocol.ServiceType, probePort, cfg.AllowSelfProbe, cfg.RecordStream)
	if cfg.DialBindHost != "" {
		console.Printf("NIC Bind   %s", cfg.DialBindHost)
	}
	if cfg.PhoneHost != "" {
		console.Printf("Target     %s (%s)", cfg.PhoneHost, cfg.PhoneAddrPolicy)
	}
}
