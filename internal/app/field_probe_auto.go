// 新源自动探测与补探测
//
// 解决的问题：通用字段适配依赖「该源认哪种字段形态」（见 field_adapt.go）。
// 内置基线只覆盖 OpenAI 常见情形，**新加的源可能正好是基线猜错的那一档**
// （实测魔塔社区不认 stream_options 就是反例）。
//
// 此前的缺口：探测只能由管理员手动调后台 API，新加源后如果没人点，
// 该源就一直走「基线猜测」——猜对了没事，猜错了就是：
//   - 客户端要关思考 → 翻译成 thinking.type=disabled → 上游 400
//   - 或者更好一点：上游忽略该字段 → 静默按默认思考（更难发现）
//
// 现在补上三条自动路径：
//
//	① 保存源后立即异步探测（不阻塞保存响应，失败不影响保存）
//	② 每轮调度补探「还没有能力记录」的源（兜住漏网的、以及缓存过期的）
//	③ 探测带退避重试，避开上游限流（实测连续 30 请求会被 429 打断）
//
// 探测结果写 redis thinkcap/fldform 缓存，主请求路径只读缓存，不承担探测开销。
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
	if sourceID <= 0 {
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
		cap, note := a.probeThinkWithBackoff(src, model)
		if cap.Known() {
			okAny = true
		}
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
//
// 为什么优先于行为探测：读声明是免费的（数据已在 caps:<sid> 缓存里），
// 而行为探测要发若干条真实请求、耗时数秒、还可能触发上游限流。
//
// 返回 false 表示声明不足以判定，调用方应改为行为探测。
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
	//
	// 实测：日日新返回 supported_features=[tools,json_mode,reasoning]，
	// 只说明「支持思考」，对 thinking.type 还是 reasoning_effort 毫无线索。
	// 所以这里**不猜形态**，返回 false 让调用方走行为探测——
	// 猜错形态的代价是客户端请求被上游 400，比多探一次昂贵得多。
	return false
}
