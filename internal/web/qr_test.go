package web

import (
	"net"
	"strings"
	"testing"
)

func TestBuildOfficialQRPayload(t *testing.T) {
	t.Run("empty_ssid_returns_empty", func(t *testing.T) {
		if got := BuildOfficialQRPayload("", "secret", "wpa2-psk", "", ""); got != "" {
			t.Fatalf("empty SSID should return empty string, got %q", got)
		}
		if got := BuildOfficialQRPayload("   \t\n ", "secret", "wpa2-psk", "", ""); got != "" {
			t.Fatalf("whitespace-only SSID should return empty string, got %q", got)
		}
	})

	t.Run("default_empty_password_falls_back_to_00000000", func(t *testing.T) {
		got := BuildOfficialQRPayload("MyWiFi", "", "", "", "")
		want := "https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=ZEEHO-CAST&action=9&ssid=MyWiFi&pwd=00000000&auth=wpa2-psk&mac=02%3A00%3A00%3A00%3A00%3A01&name=MyWiFi"
		if got != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", got, want)
		}
	})

	t.Run("special_chars_rfc3986_encoding", func(t *testing.T) {
		got := BuildOfficialQRPayload("ZEEHO-DEV", "test+pass#1 2&3=4", "wpa2-psk", "aa:bb:cc:dd:ee:ff", "SN-01")
		want := "https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=SN-01&action=9&ssid=ZEEHO-DEV&pwd=test%2Bpass%231%202%263%3D4&auth=wpa2-psk&mac=AA%3ABB%3ACC%3ADD%3AEE%3AFF&name=ZEEHO-DEV"
		if got != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", got, want)
		}
		if strings.Contains(got, "+") {
			t.Fatalf("URL must never contain literal '+' in encoded query values: %s", got)
		}
	})

	t.Run("chinese_utf8_and_spaces_in_ssid", func(t *testing.T) {
		got := BuildOfficialQRPayload("极核 车机_5G", "p@ss", "", "02:00:00:00:00:01", "")
		// "极核 车机_5G" -> UTF-8 bytes: E6 9E 81 E6 A0 B8 20 E8 BD A6 E6 9C BA _5G
		wantSSID := "%E6%9E%81%E6%A0%B8%20%E8%BD%A6%E6%9C%BA_5G"
		want := "https://zhbackend.zeehoev.com/app_download/?modelid=49901&sn=ZEEHO-CAST&action=9&ssid=" + wantSSID +
			"&pwd=p%40ss&auth=wpa2-psk&mac=02%3A00%3A00%3A00%3A00%3A01&name=" + wantSSID
		if got != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", got, want)
		}
	})

	t.Run("open_and_none_auth_preserve_empty_password", func(t *testing.T) {
		for _, auth := range []string{"open", "OPEN", "none", "None"} {
			got := BuildOfficialQRPayload("GuestNet", "", auth, "", "")
			if !strings.Contains(got, "&pwd=&auth="+auth) {
				t.Fatalf("auth=%q should keep empty pwd, got %s", auth, got)
			}
		}
	})
}

func TestPrimaryLANMAC(t *testing.T) {
	mac := primaryLANMAC()
	if mac == "" {
		t.Fatal("primaryLANMAC returned empty string")
	}
	if mac != strings.ToUpper(mac) {
		t.Fatalf("MAC should be uppercase, got %q", mac)
	}
	if _, err := net.ParseMAC(mac); err != nil {
		t.Fatalf("primaryLANMAC %q is not a valid MAC: %v", mac, err)
	}
}
