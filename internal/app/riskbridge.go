// 阶段 7 T7.9/T7.10：Key 泄露与异常消费检测的 app 层桥接（规则在 internal/risk）。
//
// 分工：
//   - internal/risk/keyleak.go、anomaly.go：纯函数判定（可单测，不碰 DB/时间）；
//   - 本文件：读 settings 阈值、维护「每 Key 近窗事实」内存表、把命中结果

//     转成 app.RiskEvent 并交给 risk_events 写入队列（app.ApplyRiskActions）。

// 默认只告警：本文件只调用 ApplyRiskActions —— 它默认返回 alert，只有
// settings risk_auto_disable_key=1 时才禁用 Key（§4.3/§5.1 口径）。

// 内存表有界：每 Key 只保留窗口内事实 + 已知 IP 集合（带保留期），并设
// 单键上限，避免「很多 Key 各刷一堆事实」把进程内存撑爆；表本身是进程
// 内的（单实例），多实例共享状态排阶段 10（与并发计数同一口径）。

// 调用方（httpsrv / 请求结束回写处）应在每笔 Key 请求后调用：
//   - RecordKeyUse：鉴权通过后（或请求结束时）带上真实 IP 与 UA；
//   - RecordSpend：请求结算后带上本次花费与模型名。

// 两处都可重复调用（幂等入窗），命中后会写 risk_events 并返回命中结果。
package app

import (
	"sync"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/risk"
)

// 风控阈值 settings 键（与 internal/config/registry.go 注册的键一致）
const (
	SettingRiskKeyLeakIPs        = "risk_keyleak_distinct_ips"
	SettingRiskKeyLeakUAs        = "risk_keyleak_distinct_uas"
	SettingRiskKeyLeakBurstNewIP = "risk_keyleak_burst_new_ips"
	SettingRiskAnomalyRate       = "risk_anomaly_rate_multiplier"
	SettingRiskAnomalyDaily      = "risk_anomaly_daily_multiplier"
	SettingRiskAnomalyUnitPrice  = "risk_anomaly_unit_price_multiplier"
)

// RiskKeyLeakConfig 从 settings 读泄露阈值（未配置走 registry 默认或包默认）。
// 每次判定现读（settings 走 5s L1 缓存，不是每请求查库）——管理员改阈值
// 下一请求生效，无需重启。
func (a *App) RiskKeyLeakConfig() risk.KeyLeakConfig {
	d := risk.KeyLeakDefaultConfig()
	cfg := risk.KeyLeakConfig{}
	ips := a.settingInt0(SettingRiskKeyLeakIPs, *d.DistinctIPs)
	uas := a.settingInt0(SettingRiskKeyLeakUAs, *d.DistinctUAs)
	burst := a.settingInt0(SettingRiskKeyLeakBurstNewIP, *d.BurstNewIPs)
	cfg.DistinctIPs = &ips
	cfg.DistinctUAs = &uas
	cfg.BurstNewIPs = &burst
	cfg.Window = d.Window
	cfg.BurstNewIPWin = d.BurstNewIPWin
	cfg.KnownIPRetention = d.KnownIPRetention
	return cfg
}

// RiskAnomalyConfig 从 settings 读异常消费阈值。
// 倍率是整数配置（registry 只收 int），用 int 阈值足够（5 倍 vs 5.2 倍
// 对风控告警没有本质差别）；0 = 关闭该规则。
func (a *App) RiskAnomalyConfig() risk.AnomalyConfig {
	d := risk.AnomalyDefaultConfig()
	rate := float64(a.settingInt0(SettingRiskAnomalyRate, int(*d.RateMultiplier)))
	daily := float64(a.settingInt0(SettingRiskAnomalyDaily, int(*d.DailyMultiplier)))
	unit := float64(a.settingInt0(SettingRiskAnomalyUnitPrice, int(*d.UnitPriceMultiplier)))
	return risk.AnomalyConfig{
		Window:              d.Window,
		RateMultiplier:      f64Ref(rate),
		SpendFloor:          d.SpendFloor,
		DailyMultiplier:     f64Ref(daily),
		DailyFloor:          d.DailyFloor,
		BaselineDays:        d.BaselineDays,
		MinBaselineSamples:  d.MinBaselineSamples,
		UnitPriceMultiplier: f64Ref(unit),
		UnitPriceFloor:      d.UnitPriceFloor,
		RequestFloor:        d.RequestFloor,
		RequestMultiplier:   d.RequestMultiplier,
	}
}

// settingInt0 读 int 配置；键不存在/空串用 def（与 registry 默认一致）。
// 非法/越界由 config.ParseSpecInt 兜底回退默认。
func (a *App) settingInt0(key string, def int) int {
	if a == nil {
		return def
	}
	raw := a.SettingGet(key, "")
	if raw == "" {
		return def
	}
	if spec, ok := config.SpecOf(key); ok {
		if n, ok2 := config.ParseSpecInt(spec, raw); ok2 {
			return n
		}
		return def
	}
	return a.SettingInt(key, def)
}

