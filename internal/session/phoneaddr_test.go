package session

import (
	"strings"
	"testing"
)

func learned(ip string) LearnedPhone {
	return LearnedPhone{IP: ip, PhoneType: "iOS", LastAt: 1000, FirstAt: 1000, Count: 1}
}

func TestResolvePhoneAddrLearnFirst(t *testing.T) {
	// 学到的地址压过手填：手填的可能是上一台设备的旧地址。
	state := ResolvePhoneAddr(PolicyLearnFirst, "192.168.1.99", learned("192.168.1.5"), nil)
	if state.Effective != "192.168.1.5" || state.Source != AddrLearned {
		t.Fatalf("应优先用学到的地址: %+v", state)
	}
	if !strings.Contains(state.Note, "192.168.1.99") {
		t.Fatalf("说明里应交代手填值被覆盖了: %q", state.Note)
	}

	// 没学到就退回手填。
	state = ResolvePhoneAddr(PolicyLearnFirst, "192.168.1.99", LearnedPhone{}, nil)
	if state.Effective != "192.168.1.99" || state.Source != AddrManual {
		t.Fatalf("未学到时应退回手填: %+v", state)
	}

	// 两者都没有 → 等探针。
	state = ResolvePhoneAddr(PolicyLearnFirst, "", LearnedPhone{}, nil)
	if state.Effective != "" || state.Source != AddrPending {
		t.Fatalf("都没有时应为等待状态: %+v", state)
	}
	if !strings.Contains(state.Note, "10930") {
		t.Fatalf("等待时应告诉用户在等什么: %q", state.Note)
	}
}

func TestResolvePhoneAddrManualFirst(t *testing.T) {
	state := ResolvePhoneAddr(PolicyManualFirst, "192.168.1.99", learned("192.168.1.5"), nil)
	if state.Effective != "192.168.1.99" || state.Source != AddrManual {
		t.Fatalf("手填优先策略下应用手填值: %+v", state)
	}
	if !strings.Contains(state.Note, "192.168.1.5") {
		t.Fatalf("说明里应交代忽略了探到的地址: %q", state.Note)
	}

	state = ResolvePhoneAddr(PolicyManualFirst, "", learned("192.168.1.5"), nil)
	if state.Effective != "192.168.1.5" || state.Source != AddrLearned {
		t.Fatalf("没填手填值时应用学到的: %+v", state)
	}
}

func TestResolvePhoneAddrLearnOnly(t *testing.T) {
	state := ResolvePhoneAddr(PolicyLearnOnly, "192.168.1.99", LearnedPhone{}, nil)
	if state.Effective != "" || state.Source != AddrPending {
		t.Fatalf("仅自动学习策略下不该用手填值: %+v", state)
	}
	if !strings.Contains(state.Note, "不使用手填") {
		t.Fatalf("应说明手填被忽略: %q", state.Note)
	}

	state = ResolvePhoneAddr(PolicyLearnOnly, "192.168.1.99", learned("192.168.1.5"), nil)
	if state.Effective != "192.168.1.5" || state.Source != AddrLearned {
		t.Fatalf("学到后应使用它: %+v", state)
	}
	if !strings.Contains(state.Note, "忽略手填") {
		t.Fatalf("应说明手填被忽略: %q", state.Note)
	}
}

func TestResolvePhoneAddrManualOnly(t *testing.T) {
	state := ResolvePhoneAddr(PolicyManualOnly, "192.168.1.99", learned("192.168.1.5"), nil)
	if state.Effective != "192.168.1.99" || state.Source != AddrManual {
		t.Fatalf("仅手填策略下应用手填值: %+v", state)
	}
	if !strings.Contains(state.Note, "不等探针") {
		t.Fatalf("应说明不等探针: %q", state.Note)
	}

	// 仅手填却没填 → 无地址可用（Normalize 会在更早的地方拦住这种配置）。
	state = ResolvePhoneAddr(PolicyManualOnly, "", learned("192.168.1.5"), nil)
	if state.Effective != "" {
		t.Fatalf("仅手填且未填时不该退回学到的地址: %+v", state)
	}
}

func TestResolvePhoneAddrFallsBackOnUnknownPolicy(t *testing.T) {
	state := ResolvePhoneAddr("bogus", "192.168.1.99", learned("192.168.1.5"), nil)
	if state.Policy != PolicyLearnFirst {
		t.Fatalf("未知策略应回落到 learnFirst，实际 %s", state.Policy)
	}
	if state.Effective != "192.168.1.5" {
		t.Fatalf("回落后应按 learnFirst 生效: %+v", state)
	}
}

func TestResolvePhoneAddrCarriesHistoryAndManualForUI(t *testing.T) {
	history := []LearnedPhone{learned("192.168.1.5"), learned("192.168.1.6")}
	state := ResolvePhoneAddr(PolicyLearnFirst, "10.0.0.1", learned("192.168.1.5"), history)
	if len(state.Learned) != 2 {
		t.Fatalf("历史应原样带给 UI: %+v", state.Learned)
	}
	if state.Manual != "10.0.0.1" {
		t.Fatalf("手填值应一并展示: %+v", state)
	}
}

