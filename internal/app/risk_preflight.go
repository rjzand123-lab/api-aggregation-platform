package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"

	"aiapigo/internal/risk"
)

type riskScopeKey struct{}
type riskFlightKey struct{}

// RiskScope 由协议入口在选源后写入，记录本次请求的检测配置与基线事实。
//
// 关键点：初始源不在作用域内时，不能在入口就把检测关死——故障转移可能切到
// 「麦块」或免费额度源，那正是必须检查的对象。因此这里保存配置本身，最终
// 发送前按**实际要用的源与密钥**重新判定（见 riskTargetInScope）。
type RiskScope struct {
	Enabled     bool
	AutoBan     bool
	Cfg         ModerationConfig
	Tier        int
	OnFreeDaily bool
	SelfUse     bool
}

// RiskFlight 在一次客户端请求内复用相同最终内容的判定，并记录
// 「本请求已进入检测」「会话证据已累计」，避免预检与出口重复加分。
type RiskFlight struct {
	mu          sync.Mutex
	verdicts    map[[32]byte]*risk.Verdict
	enforced    bool
	accumulated bool
	sessionKey  string
}

func WithRiskRequest(ctx context.Context, scope RiskScope, sessionKey string) context.Context {
	f := &RiskFlight{verdicts: map[[32]byte]*risk.Verdict{}, sessionKey: sessionKey}
	return context.WithValue(context.WithValue(ctx, riskScopeKey{}, scope), riskFlightKey{}, f)
}

// RiskSessionKeyFromContext 取本次请求的会话指纹（由入口写入 RiskFlight）
//
// 供留证层把「同一对话的多次命中」归到一起：只有同一个指纹才能确定两份
// 请求体是包含关系，据此只留最长的那份。
func RiskSessionKeyFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if f, ok := ctx.Value(riskFlightKey{}).(*RiskFlight); ok && f != nil {
		return f.sessionKey
	}
	return ""
}

// RiskScopeFromContext 供 HTTP 层读取最终处置配置。
func RiskScopeFromContext(ctx context.Context) RiskScope {
	if ctx != nil {
		if s, ok := ctx.Value(riskScopeKey{}).(RiskScope); ok {
			return s
		}
	}
	return RiskScope{}
}

// riskTargetInScope 按真正要发送的源与密钥判定是否检测。
//
// 用精确密钥而不是「候选集合里任一命中」：这里已经知道这一把钥匙是谁，
// 用候选集合会在换到白名单外账号时仍然全量扫描，也会让白名单失去意义。
func (a *App) riskTargetInScope(scope RiskScope, src, sk map[string]any) bool {
	// 没有具体密钥时（如调用方只做预检）用入口已算好的结论：
	// 入口那次已经按候选账号集合判定过，不能再查库重算。
	if sk == nil {
		return scope.Enabled
	}
	keyIDs := []int{}
	if id := intOf(sk, "id"); id > 0 {
		keyIDs = append(keyIDs, id)
	}
	return ModerationInScope(scope.Cfg, intOf(src, "id"), scope.Tier, keyIDs,
		scope.OnFreeDaily, strOf(src, "name"))
}

