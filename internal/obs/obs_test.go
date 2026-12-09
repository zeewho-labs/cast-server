package obs

import (
	"strings"
	"sync"
	"testing"
)

func TestHexPreviewGroupsAndTruncates(t *testing.T) {
	if got := HexPreview([]byte{0x10, 0x00, 0x00, 0x70, 0x12}); got != "10000070 12" {
		t.Fatalf("分组格式不对: %q", got)
	}
	long := make([]byte, HexPreviewLimit+8)
	got := HexPreview(long)
	if !strings.HasSuffix(got, "(+8B)") {
		t.Fatalf("超长时应带截断标记: %q", got)
	}
}

func TestReporterRespectsMinLevel(t *testing.T) {
	var mu sync.Mutex
	var records []Record
	reporter := New("hu")
	reporter.OnLog = func(record Record) {
		mu.Lock()
		records = append(records, record)
		mu.Unlock()
	}
	reporter.SetMinLevel(Warn)
	reporter.Logf(Debug, TagPXC, "看不见")
	reporter.Logf(Info, TagPXC, "也看不见")
	reporter.Logf(Warn, TagPXC, "看得见")
	reporter.Framef(Error, TagData, DirTx, []byte{1, 2}, "带 hex")

	mu.Lock()
	defer mu.Unlock()
	if len(records) != 2 {
		t.Fatalf("应只留下 2 条，实际 %d", len(records))
	}
	if records[0].Role != "hu" || records[0].Level != Warn {
		t.Fatalf("第一条不对: %+v", records[0])
	}
	if records[1].Dir != DirTx || records[1].Hex == "" {
		t.Fatalf("帧日志应带方向与 hex: %+v", records[1])
	}
	if records[1].Seq <= records[0].Seq {
		t.Fatal("序号应递增")
	}
}

func TestReporterWithRoleDoesNotAffectOriginal(t *testing.T) {
	reporter := New("sys")
	derived := reporter.WithRole("phone")
	if reporter.Role != "sys" || derived.Role != "phone" {
		t.Fatalf("派生 Reporter 污染了原对象: %s / %s", reporter.Role, derived.Role)
	}
}

func TestNilReporterIsSafe(t *testing.T) {
	var reporter *Reporter
	reporter.Logf(Info, TagSys, "不应 panic")
	reporter.Framef(Info, TagSys, DirRx, []byte{1}, "不应 panic")
	reporter.Phase("x", "y")
	reporter.SetMinLevel(Info)
	if reporter.WithRole("hu") != nil {
		t.Fatal("nil Reporter 派生应返回 nil")
	}
}

func TestTimelineTracksStatusAndDuration(t *testing.T) {
	var mu sync.Mutex
	var pushes int
	reporter := New("hu")
	reporter.OnSteps = func(string, []Step) {
		mu.Lock()
		pushes++
		mu.Unlock()
	}
	timeline := NewTimeline(reporter, [][2]string{
		{"a", "第一步"},
		{"b", "第二步"},
		{"c", "第三步"},
	})

	steps := timeline.Snapshot()
	if len(steps) != 3 || steps[0].Key != "a" || steps[2].Key != "c" {
		t.Fatalf("初始顺序不对: %+v", steps)
	}
	for _, step := range steps {
		if step.Status != StepPending {
			t.Fatalf("初始状态应为 pending: %+v", step)
		}
	}

	timeline.Begin("a")
	timeline.Done("a", "ok 了")
	timeline.Skip("b", "配置里关了")
	timeline.Begin("c")

	steps = timeline.Snapshot()
	if steps[0].Status != StepOK || steps[0].Detail != "ok 了" {
		t.Fatalf("第一步应为 ok: %+v", steps[0])
	}
	if steps[1].Status != StepSkipped {
		t.Fatalf("第二步应为 skipped: %+v", steps[1])
	}
	if steps[2].Status != StepActive || steps[2].StartedAt == 0 {
		t.Fatalf("第三步应为 active 且有起始时刻: %+v", steps[2])
	}

	// 会话异常收尾：pending/active 全部转 fail，已完成/已跳过的不动。
	timeline.FailPending("会话中断")
	steps = timeline.Snapshot()
	if steps[0].Status != StepOK || steps[1].Status != StepSkipped {
		t.Fatalf("FailPending 不应改已定状态: %+v", steps)
	}
	if steps[2].Status != StepFail {
		t.Fatalf("active 步骤应转 fail: %+v", steps[2])
	}

	mu.Lock()
	defer mu.Unlock()
	if pushes == 0 {
		t.Fatal("每次变更都应推送快照")
	}
}

func TestTimelineIgnoresUnknownKey(t *testing.T) {
	timeline := NewTimeline(New("hu"), [][2]string{{"a", "第一步"}})
	timeline.Done("nope", "")
	if len(timeline.Snapshot()) != 1 {
		t.Fatal("未知 key 不应插入新步骤")
	}
}

func TestNilTimelineIsSafe(t *testing.T) {
	var timeline *Timeline
	timeline.Begin("a")
	timeline.Done("a", "")
	timeline.Fail("a", "")
	timeline.Skip("a", "")
	timeline.Detail("a", "")
	timeline.FailPending("")
	if timeline.Snapshot() != nil {
		t.Fatal("nil Timeline 快照应为 nil")
	}
}
