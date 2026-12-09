package session

// PhoneAddrPolicy 决定车机模拟器怎么挑手机地址。
//
// 车机**只能从探针入站连接的源地址**得知手机在哪：手机先探 HU:10930，车机才反过来
// 连手机的 10922/10921/10920（docs/01easyconn_cast/03-线协议速查.md §5）。真车没有
// 别的途径拿到手机 IP，所以模拟器照做——自动学习是主路径，手填只是覆盖或兜底。
type PhoneAddrPolicy string

const (
	// PolicyLearnFirst 优先用探针学到的地址，没学到就退回手填，两者都没有就等探针。默认。
	PolicyLearnFirst PhoneAddrPolicy = "learnFirst"
	// PolicyManualFirst 优先用手填地址，没填才用学到的。
	PolicyManualFirst PhoneAddrPolicy = "manualFirst"
	// PolicyLearnOnly 只认探针学到的地址，忽略手填（真机联调最干净的模式）。
	PolicyLearnOnly PhoneAddrPolicy = "learnOnly"
	// PolicyManualOnly 只认手填地址，不等探针（回放/定点调试用）。
	PolicyManualOnly PhoneAddrPolicy = "manualOnly"
)

// Label 返回中文标签。
func (p PhoneAddrPolicy) Label() string {
	switch p {
	case PolicyManualFirst:
		return "手填优先"
	case PolicyLearnOnly:
		return "仅自动学习"
	case PolicyManualOnly:
		return "仅手填"
	default:
		return "自动学习优先"
	}
}

// Valid 判断是否是已知策略。
func (p PhoneAddrPolicy) Valid() bool {
	switch p {
	case PolicyLearnFirst, PolicyManualFirst, PolicyLearnOnly, PolicyManualOnly:
		return true
	default:
		return false
	}
}

// UsesLearned 表示该策略是否会用到自动学习的地址。
func (p PhoneAddrPolicy) UsesLearned() bool { return p != PolicyManualOnly }

// UsesManual 表示该策略是否会用到手填地址。
func (p PhoneAddrPolicy) UsesManual() bool { return p != PolicyLearnOnly }

// PhoneAddrSource 说明当前生效的手机地址是怎么来的。
type PhoneAddrSource string

const (
	// AddrLearned 来自探针入站连接的源地址。
	AddrLearned PhoneAddrSource = "learned"
	// AddrManual 来自配置里手填的 phoneHost。
	AddrManual PhoneAddrSource = "manual"
	// AddrPending 还没有可用地址，正在等手机来探。
	AddrPending PhoneAddrSource = "pending"
)

// Label 返回中文标签。
func (s PhoneAddrSource) Label() string {
	switch s {
	case AddrLearned:
		return "自动学习"
	case AddrManual:
		return "手动填写"
	default:
		return "等待探针"
	}
}

// LearnedPhone 是一次成功探针握手留下的手机身份与地址。
type LearnedPhone struct {
	IP          string `json:"ip"`
	PhoneType   string `json:"phoneType"`
	PackageName string `json:"packageName"`
	Transport   int    `json:"transport"`
	// ProbePort 是手机探到的那个探针端口（bind 冲突时会顺延）。
	ProbePort int `json:"probePort"`
	// FirstAt / LastAt 是该地址首次与最近一次探针时间（Unix 毫秒）。
	FirstAt int64 `json:"firstAt"`
	LastAt  int64 `json:"lastAt"`
	// Count 是该地址累计探了几次；同一台手机重连会累加。
	Count int `json:"count"`
}

// MaxLearnedHistory 是保留的不同来源地址上限。
//
// 留一小段历史是为了让 UI 能显示「同时有几台设备在探」，而不是只看到最后一个；
// 生效地址仍然只取最近一次成功探针的那个。
const MaxLearnedHistory = 5

// PhoneAddrState 是推给 UI 的手机地址视图：生效值、来源、策略与历史。
type PhoneAddrState struct {
	Effective string          `json:"effective"`
	Source    PhoneAddrSource `json:"source"`
	Policy    PhoneAddrPolicy `json:"policy"`
	Manual    string          `json:"manual"`
	// Learned 是最近探过的地址，最新在前。
	Learned []LearnedPhone `json:"learned"`
	// Note 用一句话解释当前为什么是这个值，避免用户猜。
	Note string `json:"note"`
}

