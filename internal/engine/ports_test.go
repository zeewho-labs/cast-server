package engine

import (
	"strconv"
	"testing"

	"zeeho-cast-server/internal/session"
)

// 探针口被占时会 +1 顺延（03 速查 §1），但快照必须把「实际在听哪个口」说出来。
//
// 这就是残留进程真正的杀伤路径：上一个进程还占着 10930，这次静默跑到 10931，
// 手机那边仍按 10930 探 —— 现象是「明明起来了却连不上」，而界面上还写着 10930。
func TestSnapshotReportsShiftedProbePort(t *testing.T) {
	first, _, probePort := startHU(t, nil)
	if ports := first.Snapshot().Ports; ports.ProbeShifted || ports.ProbeActual != probePort {
		t.Fatalf("第一个进程该 bind 到配置口 %d 且不算顺延: %+v", probePort, ports)
	}

	// 第二个引擎要同一个探针口，只能顺延。
	second, logs, _ := startHU(t, func(cfg *session.Config) { cfg.ProbePort = probePort })

	ports := second.Snapshot().Ports
	if ports.Probe != probePort {
		t.Fatalf("配置值应原样保留: %+v", ports)
	}
	if ports.ProbeActual != probePort+1 || !ports.ProbeShifted {
		t.Fatalf("应报告顺延到 %d: %+v\n%s", probePort+1, ports, logs.dump())
	}
	// 日志里也得留一条，UI 之外的入口（cmd/serve、CI）同样看得见。
	if !logs.contains("已顺延到 " + strconv.Itoa(probePort+1)) {
		t.Fatalf("顺延要写一条告警\n%s", logs.dump())
	}
}

// 会话停掉之后不该再报「顺延」：那时候什么都没在听，只有配置值可谈。
func TestSnapshotProbePortFallsBackToConfigAfterStop(t *testing.T) {
	first, _, probePort := startHU(t, nil)
	second, _, _ := startHU(t, func(cfg *session.Config) { cfg.ProbePort = probePort })
	if !second.Snapshot().Ports.ProbeShifted {
		t.Fatal("前置条件没成立：第二个引擎应该顺延了")
	}

	if err := second.Stop(); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	ports := second.Snapshot().Ports
	if ports.ProbeShifted || ports.ProbeActual != probePort {
		t.Fatalf("停止后应回落到配置值: %+v", ports)
	}
	_ = first
}
