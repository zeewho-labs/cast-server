package discovery

import "testing"

func TestParseDarwinSSID(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want string
	}{
		{"associated_wifi", "Current Wi-Fi Network: ZEEHO-DEV\n", "ZEEHO-DEV"},
		{"associated_with_spaces_and_colon", "Current Wi-Fi Network: My Home: 5G\n", "My Home: 5G"},
		{"legacy_airport", "Current AirPort Network: OfficeNet\n", "OfficeNet"},
		{"sonoma_redacted", "Current Wi-Fi Network: <redacted>\n", ""},
		{"sonoma_redacted_mixed_case", "Current Wi-Fi Network: <REDACTED>\n", ""},
		{"not_associated", "You are not associated with an AirPort network.\n", ""},
		{"auth_error_60008", "AuthorizationCreate() failed: -60008\n", ""},
		{"empty_value", "Current Wi-Fi Network:   \n", ""},
		{"empty_output", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseDarwinSSID(tc.out); got != tc.want {
				t.Fatalf("parseDarwinSSID(%q) = %q, want %q", tc.out, got, tc.want)
			}
		})
	}
}
