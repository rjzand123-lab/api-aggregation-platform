// 新源自动探测与补探测
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"time"
)

// probeBackoff 探测请求之间的间隔（避免触发上游限流）
//
// 实测：同一个源连续发约 30 个请求会被 429 拒绝，所以每次探测之间
// 必须留间隔。1200ms 是实测能跑通的下限附近，再小容易撞限流。
const probeBackoff = 1200 * time.Millisecond

// ProbeThinkingForSource 探测一个源的思考能力（取其第一个模型）
//
// 供「保存源后异步调用」与「调度补探」复用。返回是否探测成功。
func (a *App) ProbeThinkingForSource(sourceID int) bool {
	if sourceID <= 0 || !a.AutoProbeEnabled() {
		return false
	}
	src := a.LoadSource(sourceID)
	if src == nil {
		return false
	}
	// 反代渠道不走 OpenAI 基线探测，但它们同样需要档位数据（否则客户端
	// 要 low 时会被原样透传，见 relay_effort_probe.go），改走各自的专用实现。
	if relayProtoPassthrough(strOf(src, "protocol")) {
		return a.probeRelaySource(src)
	}
	// 只探源上**已勾选启用**的模型（api_sources.models 列）。
	//
	// 绝不遍历 model_meta 的全量目录：上游免费额度与限流都有限，
	// 实测 openruter 目录有 438 个模型、WorkBuddy 有 39 个，
	// 全跑一遍会直接烧穿额度；而未勾选的模型本来就不对外提供，探它没有收益。
	models := jsonStrings(strOf(src, "models"))
	if len(models) == 0 {
		return false
	}
	sourceName := strOf(src, "name")
	okAny := false
	for _, model := range models {
		// 已有新鲜结论就跳过（探测有成本，别重复做）
		// 用 Resolve 而不是只看 Redis：库里能撑 7 天，只看 Redis
		// 会在 24h 后把「已经知道」误判成「没探过」。
		if cap := a.ResolveThinkCapability(src, model); cap.Known() {
			okAny = true
			continue
		}
		// 先试「读接口声明」——免费且零额外请求
		if a.tryCapabilityFromModelsDecl(src, model) {
			okAny = true
			continue
		}
		ckey := probeCooldownKey("thinking", sourceID, model)
		if probeInCooldown(ckey) {
			continue
		}
		cap, note := a.probeThinkWithBackoff(src, model)
		if cap.Known() {
			okAny = true
			probeMarkSuccess(ckey)
		} else {
			probeMarkFailure(ckey)
		}
		a.RecordProbeLog(ProbeLogEntry{
			Kind: "thinking", SourceID: sourceID, SourceName: sourceName,
			Model: model, OK: cap.Known(), Note: note,
		})
		// 已经限流：继续探只会让整个源更久不可用，本轮到此为止
		if strings.Contains(note, "429") || strings.Contains(note, "限流") {
			break
		}
		// 逐模型之间留间隔：同一源连续请求过多会被上游限流
		time.Sleep(probeBackoff)
	}
	return okAny
}

// probeThinkWithBackoff 带退避的思考能力探测
//
// 与 ProbeThinkCapability 的区别：后者是管理员手动触发（要完整报告），
// 这里面向自动流程（要稳、要抗限流、失败不吵）。
func (a *App) probeThinkWithBackoff(src map[string]any, model string) (ThinkCapability, string) {
	// 先探一次；若命中限流，退避后再试一轮
	for attempt := 0; attempt < 2; attempt++ {
		cap, note := a.ProbeThinkCapability(src, model)
		if cap.Known() {
			return cap, note
		}
		// 限流或网络问题：退避后重试一次
		if strings.Contains(note, "429") || strings.Contains(note, "限流") ||
			strings.Contains(note, "无响应") {
			time.Sleep(probeBackoff * 2)
			continue
		}
		return cap, note
	}
	return ThinkCapability{}, "探测失败（上游限流或无响应）"
}

// tryCapabilityFromModelsDecl 试着从已缓存的能力清单（/v1/models 解析结果）推断
// 详细决策记录已移入知识库与提交说明。
func (a *App) tryCapabilityFromModelsDecl(src map[string]any, model string) bool {
	sid := intOf(src, "id")
	caps := a.capsFromCache(sid)
	if len(caps) == 0 {
		return false
	}
	mc, ok := caps[model]
	if !ok {
		return false
	}
	// capsFromCache 只保留了四个布尔，没有形态信息；
	// 用它来判断「是否支持思考」这一最低限度事实。
	if !mc.Reasoning {
		// 声明明确说不支持思考：直接记一条「无思考能力」，
		// 这样客户端要关思考时不会白跑一趟上游。
		a.SaveThinkCapability(sid, model, ThinkCapability{
			Form:       FormNone,
			CanDisable: false,
		})
		return true
	}
	// 声明说支持思考，但**没说用哪个字段形态**，也没说能否关闭。
// 详细决策记录已移入知识库与提交说明。
	return false
}