// ResolvePhoneAddr 按策略在「探针学到的地址」和「手填地址」之间决出生效值。
//
// 纯函数，不做 IO：车机模拟器与 UI 展示都走这一条逻辑，避免两处判断走偏。
// learned 为最近一次成功探针的记录（IP 为空表示还没学到）。
func ResolvePhoneAddr(policy PhoneAddrPolicy, manual string, learned LearnedPhone, history []LearnedPhone) PhoneAddrState {
	if !policy.Valid() {
		policy = PolicyLearnFirst
	}
	state := PhoneAddrState{
		Policy:  policy,
		Manual:  manual,
		Learned: history,
		Source:  AddrPending,
	}
	hasLearned := learned.IP != "" && policy.UsesLearned()
	hasManual := manual != "" && policy.UsesManual()

	switch {
	case policy == PolicyManualFirst && hasManual:
		state.Effective, state.Source = manual, AddrManual
	case hasLearned:
		state.Effective, state.Source = learned.IP, AddrLearned
	case hasManual:
		state.Effective, state.Source = manual, AddrManual
	}

	state.Note = phoneAddrNote(state, learned, manual)
	return state
}

// Alternate 返回生效地址之外还能一试的那个地址，没有就返回空串。
//
// 用途只有一个：生效地址在本次运行里被判定连不上时，别把整场会话卡死在它身上。
// 「仅手填 / 仅自动学习」是排他策略，它们没有备选 —— 那正是用户选它们的原因。
func (s PhoneAddrState) Alternate() (string, PhoneAddrSource) {
	switch s.Source {
	case AddrManual:
		if s.Policy.UsesLearned() && len(s.Learned) > 0 && s.Learned[0].IP != s.Effective {
			return s.Learned[0].IP, AddrLearned
		}
	case AddrLearned:
		if s.Policy.UsesManual() && s.Manual != "" && s.Manual != s.Effective {
			return s.Manual, AddrManual
		}
	}
	return "", AddrPending
}

func phoneAddrNote(state PhoneAddrState, learned LearnedPhone, manual string) string {
	switch state.Source {
	case AddrLearned:
		note := "取自探针入站连接的源地址"
		if learned.PhoneType != "" {
			note += "（" + learned.PhoneType + "）"
		}
		if manual != "" && state.Policy == PolicyLearnFirst {
			note += "；已覆盖手填的 " + manual
		}
		if state.Policy == PolicyLearnOnly && manual != "" {
			note += "；当前策略忽略手填的 " + manual
		}
		return note
	case AddrManual:
		if state.Policy == PolicyManualFirst && learned.IP != "" {
			return "手填优先，忽略了探到的 " + learned.IP
		}
		if state.Policy == PolicyManualOnly {
			return "当前策略只认手填地址，不等探针"
		}
		return "还没探到手机，先用手填地址"
	default:
		if state.Policy == PolicyLearnOnly {
			return "等手机来探 10930；当前策略不使用手填地址"
		}
		return "等手机来探 10930；也可以手填手机 IP 直接连"
	}
}

// MergeLearned 把一次新的探针记录并进历史，返回新历史（最新在前）。
//
// 同一 IP 只累加计数与时间，不重复占位；历史长度截到 MaxLearnedHistory。
// 这样同时有真机和模拟器在探时，UI 能看到两条而不是来回覆盖。
func MergeLearned(history []LearnedPhone, entry LearnedPhone) []LearnedPhone {
	out := make([]LearnedPhone, 0, len(history)+1)
	merged := entry
	merged.Count = 1
	merged.FirstAt = entry.LastAt
	for _, item := range history {
		if item.IP == entry.IP {
			merged.Count = item.Count + 1
			merged.FirstAt = item.FirstAt
			continue
		}
		out = append(out, item)
	}
	out = append([]LearnedPhone{merged}, out...)
	if len(out) > MaxLearnedHistory {
		out = out[:MaxLearnedHistory]
	}
	return out
}