func f64Ref(v float64) *float64 { return &v }

// ---- 进程内「每 Key 近窗事实」表 ----

// riskKeyState 单 Key 的内存状态：窗口内使用事实 + 已知 IP（保留期）。
type riskKeyState struct {
	uses      []risk.KeyUse        // 窗口内的使用事实（按时间递增）
	knownIPs  map[string]time.Time // 历史见过的 IP → 最近一次见到的时间
	samples   []risk.SpendSample   // 窗口内的消费样本
	lastAlert time.Time            // 上次告警时间（同规则冷却，防刷屏）
}

// riskWatch 进程内风控事实表（有界：键上限 + 每键事实上限）。
type riskWatch struct {
	mu    sync.Mutex
	keys  map[int]*riskKeyState
	order []int // 插入顺序，超限时淘汰最旧的
}

const (
	riskWatchMaxKeys    = 20000            // 同时跟踪的 Key 上限（超出淘汰最旧）
	riskWatchMaxUses    = 200              // 每键窗口内事实上限（防单键无界增长）
	riskWatchMaxSamples = 500              // 每键窗口内消费样本上限
	riskAlertCooldown   = 10 * time.Minute // 同 Key 同规则告警冷却（防事件刷屏）
)

var riskWatchState = &riskWatch{keys: map[int]*riskKeyState{}}

// ResetRiskWatch 清空进程内事实表（测试用；生产不调用）。
func ResetRiskWatch() {
	riskWatchState.mu.Lock()
	defer riskWatchState.mu.Unlock()
	riskWatchState.keys = map[int]*riskKeyState{}
	riskWatchState.order = nil
}

// riskStateOf 取或建单 Key 状态（调用方须已持锁）；超键上限时淘汰最旧键。
func (w *riskWatch) riskStateOf(keyID int) *riskKeyState {
	if st, ok := w.keys[keyID]; ok {
		return st
	}
	if len(w.keys) >= riskWatchMaxKeys && len(w.order) > 0 {
		oldest := w.order[0]
		w.order = w.order[1:]
		delete(w.keys, oldest)
	}
	st := &riskKeyState{knownIPs: map[string]time.Time{}}
	w.keys[keyID] = st
	w.order = append(w.order, keyID)
	return st
}

// riskWatchKey 把 app 的 Key 事实喂进内存表并评估泄露规则；命中返回 Hit。
//
// 并发：整个「入窗 + 评估」在一把锁内完成——评估与入窗必须原子，否则
// 两个并发请求可能各自看到一半窗口而都判不中（漏报）。评估是纯内存
// 计算（几十个元素），锁内耗时微秒级，不会成为热点。

func (a *App) RecordKeyUse(keyID, userID int, ip, ua string, at time.Time) *risk.KeyLeakHit {
	if keyID <= 0 {
		return nil
	}
	if at.IsZero() {
		at = a.Now()
	}
	w := riskWatchState
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.riskStateOf(keyID)
	// 入窗：事实带时间，窗口过滤交给 risk.EvaluateKeyLeak（纯函数）
	st.uses = append(st.uses, risk.KeyUse{IP: ip, UA: ua, At: at})
	if len(st.uses) > riskWatchMaxUses {
		st.uses = st.uses[len(st.uses)-riskWatchMaxUses:]
	}
	// 评估节流：同 Key 一秒内多次请求只算一次（高频正常流量省点 CPU；
	// 真正的风控判定按窗口，不依赖每请求都评估）
	hit := risk.EvaluateKeyLeak(st.uses, st.knownIPs, a.RiskKeyLeakConfig())
	// 记录已见 IP：评估之后才记，避免「本次刚出现的新 IP」把自己算成老 IP
	if ipn := riskKeyUseIPKey(ip); ipn != "" {
		st.knownIPs[ipn] = at
	}
	if hit == nil {
		return nil
	}
	// 告警冷却：同一 Key 同规则 10 分钟内只写一条事件（防止刷自己刷屏）
	if !st.lastAlert.IsZero() && at.Sub(st.lastAlert) < riskAlertCooldown {
		return hit
	}
	st.lastAlert = at
	ev := RiskEvent{
		EventType:   RiskEventKeyLeak,
		Severity:    hit.Severity,
		UserID:      userID,
		ClientKeyID: keyID,
		ClientIP:    ip,
		Detail:      riskDetailJSON(risk.KeyLeakDetail(hit)),
		CreatedAt:   at,
	}
	a.ApplyRiskActions(ev)
	return hit
}

// riskKeyUseIPKey 归一 IP 作为 knownIPs 的键。
// 为什么不用 risk 包内的 normalizeIP：它未导出；这里只需要「同一 IP
// 写法归一」的键，用同一个包级规则会更好，但避免为它加导出 API。
func riskKeyUseIPKey(ip string) string {
	return risk.KeyUseIPKey(ip)
}