// RiskAssess 解析并判定即将发送的内容。返回 nil 表示本次请求不需要检测；
// 返回结论时调用方必须依据 Action 决定是否拦截。
//
// payload 非空时以**实际序列化字节**为准：协议转换会重写字段、注入工具调用、
// 甚至产出二进制帧，只看转换前的 map 会漏掉真正发出去的内容。
func (a *App) RiskAssess(ctx context.Context, src, sk map[string]any, body map[string]any,
	payload []byte, protocol string) *risk.Verdict {
	scope, hasScope := RiskScopeFromContext(ctx), false
	var flight *RiskFlight
	if ctx != nil {
		if s, ok := ctx.Value(riskScopeKey{}).(RiskScope); ok {
			scope, hasScope = s, true
		}
		flight, _ = ctx.Value(riskFlightKey{}).(*RiskFlight)
	}
	if hasScope && scope.SelfUse {
		return nil
	}
	enabled := true
	if hasScope {
		enabled = scope.Enabled
		if !enabled && flight != nil {
			flight.mu.Lock()
			enabled = flight.enforced
			flight.mu.Unlock()
		}
		if !enabled {
			enabled = a.riskTargetInScope(scope, src, sk)
		}
	}
	if !enabled {
		return nil
	}
	if flight != nil {
		flight.mu.Lock()
		flight.enforced = true
		flight.mu.Unlock()
	}

	key, cacheable := riskCacheKey(payload, body)
	if flight != nil && cacheable {
		flight.mu.Lock()
		cached := flight.verdicts[key]
		flight.mu.Unlock()
		if cached != nil {
			return cached
		}
	}

	req := riskParseFinal(body, payload, protocol)
	// 技术手册类模块按**实际源**定向启用：它必然误伤正常开发文档，
	// 只允许在管理员点名的上游或每日免费额度上生效。
	if hasScope {
		req.Detectors = detectorSetFor(scope, src, sk)
	}
	v := a.RiskAnalyzer().Analyze(req)
	if hasScope && scope.Cfg.StrictUncovered && (v.ParseIssues > 0 || v.Unsupported > 0) {
		v.Action = risk.ActionBlock
		if v.Level == risk.LevelNone || v.Level == risk.LevelWeak {
			v.Level = risk.LevelHigh
		}
		v.Reasons = append(v.Reasons, "strict:uncovered_input")
	}
	if hasScope && scope.Cfg.SessionAccumulation {
		a.applySessionRisk(flight, &v)
	}
	if flight != nil && cacheable {
		flight.mu.Lock()
		if len(flight.verdicts) < 32 {
			flight.verdicts[key] = &v
		}
		flight.mu.Unlock()
	}
	return &v
}

// DetectorsForScope 供 HTTP 入口在选源后计算模块集合（尚未拿到具体密钥）。
func DetectorsForScope(scope RiskScope, src map[string]any) map[risk.Detector]bool {
	return detectorSetFor(scope, src, nil)
}

// detectorSetFor 计算本次请求真正启用的模块集合。
func detectorSetFor(scope RiskScope, src, sk map[string]any) map[risk.Detector]bool {
	out := map[risk.Detector]bool{}
	for d, on := range scope.Cfg.Detectors {
		if on {
			out[d] = true
		}
	}
	if scope.Cfg.PackEnabledFor(intOf(src, "id"), scope.OnFreeDaily, strOf(src, "name")) {
		out[risk.DetectorPack] = true
	} else {
		delete(out, risk.DetectorPack)
	}
	return out
}

// riskCacheKey 以实际载荷优先做哈希；没有载荷时才退回 map 序列化。
func riskCacheKey(payload []byte, body map[string]any) ([32]byte, bool) {
	if len(payload) > 0 {
		if len(payload) > 8*1024*1024 {
			return [32]byte{}, false
		}
		return sha256.Sum256(payload), true
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > 8*1024*1024 {
		return [32]byte{}, false
	}
	return sha256.Sum256(raw), true
}

// riskParseFinal 优先解析真实发送字节；非 JSON 载荷保留原请求的解析结果，
// 并把「有内容无法解析」记为未覆盖，绝不当作「没有风险内容」。
func riskParseFinal(body map[string]any, payload []byte, protocol string) *risk.Request {
	if len(payload) == 0 {
		return risk.ParseBody(body, protocol)
	}
	if json.Valid(payload) {
		var m map[string]any
		if json.Unmarshal(payload, &m) == nil {
			return risk.ParseBody(m, protocol+"_final")
		}
	}
	req := risk.ParseBody(body, protocol)
	req.Unsupported = append(req.Unsupported, risk.Issue{
		Path:   "$",
		Kind:   "non_json_payload",
		Reason: "最终上游载荷不是可解析的 JSON 对象",
	})
	return req
}
