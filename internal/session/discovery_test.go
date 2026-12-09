package session

import "testing"

// 「命中本机自己」不能被当成发现车机：拿它去启动会话就是自己连自己。
func TestFirstHitSkipsSelfAndPicksRealVehicle(t *testing.T) {
	scan := GatewayScan{Results: []ProbeResult{
		{IP: "100.64.0.9", Hit: true, Self: true, SelfIface: "utun4", Port: 10930},
		{IP: "192.168.0.1", Hit: true, Port: 10930},
	}}
	hit, ok := scan.FirstHit()
	if !ok {
		t.Fatal("列表里有真车机，应该能取到")
	}
	if hit.IP != "192.168.0.1" {
		t.Fatalf("应跳过本机自己那条，实际取到 %s", hit.IP)
	}

	onlySelf := GatewayScan{Results: []ProbeResult{{IP: "100.64.0.9", Hit: true, Self: true}}}
	if _, ok := onlySelf.FirstHit(); ok {
		t.Fatal("只探到自己时不该交出任何地址")
	}
}
