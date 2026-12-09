package discovery

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"zeeho-cast-server/internal/session"
)

// VehicleSSIDPrefix 是车机热点前缀（docs/projection-protocol.md §3.4 的 QR 里 ssid=ZEEHO-*）。
const VehicleSSIDPrefix = "ZEEHO"

const ssidCommandTimeout = 2 * time.Second

// CurrentSSID 尝试读当前 Wi-Fi 的 SSID。
//
// 这是**辅助判断**，不是必需项：macOS 从 Sonoma 起读 SSID 需要定位权限，
// 未授权时系统命令只会返回空或提示串。拿不到就返回 SSIDUnavailable，
// 绝不把它变成错误去阻塞探测流程。
func CurrentSSID(ctx context.Context) (string, session.SSIDState) {
	ssid := strings.TrimSpace(readSSID(ctx))
	if ssid == "" {
		return "", session.SSIDUnavailable
	}
	if strings.HasPrefix(strings.ToUpper(ssid), VehicleSSIDPrefix) {
		return ssid, session.SSIDVehicleHotspot
	}
	return ssid, session.SSIDOther
}

func readSSID(ctx context.Context) string {
	switch runtime.GOOS {
	case "darwin":
		return darwinSSID(ctx)
	case "windows":
		return windowsSSID(ctx)
	default:
		return linuxSSID(ctx)
	}
}

func runCommand(ctx context.Context, name string, args ...string) string {
	if _, err := exec.LookPath(name); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, ssidCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// darwinSSID 先从 networksetup 找出 Wi-Fi 硬件端口，再问它当前关联的网络。
// 老系统上 `airport -I` 也能用，但它在新版 macOS 已被移除，所以不依赖它。
func darwinSSID(ctx context.Context) string {
	for _, device := range darwinWiFiDevices(ctx) {
		out := runCommand(ctx, "networksetup", "-getairportnetwork", device)
		if ssid := parseDarwinSSID(out); ssid != "" {
			return ssid
		}
	}
	return ""
}

// parseDarwinSSID 解析 `networksetup -getairportnetwork` 输出。
// 已关联时输出形如 "Current Wi-Fi Network: ZEEHO-TEST"；
// macOS Sonoma+ 未授予定位权限时会输出 "Current Wi-Fi Network: <redacted>" 或
// "AuthorizationCreate() failed: -60008"，必须全部拒绝，避免污染 QR 或日志。
func parseDarwinSSID(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		var value string
		switch {
		case strings.HasPrefix(line, "Current Wi-Fi Network:"):
			value = strings.TrimPrefix(line, "Current Wi-Fi Network:")
		case strings.HasPrefix(line, "Current AirPort Network:"):
			value = strings.TrimPrefix(line, "Current AirPort Network:")
		default:
			continue
		}
		ssid := strings.TrimSpace(value)
		lower := strings.ToLower(ssid)
		if ssid == "" || lower == "<redacted>" || strings.Contains(lower, "not associated") {
			continue
		}
		return ssid
	}
	return ""
}

func darwinWiFiDevices(ctx context.Context) []string {
	out := runCommand(ctx, "networksetup", "-listallhardwareports")
	var devices []string
	var wifi bool
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Hardware Port:"):
			port := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "Hardware Port:")))
			wifi = port == "wi-fi" || port == "airport"
		case wifi && strings.HasPrefix(line, "Device:"):
			devices = append(devices, strings.TrimSpace(strings.TrimPrefix(line, "Device:")))
			wifi = false
		}
	}
	if len(devices) == 0 {
		// 兜底：绝大多数 Mac 的 Wi-Fi 就是 en0。
		devices = []string{"en0"}
	}
	return devices
}

// windowsSSID 解析 netsh 输出。注意中文系统上字段名是「SSID」，
// 英文是 "SSID"，所以按 "SSID" 子串匹配并排除 "BSSID"。
func windowsSSID(ctx context.Context) string {
	out := runCommand(ctx, "netsh", "wlan", "show", "interfaces")
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		key, value, found := strings.Cut(trimmed, ":")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		if !strings.Contains(key, "SSID") || strings.Contains(key, "BSSID") {
			continue
		}
		if ssid := strings.TrimSpace(value); ssid != "" {
			return ssid
		}
	}
	return ""
}

func linuxSSID(ctx context.Context) string {
	if out := runCommand(ctx, "iwgetid", "-r"); strings.TrimSpace(out) != "" {
		return strings.TrimSpace(out)
	}
	out := runCommand(ctx, "nmcli", "-t", "-f", "active,ssid", "dev", "wifi")
	for _, line := range strings.Split(out, "\n") {
		if active, ssid, found := strings.Cut(strings.TrimSpace(line), ":"); found && active == "yes" {
			return strings.TrimSpace(ssid)
		}
	}
	return ""
}
