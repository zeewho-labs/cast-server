package session

import "testing"

func TestProbePortStatus(t *testing.T) {
	cases := []struct {
		name       string
		configured int
		bound      int
		wantActual int
		wantShift  bool
	}{
		{"还没监听时只有配置值可谈", 10930, 0, 10930, false},
		{"bind 到配置口就是没顺延", 10930, 10930, 10930, false},
		{"顺延一格要能看出来", 10930, 10931, 10931, true},
		{"顺延到区间末尾同理", 10930, 10939, 10939, true},
		// 换端口段跑（-probe-port 23930 那类）不该被当成顺延。
		{"配置本身就换过段", 23930, 23930, 23930, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			actual, shifted := ProbePortStatus(tc.configured, tc.bound)
			if actual != tc.wantActual || shifted != tc.wantShift {
				t.Fatalf("ProbePortStatus(%d, %d) = (%d, %v)，期望 (%d, %v)",
					tc.configured, tc.bound, actual, shifted, tc.wantActual, tc.wantShift)
			}
		})
	}
}
