// Command web runs the lean headless HTTP + binary WebSocket EasyConn bridge
// (zero Wails, zero CGO) that connects real iPhone/Android/Simulator devices to
// the browser Wasm/WebCodecs frontend (local or GitHub Pages).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"zeeho-cast-server/internal/engine"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
	"zeeho-cast-server/internal/web"
)

func main() {
	httpAddr := flag.String("http", ":8080", "HTTP/WebSocket listen address")
	staticDir := flag.String("static", "", "Optional static SPA directory (overrides embedded dist)")
	allowOrigins := flag.String("allow-origins", "", "Comma-separated extra allowed CORS/WS origins")
	autoStart := flag.Bool("autostart", true, "Start EasyConn engine automatically on launch")

	mode := flag.String("mode", string(session.ModeHU), "Engine mode: hu|loopback")
	variant := flag.String("variant", string(protocol.VariantMediaProject), "Port variant: mediaProject|rv")
	probeBind := flag.String("probe-bind", "0.0.0.0", "Probe bind IP or interface name (e.g. en0)")
	dialBind := flag.String("dial-bind", "", "Dial source IP or interface name (empty = OS route)")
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

	wifiSSIDFlag := flag.String("ssid", "", "Explicit Wi-Fi SSID for official ZEEHO QR link (env ZEEHO_CAST_WIFI_SSID)")
	wifiPassFlag := flag.String("wifi-pass", "", "Optional Wi-Fi password for official ZEEHO QR link (env ZEEHO_CAST_WIFI_PASS)")
	wifiAuthFlag := flag.String("wifi-auth", web.DefaultQRAuth, "Wi-Fi auth mode for official ZEEHO QR link")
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

	reporter := obs.New("sys")
	reporter.OnLog = console.Log

	eng := engine.New(reporter)
	if _, err := eng.SetConfig(cfg); err != nil {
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
	defer bridge.Close()

	if *autoStart {
		if err := eng.Start(); err != nil {
			console.Printf("engine autostart warning: %v", err)
		}
	}

	ln, err := net.Listen("tcp", *httpAddr)
	if err != nil {
		console.Printf("failed to listen on %s: %v", *httpAddr, err)
		_ = eng.Stop()
		os.Exit(1)
	}

	httpSrv := &http.Server{
		Handler:           bridge.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	printStartupBanner(console, ln.Addr().String(), eng, cfg)

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		console.Printf("received %s, shutting down...", sig)
	case err := <-errCh:
		if err != nil {
			console.Printf("http server error: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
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
	console.Printf("=== ZEEHO Cast Web Bridge ===")
	console.Printf("UI / API   http://%s", displayHost)
	console.Printf("WebSocket  ws://%s/ws", displayHost)
	console.Printf("Mode       %s  mDNS=%v (%s.%s)  probe=%d  allowSelfProbe=%v  record=%v",
		cfg.Mode, cfg.AdvertiseMDNS, cfg.ServiceInstance, protocol.ServiceType, probePort, cfg.AllowSelfProbe, cfg.RecordStream)
	if cfg.PhoneHost != "" {
		console.Printf("Target     %s (%s)", cfg.PhoneHost, cfg.PhoneAddrPolicy)
	}
}
