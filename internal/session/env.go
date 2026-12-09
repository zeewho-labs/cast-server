package session

import (
	"fmt"
	"strings"
)

// 环境变量入口：在进程起来之前就把地址钉死。
//
// 为什么需要它。GUI 是双击启动的，没有命令行可用；而「本机开着 Clash TUN」这类环境
// 必须在启动那一刻就定好地址 —— 等窗口起来再改配置，启动那一轮探测已经打完，日志里
// 也已经写满被隧道带偏的候选。这几个变量对 GUI 与 cmd/serve 同时生效；cmd/serve 上
// 显式给出的命令行参数优先级更高（显式 > 环境变量 > 出厂默认）。
const (
	// EnvPhoneHost 手动指定手机 IP，绕开「等探针学习」那条路。
	EnvPhoneHost = "ZEEHO_CAST_PHONE_HOST"
	// EnvPhonePolicy 手机地址来源策略，取值同 PhoneAddrPolicy。
	EnvPhonePolicy = "ZEEHO_CAST_PHONE_POLICY"
	// EnvProbeBind 探针口监听地址，可填 IP 或网卡名（en0）。
	EnvProbeBind = "ZEEHO_CAST_PROBE_BIND"
	// EnvDialBind 回连手机时绑定的本地源地址，可填 IP 或网卡名（en0）。
	EnvDialBind = "ZEEHO_CAST_DIAL_BIND"
)

// EnvOverride 是一条已经生效的环境变量覆盖。
//
// 这个包不认识 obs，所以只把清单交出去、由调用方打印：「谁把配置改成了这样」必须
// 出现在用户看得到的那份日志里，而 GUI 与 CLI 的出口不是同一个。
type EnvOverride struct {
	Name  string
	Value string
	// Note 解释这条覆盖顺带做了什么，可能为空。
	Note string
}

func (o EnvOverride) String() string {
	if o.Note == "" {
		return o.Name + "=" + o.Value
	}
	return fmt.Sprintf("%s=%s（%s）", o.Name, o.Value, o.Note)
}

// ApplyEnv 把上面几个环境变量套到配置上，返回已生效的清单。
//
// lookup 就是 os.LookupEnv 的形状，注入进来是为了单测不改进程环境。空值等于没设：
// 导出一个空变量的意思是「取消这次覆盖」，而不是「把地址清空」。出错时前面几条已经
// 生效的仍然返回，调用方要连同错误一起报出来，否则用户看到的是一份说不清来历的配置。
func (c *Config) ApplyEnv(lookup func(string) (string, bool)) ([]EnvOverride, error) {
	value := func(name string) string {
		raw, ok := lookup(name)
		if !ok {
			return ""
		}
		return strings.TrimSpace(raw)
	}

	var applied []EnvOverride
	policy := value(EnvPhonePolicy)
	if policy != "" {
		parsed := PhoneAddrPolicy(policy)
		if !parsed.Valid() {
			return applied, fmt.Errorf("session: %s=%q 不是已知策略（learnFirst|manualFirst|learnOnly|manualOnly）",
				EnvPhonePolicy, policy)
		}
		c.PhoneAddrPolicy = parsed
		applied = append(applied, EnvOverride{Name: EnvPhonePolicy, Value: policy, Note: parsed.Label()})
	}

	if host := value(EnvPhoneHost); host != "" {
		clean, err := NormalizeHost("手机地址", host)
		if err != nil {
			return applied, fmt.Errorf("session: %s：%w", EnvPhoneHost, err)
		}
		c.PhoneHost = clean
		note := "回连这台手机"
		// 点名了手机 IP 却没说策略时，得让这个地址真的生效：默认的 learnFirst 下探针
		// 学到的地址会把它盖掉，而在 Clash TUN 这种环境里学到的那个恰恰可能是被隧道
		// 带偏的地址 —— 那就等于白指定。手填优先仍保留自动学习作兜底，要完全不理探针
		// 就显式设 ZEEHO_CAST_PHONE_POLICY=manualOnly。
		if policy == "" {
			c.PhoneAddrPolicy = PolicyManualFirst
			note = "未同时指定 " + EnvPhonePolicy + "，已切到「手填优先」，自动学习只作兜底"
		}
		applied = append(applied, EnvOverride{Name: EnvPhoneHost, Value: clean, Note: note})
	}

	for _, item := range []struct {
		name  string
		field *string
		what  string
		note  string
	}{
		{EnvProbeBind, &c.ProbeBindHost, "探针监听地址", "探针口只在这张网卡/地址上监听"},
		{EnvDialBind, &c.DialBindHost, "回连源地址", "回连手机时绑定这个本地源地址"},
	} {
		raw := value(item.name)
		if raw == "" {
			continue
		}
		clean, err := NormalizeHost(item.what, raw)
		if err != nil {
			return applied, fmt.Errorf("session: %s：%w", item.name, err)
		}
		*item.field = clean
		applied = append(applied, EnvOverride{Name: item.name, Value: clean, Note: item.note})
	}
	return applied, nil
}
