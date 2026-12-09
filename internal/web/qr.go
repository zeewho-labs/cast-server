package web

import (
	"net"
	"net/netip"
	"sort"
	"strings"

	"zeeho-cast-server/internal/discovery"
)

// Official ZEEHO App 3.0.5 QR URL constants (verified against CFMotoplayInternalLib).
const (
	OfficialQRBaseURL = "https://zhbackend.zeehoev.com/app_download/"
	OfficialQRModelID = "49901"
	OfficialQRAction  = "9"

	DefaultQRSN       = "ZEEHO-CAST"
	DefaultQRAuth     = "wpa2-psk"
	DefaultQRPassword = "00000000"
	DefaultQRMAC      = "02:00:00:00:00:01"
)

// BuildOfficialQRPayload builds the canonical official ZEEHO App QR URL:
//
//	https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=<sn>&action=9&ssid=<ssid>&pwd=<pwd>&auth=<auth>&mac=<mac>&name=<ssid>
//
// All parameter values use strict RFC 3986 percent-encoding (unreserved
// [A-Za-z0-9\-_.~]; space=%20, :=%3A, +=%2B, #=%23, UTF-8 bytes as %XX).
// Returns "" when trimmed ssid is empty.
func BuildOfficialQRPayload(ssid, password, auth, mac, sn string) string {
	ssid = strings.TrimSpace(ssid)
	if ssid == "" {
		return ""
	}

	auth = strings.TrimSpace(auth)
	if auth == "" {
		auth = DefaultQRAuth
	}
	authLower := strings.ToLower(auth)

	pwd := password
	if pwd == "" && authLower != "open" && authLower != "none" {
		pwd = DefaultQRPassword
	}

	sn = strings.TrimSpace(sn)
	if sn == "" {
		sn = DefaultQRSN
	}

	mac = normalizeQRMAC(mac)

	var b strings.Builder
	b.Grow(160 + len(ssid)*2 + len(pwd))
	b.WriteString(OfficialQRBaseURL)
	b.WriteString("?modelid=")
	b.WriteString(OfficialQRModelID)
	b.WriteString("&sn=")
	b.WriteString(encodeRFC3986(sn))
	b.WriteString("&action=")
	b.WriteString(OfficialQRAction)
	b.WriteString("&ssid=")
	b.WriteString(encodeRFC3986(ssid))
	b.WriteString("&pwd=")
	b.WriteString(encodeRFC3986(pwd))
	b.WriteString("&auth=")
	b.WriteString(encodeRFC3986(auth))
	b.WriteString("&mac=")
	b.WriteString(encodeRFC3986(mac))
	b.WriteString("&name=")
	b.WriteString(encodeRFC3986(ssid))
	return b.String()
}

// encodeRFC3986 percent-encodes every byte outside RFC 3986 unreserved
// characters [A-Za-z0-9\-_.~] using uppercase hex (%XX). Unlike url.QueryEscape,
// spaces become %20 (never '+') so '+' in Wi-Fi passwords is preserved verbatim.
func encodeRFC3986(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) * 3 / 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isRFC3986Unreserved(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0x0f])
	}
	return b.String()
}

func isRFC3986Unreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

func normalizeQRMAC(mac string) string {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	if mac == "" {
		return DefaultQRMAC
	}
	return mac
}

type macCandidate struct {
	iface string
	mac   string
	rank  int
}

// primaryLANMAC returns the uppercase colon-separated hardware MAC address of
// the primary non-tunnel LAN NIC (preferring en*/eth*/wl* with private IPv4),
// falling back to DefaultQRMAC when unavailable.
func primaryLANMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return DefaultQRMAC
	}
	var candidates []macCandidate
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if discovery.IsVirtualIface(iface.Name) {
			continue
		}
		if !isUsableMAC(iface.HardwareAddr) {
			continue
		}
		rank := macInterfaceRank(iface)
		candidates = append(candidates, macCandidate{
			iface: iface.Name,
			mac:   strings.ToUpper(iface.HardwareAddr.String()),
			rank:  rank,
		})
	}
	if len(candidates) == 0 {
		return DefaultQRMAC
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		return candidates[i].iface < candidates[j].iface
	})
	return candidates[0].mac
}

func isUsableMAC(hw net.HardwareAddr) bool {
	if len(hw) < 6 {
		return false
	}
	for _, b := range hw {
		if b != 0 {
			return true
		}
	}
	return false
}

func macInterfaceRank(iface net.Interface) int {
	name := strings.ToLower(iface.Name)
	isPrimaryNIC := strings.HasPrefix(name, "en") || strings.HasPrefix(name, "eth") ||
		strings.HasPrefix(name, "wl") || strings.HasPrefix(name, "wlan")

	hasPrivateV4 := false
	hasAnyV4 := false
	hasOnlyTunnelV4 := true
	sawV4 := false
	if addrs, err := iface.Addrs(); err == nil {
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLoopback() {
				continue
			}
			sawV4 = true
			if parsed, ok := netip.AddrFromSlice(ip); ok && discovery.IsTunnelAddr(parsed) {
				continue
			}
			hasOnlyTunnelV4 = false
			hasAnyV4 = true
			if ip.IsPrivate() {
				hasPrivateV4 = true
				break
			}
		}
	}
	if sawV4 && hasOnlyTunnelV4 {
		return 100
	}

	switch {
	case isPrimaryNIC && hasPrivateV4:
		return 0
	case isPrimaryNIC && hasAnyV4:
		return 10
	case hasPrivateV4:
		return 20
	case isPrimaryNIC:
		return 30
	case hasAnyV4:
		return 40
	default:
		return 50
	}
}