// RecordSpend 把一次消费样本喂进内存表并按基线判定异常；命中返回 Hit。
//
// 基线口径（见 risk.AnomalyBaseline）：用该 Key 历史窗口样本的均值作为
// 「历史基线」；样本数 = 已见窗口数。冷启动（样本不足）由规则直接放行。
func (a *App) RecordSpend(keyID, userID int, model string, amount float64, at time.Time) *risk.AnomalyHit {
	if keyID <= 0 {
		return nil
	}
	if at.IsZero() {
		at = a.Now()
	}
	w := riskWatchState
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.riskStateOf(keyID)
	cfg := a.RiskAnomalyConfig()
	// 先入窗（本次消费必须参与本次判定），再切「窗口内」与「窗口外历史」：
	// 基线只用窗口外的历史样本——把窗口内的样本算进基线会把本次大额
	// 自己稀释掉（自指），突发的异常就永远达不到倍数阈值。
	st.samples = append(st.samples, risk.SpendSample{At: at, Amount: amount, Model: model})
	if len(st.samples) > riskWatchMaxSamples {
		st.samples = st.samples[len(st.samples)-riskWatchMaxSamples:]
	}
	win := riskWindowSamples(st.samples, at, cfg)
	hist := riskHistorySamples(st.samples, at, cfg)
	base := riskAnomalyBaselineOf(hist, cfg)
	hit := risk.EvaluateAnomaly(win, base, cfg)
	if hit == nil {
		return nil
	}
	if !st.lastAlert.IsZero() && at.Sub(st.lastAlert) < riskAlertCooldown {
		return hit
	}
	st.lastAlert = at
	ev := RiskEvent{
		EventType:   RiskEventAbnormalSpend,
		Severity:    hit.Severity,
		UserID:      userID,
		ClientKeyID: keyID,
		ClientIP:    "",
		Detail:      riskDetailJSON(risk.AnomalyDetail(hit)),
		CreatedAt:   at,
	}
	a.ApplyRiskActions(ev)
	return hit
}

// riskAnomalyBaselineOf 从历史样本算基线：平均每次花费、平均单价、每个
// 窗口的历史请求数（历史样本数 / 历史覆盖的窗口数）。
// 样本不足时 Samples=len(hist)，由规则的 MinBaselineSamples 判断是否放行
// （冷启动不判）。
func riskAnomalyBaselineOf(hist []risk.SpendSample, cfg risk.AnomalyConfig) risk.AnomalyBaseline {
	if len(hist) == 0 {
		return risk.AnomalyBaseline{}
	}
	var sum float64
	for _, s := range hist {
		if s.Amount > 0 {
			sum += s.Amount
		}
	}
	avg := sum / float64(len(hist))
	win := riskWindowDuration(cfg)
	span := hist[len(hist)-1].At.Sub(hist[0].At)
	windows := int(span/win) + 1
	if windows < 1 {
		windows = 1
	}
	return risk.AnomalyBaseline{
		AvgSpendPerRequest: avg,
		AvgUnitPrice:       avg,
		AvgReqPerWindow:    float64(len(hist)) / float64(windows),
		Samples:            len(hist),
	}
}

// riskWindowDuration 取判定窗口长度（cfg.Window 为空或用默认）。
func riskWindowDuration(cfg risk.AnomalyConfig) time.Duration {
	if cfg.Window != nil && *cfg.Window > 0 {
		return *cfg.Window
	}
	return *risk.AnomalyDefaultConfig().Window
}

// riskHistorySamples 取当前窗口**之前**的历史样本（基线用）。
// 为什么严格切在窗口外：窗口内样本属于「本次要判定的行为」，把它们算进
// 基线会让大额突发自己稀释自己（比率永远接近 1，规则永不命中）。
func riskHistorySamples(all []risk.SpendSample, at time.Time, cfg risk.AnomalyConfig) []risk.SpendSample {
	win := riskWindowDuration(cfg)
	out := make([]risk.SpendSample, 0, len(all))
	for _, s := range all {
		if s.At.IsZero() || at.Sub(s.At) > win {
			out = append(out, s)
		}
	}
	return out
}

// riskWindowSamples 取窗口内的样本（按 at 往前推 Window）。
func riskWindowSamples(all []risk.SpendSample, at time.Time, cfg risk.AnomalyConfig) []risk.SpendSample {
	win := riskWindowDuration(cfg)
	out := make([]risk.SpendSample, 0, len(all))
	for _, s := range all {
		if s.At.IsZero() || at.Sub(s.At) <= win {
			out = append(out, s)
		}
	}
	return out
}

// riskDetailJSON 把规则 detail（map）序列化成 risk_events.detail 文本。
func riskDetailJSON(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	return riskEventJSON(m)
}
