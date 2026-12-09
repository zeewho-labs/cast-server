package main

import (
	"errors"
	"strings"
	"testing"
)

func TestEnvAllowsMulti(t *testing.T) {
	off := []string{"", "0", "false", "FALSE", "no", "off"}
	for _, v := range off {
		if envAllowsMulti(v) {
			t.Errorf("envAllowsMulti(%q) = true，应为 false", v)
		}
	}
	// 这个开关是给被挡在门外的人用的，写了内容就算数，不该因为拼写挑剔而失效。
	on := []string{"1", "true", "yes", "on", "y", "please"}
	for _, v := range on {
		if !envAllowsMulti(v) {
			t.Errorf("envAllowsMulti(%q) = false，应为 true", v)
		}
	}
}

func TestPlanSingleInstanceEnablesLockByDefault(t *testing.T) {
	for _, state := range []lockState{lockStateFree, lockStateUnknown} {
		plan := planSingleInstance("", lockProbe{state: state})
		if !plan.enable {
			t.Errorf("state=%v: 应当启用单实例锁", state)
		}
		if plan.notice != "" {
			t.Errorf("state=%v: 没事就别说话，得到 %q", state, plan.notice)
		}
	}
}

func TestPlanSingleInstanceHeldStillLocksButExplains(t *testing.T) {
	plan := planSingleInstance("", lockProbe{state: lockStateHeld, path: "/tmp/x.lock"})
	// 仍要把锁交给 Wails：唯一能把已有窗口带到前台的就是它那条通知链路。
	if !plan.enable {
		t.Fatal("已有实例时仍应启用单实例锁，否则第二份会真的跑起来")
	}
	if plan.notice == "" {
		t.Fatal("这份实例马上就静默退出了，必须在退出前留下解释")
	}
	if plan.inWindow {
		t.Error("这份实例不会有窗口，没必要往它的 UI 日志里写")
	}
	if !strings.Contains(plan.notice, envAllowMulti) {
		t.Errorf("提示里要带上逃生开关的名字，得到 %q", plan.notice)
	}
}

func TestPlanSingleInstanceUnusableFailsOpen(t *testing.T) {
	probe := lockProbe{state: lockStateUnusable, path: "/nope/x.lock", err: errors.New("permission denied")}
	plan := planSingleInstance("", probe)
	// 锁坏了要放行：被静默挡住的用户没有任何线索，而多开至少是看得见、有告警的。
	if plan.enable {
		t.Fatal("锁不可用时不能再把锁交给 Wails，否则本次启动会被静默挡掉")
	}
	if !plan.inWindow {
		t.Error("这份实例会有窗口，警告必须进 UI 日志")
	}
	if !strings.Contains(plan.notice, probe.path) || !strings.Contains(plan.notice, "permission denied") {
		t.Errorf("提示里要写清是哪个文件、为什么，得到 %q", plan.notice)
	}
}

func TestPlanSingleInstanceEnvOverridesEverything(t *testing.T) {
	for _, state := range []lockState{lockStateFree, lockStateHeld, lockStateUnusable, lockStateUnknown} {
		plan := planSingleInstance("1", lockProbe{state: state})
		if plan.enable {
			t.Errorf("state=%v: 用户显式要求多开时不该再上锁", state)
		}
		if !plan.inWindow || plan.notice == "" {
			t.Errorf("state=%v: 多开的后果（端口顺延）必须让用户看见", state)
		}
	}
}
