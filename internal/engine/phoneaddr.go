package engine

import (
	"sync"

	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/session"
)

// phoneRegistry 记住探针学到的手机地址。
//
// 放在引擎而不是角色里，是为了跨会话保留：停止再启动车机模拟器时，不必让手机重新探
// 一次。历史保留最近几个不同来源，便于同时有真机和模拟器在探时看清情况。
type phoneRegistry struct {
	mu      sync.Mutex
	latest  session.LearnedPhone
	history []session.LearnedPhone
}

func (r *phoneRegistry) learn(entry session.LearnedPhone) session.LearnedPhone {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.history = session.MergeLearned(r.history, entry)
	// MergeLearned 把合并后的条目放在最前，取它才带上累计计数与首见时间。
	r.latest = r.history[0]
	return r.latest
}

func (r *phoneRegistry) known() (session.LearnedPhone, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.latest, r.latest.IP != ""
}

func (r *phoneRegistry) snapshot() []session.LearnedPhone {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]session.LearnedPhone, len(r.history))
	copy(out, r.history)
	return out
}

func (r *phoneRegistry) reset() {
	r.mu.Lock()
	r.latest = session.LearnedPhone{}
	r.history = nil
	r.mu.Unlock()
}

func (e *Engine) learnPhone(entry session.LearnedPhone) {
	merged := e.phones.learn(entry)
	if merged.Count > 1 {
		e.reporter.Logf(obs.Debug, obs.TagProbe, "手机 %s 累计探针 %d 次", merged.IP, merged.Count)
	}
	e.pushState()
}

// KnownPhone 返回最近一次从探针学到的手机地址。
func (e *Engine) KnownPhone() (session.LearnedPhone, bool) { return e.phones.known() }

// PhoneHistory 返回最近探过的手机地址列表（最新在前）。
func (e *Engine) PhoneHistory() []session.LearnedPhone { return e.phones.snapshot() }

// ForgetPhones 清空学习记录，用于换设备联调时避免连到上一台。
func (e *Engine) ForgetPhones() session.PhoneAddrState {
	e.phones.reset()
	e.reporter.Logf(obs.Info, obs.TagProbe, "已清空学到的手机地址，等下一次探针重新学习")
	state := e.PhoneAddr()
	e.pushState()
	return state
}

// PhoneAddr 返回当前生效的手机地址视图。
//
// 车机模拟器在跑时以它的会话视图为准（策略与配置都在角色里固化过一次）；
// 没在跑时按当前配置 + 已学习记录现算，好让用户在启动前就知道会连到哪。
func (e *Engine) PhoneAddr() session.PhoneAddrState {
	e.mu.Lock()
	role, cfg := e.huRole, e.cfg
	e.mu.Unlock()
	if role != nil {
		return role.PhoneAddr()
	}
	learned, _ := e.phones.known()
	return session.ResolvePhoneAddr(cfg.PhoneAddrPolicy, cfg.PhoneHost, learned, e.phones.snapshot())
}
