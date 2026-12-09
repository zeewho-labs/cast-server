package hu

import (
	"errors"
	"net"
	"testing"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

func TestRejectSelfProbePolicy(t *testing.T) {
	cases := []struct {
		name           string
		iface          string
		isSelf         bool
		allowSelfProbe bool
		wantReject     bool
	}{
		{"remote_ip_default", "", false, false, false},
		{"remote_ip_allowed", "", false, true, false},
		{"lan_en0_default_rejected", "en0", true, false, true},
		{"lan_en1_default_rejected", "en1", true, false, true},
		{"lan_en0_allowed_accepted", "en0", true, true, false},
		{"lan_en1_allowed_accepted", "en1", true, true, false},
		{"tunnel_utun4_still_rejected", "utun4", true, true, true},
		{"tunnel_tun0_still_rejected", "tun0", true, true, true},
		{"tunnel_wg0_still_rejected", "wg0", true, true, true},
		{"tunnel_tailscale_still_rejected", "tailscale0", true, true, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rejectSelfProbe(tc.iface, tc.isSelf, tc.allowSelfProbe)
			if got != tc.wantReject {
				t.Fatalf("rejectSelfProbe(%q, self=%v, allow=%v) = %v, want %v",
					tc.iface, tc.isSelf, tc.allowSelfProbe, got, tc.wantReject)
			}
		})
	}
}

func firstNonVirtualLocalIPv4(t *testing.T) string {
	t.Helper()
	for _, addr := range discovery.LocalAddrs() {
		if !addr.Loopback && addr.Addr.Is4() && !discovery.IsVirtualIface(addr.Iface) {
			return addr.Addr.String()
		}
	}
	t.Skip("host has no non-virtual IPv4 interface")
	return ""
}

func TestProbeFromOwnLANInterfaceLearnedWhenAllowSelfProbeEnabled(t *testing.T) {
	lanIP := firstNonVirtualLocalIPv4(t)
	sink := &logSink{}
	reporter := obs.New("sys")
	reporter.OnLog = sink.log

	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.PhoneHost = ""
	cfg.AllowSelfProbe = true

	var learned []session.LearnedPhone
	sim := New(cfg, Deps{
		Reporter:     reporter,
		OnLearnPhone: func(entry session.LearnedPhone) { learned = append(learned, entry) },
	})

	entry, err := sim.learnFromProbe(
		sourceConn{remote: fakeAddr(net.JoinHostPort(lanIP, "54321"))},
		protocol.ProbeRequest{PhoneType: "iOS", PackageName: "com.zeewho.labs.app"},
		protocol.TransportIOS,
	)
	if err != nil {
		t.Fatalf("expected non-virtual LAN self-probe to be learned when AllowSelfProbe=true, got err=%v", err)
	}
	if entry.IP != lanIP {
		t.Fatalf("learned IP = %q, want %q", entry.IP, lanIP)
	}
	if len(learned) != 1 || learned[0].IP != lanIP {
		t.Fatalf("OnLearnPhone callback got %+v, want [%s]", learned, lanIP)
	}
	if got := sim.PhoneAddr(); got.Effective != lanIP || got.Source != session.AddrLearned {
		t.Fatalf("PhoneAddr = %+v, want effective=%s source=learned", got, lanIP)
	}

	// Verify virtual tunnel IP (if present on host) is STILL rejected even with AllowSelfProbe=true.
	for _, addr := range discovery.LocalAddrs() {
		if !addr.Loopback && addr.Addr.Is4() && discovery.IsVirtualIface(addr.Iface) {
			tunnelIP := addr.Addr.String()
			_, terr := sim.learnFromProbe(
				sourceConn{remote: fakeAddr(net.JoinHostPort(tunnelIP, "54322"))},
				protocol.ProbeRequest{PhoneType: "iOS", PackageName: "com.zeewho.labs.app"},
				protocol.TransportIOS,
			)
			if !errors.Is(terr, errSelfProbe) {
				t.Fatalf("tunnel %s (%s) must still be rejected with AllowSelfProbe=true, got err=%v",
					tunnelIP, addr.Iface, terr)
			}
			break
		}
	}
}
