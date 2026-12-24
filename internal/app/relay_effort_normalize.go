// 反代渠道的思考档位「取值归一」；关闭（none）不参与归一，原样发上游。
package app

import (
	"encoding/json"
	"strings"
)

// NormalizeRelayEffort 把反代请求里的思考档位取值归一到该源实测支持的档位。
//
// 未发生改动时直接返回原 body（不复制，避免无谓分配）。
func (a *App) NormalizeRelayEffort(body map[string]any, src map[string]any, model string) map[string]any {
	if body == nil || src == nil {
		return body
	}
	// 只处理反代渠道：普通源在 AdaptFields 里已经完整渲染过档位了
	if !relayProtoPassthrough(strOf(src, "protocol")) {
		return body
	}
	raw, ok := body["reasoning_effort"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return body
	}
	// 先用客户端口径解析（none/off/disabled 都算关闭），
	// 再退回上游原生口径（light/high/extra_high…）。
	// 只用后者会漏掉 none——它不在原生档位表里，于是「关闭」被当成
	// 「网关不认识的值」，后面照样参与就近归一，等于没修。
	want, ok := effortFromString(raw)
	if !ok {
		want, ok = probeRawCanonical(raw)
	}
	if !ok {
		return body // 客户端给的值网关不认识，不去动它
	}
	// 关闭不归一：见文件头。这一行是「关了还在思考」的修复点。
	if want == EffortNone {
		return body
	}
	cap := a.ResolveThinkCapability(src, model)
	if len(cap.Efforts) == 0 {
		return body // 能力未知：原样透传（既有约定，不猜）
	}
	if effortSupported(cap.Efforts, want) {
		return body // 该源本来就支持这一档，一个字节都不改
	}
	got := nearestEffort(cap.Efforts, want)
	nb := copyMap(body)
	nb["reasoning_effort"] = string(got)
	return nb
}

// effortJSONCapability 从 model_meta.effort_json 读长期能力声明（探测落库或 IDE 导入）。
// 必须读它：Redis 那层只保 24h，过期后请求路径就退回「能力未知」并原样透传。
// 走 ModelMetaAll 的内存缓存（5s L1），不在请求路径上加 DB 查询。
func (a *App) effortJSONCapability(sourceID int, model string) (ThinkCapability, bool) {
	mm := a.ModelMetaAll()[sourceID][model]
	if mm == nil || strings.TrimSpace(mm.EffortJSON) == "" {
		return ThinkCapability{}, false
	}
	var d effortJSONShape
	if json.Unmarshal([]byte(mm.EffortJSON), &d) != nil {
		return ThinkCapability{}, false
	}
	native := append([]any{}, d.Options...)
	// by_function 里任一槽位支持思考，就把它的档位并进来（不同槽位支持度可能不同）
	for _, cfg := range d.ByFunction {
		if cfg.SupportThinking && cfg.Options != nil {
			native = append(native, cfg.Options...)
		}
	}
	var efforts []Effort
	seen := map[Effort]bool{}
	for _, n := range native {
		s, ok := n.(string)
		if !ok {
			continue
		}
		if e, ok := probeRawCanonical(s); ok && !seen[e] {
			seen[e] = true
			efforts = append(efforts, e)
		}
	}
	// 实测「完全不支持思考」：直接按 FormNone 返回，别退成「未知」——
	// 未知会让请求路径原样透传思考字段，等于又回到上游 400。
	if len(efforts) == 0 && d.Unsupported {
		return ThinkCapability{Form: FormNone}, true
	}
	if len(efforts) == 0 {
		return ThinkCapability{}, false
	}
	// 学到的结论**永不过期**（2026-12-12 需求方：学一次就永久记住）。
	// 唯一的失效路径是被上游再次拒绝——那时 rememberEffortRejection 会覆盖，
	// 所以「记错了」最多错到下一次请求，不会一直错下去。
	// 形态按 reasoning_effort 处理：effort_json 描述的就是强度档位语义
	// （thinking_object 的强度另有 budget_tokens 表达，不走这里）。
	cap := ThinkCapability{Form: FormReasoningEffort, Efforts: efforts}
	if d.CanDisable != nil {
		cap.CanDisable = *d.CanDisable
		cap.CanDisableKnown = true
	}
	return cap, true
}

// LearnedThinkCapability 只返回**实测学到**的能力，不含配置猜测
//
// 用途是「要不要提前降级」这类会改变发出去的内容的判断：
// 配置里的 thinking_protocol 只是声明，没测过关闭是否被接受，
// 拿它当「关不掉」就会把所有请求都提前翻成最低档。
func (a *App) LearnedThinkCapability(src map[string]any, model string) ThinkCapability {
	model = a.CapabilityModelNameFor(src, model)
	if cap := a.CachedThinkCapability(intOf(src, "id"), model); cap.Known() && cap.CanDisableKnown {
		return cap
	}
	if cap, ok := a.effortJSONCapability(intOf(src, "id"), model); ok && cap.CanDisableKnown {
		return cap
	}
	return ThinkCapability{}
}
