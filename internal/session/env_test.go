package session

import (
	"strings"
	"testing"
)

// env 造一个 os.LookupEnv 形状的查表函数。
func env(pairs map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := pairs[name]
		return value, ok
	}
}

func TestApplyEnvNoopWhenNothingSet(t *testing.T) {
	cfg := DefaultConfig()
	before := cfg
	applied, err := cfg.ApplyEnv(env(nil))
	if err != nil {
		t.Fatalf("没设环境变量不该出错: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("没设环境变量不该有覆盖: %+v", applied)
	}
	if cfg != before {
		t.Fatal("配置不该被动过")
	}
}

// 这条是整个功能的主用法：Clash TUN 环境下点名手机 IP，让它真的生效。
// 默认策略是「自动学习优先」，光填地址会被探针学到的地址盖掉 —— 那正是要避开的。
func TestApplyEnvPhoneHostImpliesManualFirst(t *testing.T) {
	cfg := DefaultConfig()
	applied, err := cfg.ApplyEnv(env(map[string]string{EnvPhoneHost: " 192.168.1.20 "}))
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if cfg.PhoneHost != "192.168.1.20" {
		t.Fatalf("地址应被去空白后写入，实际 %q", cfg.PhoneHost)
	}
	if cfg.PhoneAddrPolicy != PolicyManualFirst {
		t.Fatalf("只点名地址时应切到手填优先，实际 %s", cfg.PhoneAddrPolicy)
	}
	if len(applied) != 1 || applied[0].Name != EnvPhoneHost {
		t.Fatalf("应报告一条覆盖: %+v", applied)
	}
	if !strings.Contains(applied[0].Note, EnvPhonePolicy) {
		t.Fatalf("顺带改了策略这件事必须说出来: %q", applied[0].Note)
	}
}

// 显式给了策略就以它为准，不能被「点名地址」这条隐含规则覆盖掉。
func TestApplyEnvExplicitPolicyWins(t *testing.T) {
	cfg := DefaultConfig()
	if _, err := cfg.ApplyEnv(env(map[string]string{
		EnvPhoneHost:   "192.168.1.20",
		EnvPhonePolicy: string(PolicyManualOnly),
	})); err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if cfg.PhoneAddrPolicy != PolicyManualOnly {
		t.Fatalf("显式策略应保留，实际 %s", cfg.PhoneAddrPolicy)
	}

	// 只给策略、不给地址也应生效（比如只想关掉手填）。
	only := DefaultConfig()
	if _, err := only.ApplyEnv(env(map[string]string{EnvPhonePolicy: string(PolicyLearnOnly)})); err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if only.PhoneAddrPolicy != PolicyLearnOnly {
		t.Fatalf("策略未生效: %s", only.PhoneAddrPolicy)
	}
}

func TestApplyEnvBindHosts(t *testing.T) {
	cfg := DefaultConfig()
	applied, err := cfg.ApplyEnv(env(map[string]string{
		EnvProbeBind: "en0",
		EnvDialBind:  "192.168.1.5",
	}))
	if err != nil {
		t.Fatalf("网卡名与 IP 都该被接受: %v", err)
	}
	if cfg.ProbeBindHost != "en0" || cfg.DialBindHost != "192.168.1.5" {
		t.Fatalf("绑定地址未写入: probe=%q dial=%q", cfg.ProbeBindHost, cfg.DialBindHost)
	}
	if len(applied) != 2 {
		t.Fatalf("两条覆盖都要报告: %+v", applied)
	}
}

// 空值等于「取消这次覆盖」，不能被当成「把地址清空」。
func TestApplyEnvTreatsEmptyValueAsUnset(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PhoneHost = "192.168.1.20"
	applied, err := cfg.ApplyEnv(env(map[string]string{EnvPhoneHost: "   "}))
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("空值不算覆盖: %+v", applied)
	}
	if cfg.PhoneHost != "192.168.1.20" {
		t.Fatalf("原值应保留，实际 %q", cfg.PhoneHost)
	}
}

func TestApplyEnvRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"未知策略", map[string]string{EnvPhonePolicy: "whatever"}, EnvPhonePolicy},
		{"地址带端口", map[string]string{EnvPhoneHost: "192.168.1.20:10922"}, "端口"},
		{"地址带 URL", map[string]string{EnvDialBind: "http://192.168.1.5"}, "地址本身"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			_, err := cfg.ApplyEnv(env(tc.vars))
			if err == nil {
				t.Fatal("非法值应被拒绝，而不是拼进地址后拿一句拨号失败")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误应说清问题在哪，实际 %v", err)
			}
		})
	}
}

// 环境变量套完之后仍要能通过完整校验，否则等于把错误推给下一步。
func TestApplyEnvResultNormalizes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = ModeHU
	cfg.PhoneHost = ""
	if _, err := cfg.ApplyEnv(env(map[string]string{
		EnvPhoneHost: "192.168.1.20",
		EnvProbeBind: "en0",
		EnvDialBind:  "en0",
	})); err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("套完环境变量的配置应合法: %v", err)
	}
	if cfg.ProbeBindHost != "en0" {
		t.Fatalf("归一化不该把网卡名冲掉，实际 %q", cfg.ProbeBindHost)
	}
}