// 同时有真机和模拟器在探时，历史要能同时看到两条，而不是来回覆盖。
func TestMergeLearnedKeepsDistinctSourcesAndCounts(t *testing.T) {
	var history []LearnedPhone
	history = MergeLearned(history, LearnedPhone{IP: "192.168.1.5", LastAt: 100})
	history = MergeLearned(history, LearnedPhone{IP: "127.0.0.1", LastAt: 200})
	if len(history) != 2 {
		t.Fatalf("两个不同来源应都留下: %+v", history)
	}
	// 最新的在最前，生效地址取它。
	if history[0].IP != "127.0.0.1" {
		t.Fatalf("最新来源应排最前: %+v", history)
	}

	// 同一地址再探只累加计数与时间，不重复占位。
	history = MergeLearned(history, LearnedPhone{IP: "192.168.1.5", LastAt: 300})
	if len(history) != 2 {
		t.Fatalf("重复地址不该新增条目: %+v", history)
	}
	if history[0].IP != "192.168.1.5" || history[0].Count != 2 {
		t.Fatalf("重复探针应累加计数并置顶: %+v", history[0])
	}
	if history[0].FirstAt != 100 || history[0].LastAt != 300 {
		t.Fatalf("首见时间应保留、最近时间应更新: %+v", history[0])
	}
}

func TestMergeLearnedCapsHistoryLength(t *testing.T) {
	var history []LearnedPhone
	for i := 0; i < MaxLearnedHistory+4; i++ {
		history = MergeLearned(history, LearnedPhone{IP: "10.0.0." + string(rune('1'+i)), LastAt: int64(i)})
	}
	if len(history) != MaxLearnedHistory {
		t.Fatalf("历史长度应截到 %d，实际 %d", MaxLearnedHistory, len(history))
	}
}

// 生效地址连不上时得有退路，否则手填优先 + 手机换了地址就把会话锁死：
// 生效值永远是那个连不上的手填地址，后来真探进来的手机反而没人去连。
func TestPhoneAddrStateAlternate(t *testing.T) {
	history := []LearnedPhone{learned("192.168.1.5")}

	manualFirst := ResolvePhoneAddr(PolicyManualFirst, "192.168.1.99", learned("192.168.1.5"), history)
	alt, source := manualFirst.Alternate()
	if alt != "192.168.1.5" || source != AddrLearned {
		t.Fatalf("手填优先的退路应是学到的地址: %q/%s", alt, source)
	}

	learnFirst := ResolvePhoneAddr(PolicyLearnFirst, "192.168.1.99", learned("192.168.1.5"), history)
	alt, source = learnFirst.Alternate()
	if alt != "192.168.1.99" || source != AddrManual {
		t.Fatalf("自动学习优先的退路应是手填地址: %q/%s", alt, source)
	}

	// 排他策略没有退路 —— 那正是用户选它们的原因。
	for _, policy := range []PhoneAddrPolicy{PolicyManualOnly, PolicyLearnOnly} {
		state := ResolvePhoneAddr(policy, "192.168.1.99", learned("192.168.1.5"), history)
		if alt, _ := state.Alternate(); alt != "" {
			t.Fatalf("%s 不该有退路，实际 %q", policy, alt)
		}
	}

	// 还没有生效地址时谈不上退路。
	pending := ResolvePhoneAddr(PolicyLearnFirst, "", LearnedPhone{}, nil)
	if alt, _ := pending.Alternate(); alt != "" {
		t.Fatalf("等待状态不该有退路，实际 %q", alt)
	}
}

func TestPolicyAndSourceLabels(t *testing.T) {
	labels := map[PhoneAddrPolicy]string{
		PolicyLearnFirst:  "自动学习优先",
		PolicyManualFirst: "手填优先",
		PolicyLearnOnly:   "仅自动学习",
		PolicyManualOnly:  "仅手填",
	}
	for policy, want := range labels {
		if got := policy.Label(); got != want {
			t.Fatalf("%s 标签为 %q，期望 %q", policy, got, want)
		}
		if !policy.Valid() {
			t.Fatalf("%s 应是合法策略", policy)
		}
	}
	if PhoneAddrPolicy("x").Valid() {
		t.Fatal("未知策略不该判为合法")
	}
	if !PolicyLearnFirst.UsesLearned() || !PolicyLearnFirst.UsesManual() {
		t.Fatal("learnFirst 应同时用到两个来源")
	}
	if PolicyLearnOnly.UsesManual() || !PolicyManualOnly.UsesManual() {
		t.Fatal("UsesManual 判断有误")
	}
	if !PolicyLearnOnly.UsesLearned() || PolicyManualOnly.UsesLearned() {
		t.Fatal("UsesLearned 判断有误")
	}

	sources := map[PhoneAddrSource]string{
		AddrLearned: "自动学习",
		AddrManual:  "手动填写",
		AddrPending: "等待探针",
	}
	for source, want := range sources {
		if got := source.Label(); got != want {
			t.Fatalf("%s 标签为 %q，期望 %q", source, got, want)
		}
	}
}
