// 网关侧本地缓存命中估算：仅用于展示与日志，不参与计费。
//
// 上游未报缓存命中（Trae 恒 0）时，用同会话上一轮成功请求的 prompt 量
// 作为可复用前缀长度，hit = min(prevPrompt, prompt)；来源写入
// request_logs.session_cache_source（gateway_estimate）。
package app

import (
	"context"
	"encoding/json"
	"log"
	"time"
)

// sessionCacheSourceEstimate 本地估算缓存命中的来源标记
const sessionCacheSourceEstimate = "gateway_estimate"

// SessionCacheState 同一会话上一轮成功请求的 prompt token 量
type SessionCacheState struct {
	PromptTokens int `json:"prompt_tokens"`
	UpdatedAt    int64 `json:"updated_at"`
}

func sessionCacheKey(clientKeyID int, fp string) string {
	return "scache:" + Itoa(clientKeyID) + ":" + fp
}

// lookupSessionCache 读取同会话上一轮成功请求的 prompt 量（0 = 无可复用记录）。
//
// key 里带 clientKeyID：不同密钥（不同用户）之间绝不能互相看到对方的会话状态。
func (a *App) lookupSessionCache(clientKeyID int, fp string) int {
	if a == nil || a.Redis == nil || clientKeyID <= 0 || fp == "" {
		return 0
	}
	raw, err := a.Redis.Get(sessionCacheKey(clientKeyID, fp))
	if err != nil || raw == "" {
		return 0
	}
	var st SessionCacheState
	if json.Unmarshal([]byte(raw), &st) != nil {
		return 0
	}
	if st.PromptTokens < 0 {
		return 0
	}
	return st.PromptTokens
}

// recordSessionCache 成功后记录本次 prompt 量，作为下一轮的估算基准。
func (a *App) recordSessionCache(clientKeyID int, fp string, promptTokens int) {
	if a == nil || a.Redis == nil || clientKeyID <= 0 || fp == "" || promptTokens <= 0 {
		return
	}
	b, err := json.Marshal(SessionCacheState{PromptTokens: promptTokens, UpdatedAt: a.Now().Unix()})
	if err != nil {
		return
	}
	if err := a.Redis.SetEX(sessionCacheKey(clientKeyID, fp), sessionBindTTL, string(b)); err != nil {
		log.Printf("[scache] 写入失败 key=%d fp=%s err=%v", clientKeyID, TruncRunes(fp, 8), err)
	}
}

// ApplySessionCacheEstimate 给本次真实 usage 补本地估算缓存命中。
//
// 返回值里的 Cached 可能来自上游（原样保留）或本地估算（cacheSource 非空）。
// 计费/扣包仍按上游原始 usage 走；调用方要区分两者时看 cacheSource。
func (a *App) ApplySessionCacheEstimate(clientKeyID int, fp string, usage Usage) (Usage, string) {
	// 先把真实用量隔离出来，估算值只用于展示：调用方即使直接把返回值
	// 传给 BillingCharge，也必须按 usage 原样（上游口径）计费。
	realUsage := usage
	if realUsage.Cached > 0 || realUsage.Prompt <= 0 {
		return realUsage, ""
	}
	if prev := a.lookupSessionCache(clientKeyID, fp); prev > 0 {
		hit := prev
		if hit > realUsage.Prompt {
			hit = realUsage.Prompt
		}
		display := realUsage
		display.Cached = hit
		return display, sessionCacheSourceEstimate
	}
	return realUsage, ""
}

// DisplayUsage 把真实用量按估算结果派生展示值（估算只影响展示，不进入计费）
func DisplayUsage(realUsage Usage, cacheSource string, prevPrompt int) Usage {
	if cacheSource != sessionCacheSourceEstimate || realUsage.Cached > 0 || realUsage.Prompt <= 0 || prevPrompt <= 0 {
		return realUsage
	}
	hit := prevPrompt
	if hit > realUsage.Prompt {
		hit = realUsage.Prompt
	}
	out := realUsage
	out.Cached = hit
	return out
}

// sessionCacheEstimateTarget 供流式转换器使用的估算目标（仅展示值）
func (a *App) sessionCacheEstimateTarget(realUsage Usage, prevPrompt int) (Usage, string) {
	if prevPrompt <= 0 || realUsage.Cached > 0 || realUsage.Prompt <= 0 {
		return realUsage, ""
	}
	return DisplayUsage(realUsage, sessionCacheSourceEstimate, prevPrompt), sessionCacheSourceEstimate
}

// SessionCacheHint 读取同会话上一轮成功请求的 prompt 量（流式入口用）。
//
// 0 = 没有基准记录（首轮/会话超时），此时不做本地估算。
func (a *App) SessionCacheHint(clientKeyID int, fp string) int {
	return a.lookupSessionCache(clientKeyID, fp)
}

// SessionCacheSourceOf 返回给定 usage 的缓存来源说明（空串表示非本地估算）
func SessionCacheSourceOf(cached int, source string) string {
	if cached > 0 && source != "" {
		return source
	}
	return ""
}

// sessionCacheContextKey 在 ctx 里携带「下一轮可复用的 prompt 量」
type sessionCacheContextKey struct{}

// WithSessionCacheHint 把前一轮 prompt 量放进 ctx，供输出层估算使用
func WithSessionCacheHint(ctx context.Context, prevPrompt int) context.Context {
	if ctx == nil || prevPrompt <= 0 {
		return ctx
	}
	return context.WithValue(ctx, sessionCacheContextKey{}, prevPrompt)
}

// SessionCacheHintFrom 读 ctx 里的前一轮 prompt 量；没有则 0
func SessionCacheHintFrom(ctx context.Context) int {
	if ctx == nil {
		return 0
	}
	v, _ := ctx.Value(sessionCacheContextKey{}).(int)
	return v
}

// SessionCacheRecord 成功请求后由入口调用：把本轮 prompt 量写为下一轮基准。
//
// 只在成功且 prompt > 0 时写；写入失败不影响响应。
func (a *App) SessionCacheRecord(clientKeyID int, fp string, usage Usage) {
	if usage.Prompt <= 0 {
		return
	}
	a.recordSessionCache(clientKeyID, fp, usage.Prompt)
}

// truncateCacheSource 日志列宽度保护
func truncateCacheSource(s string) string {
	if len(s) > 32 {
		return s[:32]
	}
	return s
}

// cacheSourceForLog 入库值（空串写 NULL，与其它诊断列一致）
func cacheSourceForLog(s string) any {
	if s == "" {
		return nil
	}
	return truncateCacheSource(s)
}

// nowUnix 供测试覆盖（避免直接依赖真实时钟）
var sessionCacheNow = func() int64 { return time.Now().Unix() }
