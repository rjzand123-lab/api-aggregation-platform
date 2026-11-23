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
	"sync"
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
	// 反代/私有协议不探测（语义体系不同，也不套用 OpenAI 基线）
	if relayProtoPassthrough(strOf(src, "protocol")) {
		return false
	}
	models := jsonStrings(strOf(src, "models"))
	if len(models) == 0 {
		return false
	}
	// 已有新鲜缓存就跳过（探测有成本，别重复做）
	model := models[0]
	if cap := a.CachedThinkCapability(sourceID, model); cap.Known() {
		return true
	}

	// 先试「读接口声明」——免费且零额外请求（/v1/models 的数据已在 caps 缓存里）
	if a.tryCapabilityFromModelsDecl(src, model) {
		return true
	}

	// 声明里没有足够信息：退回行为探测（要发真实请求，有成本）
	_, err := a.probeThinkWithBackoff(src, model)
	return err == ""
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

// ScheduleProbeNewSource 保存源后异步探测（不阻塞调用方）
//
// 为什么异步：探测要发若干条真实请求、耗时数秒。若同步做，
// 管理员保存一个源要等十几秒，体验很差，而且探测失败不该影响保存结果。
//
// 探测两件事（2026-11-24 补齐第二件）：
//  1. 思考形态（thinking 字段认哪种写法）
//  2. **模型目录** —— 拉 /models（反代走各自专属目录），据此自动填充
//     上下文窗口 / 最大输出 / 工具调用能力。
//
// 为什么必须补第 2 件：此前新增源只探思考形态，模型目录要管理员手工点
// 「获取模型列表」才拉一次；而上下文窗口的自动识别依赖这次拉取，
// 于是「新加的源不会自动填窗口」——用户实测发现的问题。
func (a *App) ScheduleProbeNewSource(sourceID int) {
	if sourceID <= 0 {
		return
	}
	go func() {
		// 轻微延迟：等保存事务提交、缓存清理完成
		time.Sleep(2 * time.Second)
		a.ProbeThinkingForSource(sourceID)
		// 再拉一次模型目录：内部会按协议分派（反代走专属目录），
		// 并在解析时自动把窗口/输出上限/工具能力写入 model_meta。
		if src := a.LoadSource(sourceID); src != nil {
			a.ProbeModels(src)
		}
	}()
}

// probeOnce 进程内去重：同一轮调度里不重复探同一个源
var probeOnce sync.Map

// ProbeMissingSources 补探「尚无能力记录」的源（供调度器每轮调用）
//
// 返回本轮探测了多少个源。为防止拖慢调度，每轮最多探 1 个。
// 这样即使有很多源未探测，也不会在某一轮里集中打上游（容易触发整体限流）。
func (a *App) ProbeMissingSources() int {
	rows, err := a.DB.Query(
		"SELECT id, name, models, protocol FROM api_sources WHERE status = 1 ORDER BY id")
	if err != nil {
		return 0
	}
	probed := 0
	for _, row := range rows {
		if probed >= 1 {
			break // 每轮最多一个，避免集中探测触发限流
		}
		sid := intOf(row, "id")
		if relayProtoPassthrough(strOf(row, "protocol")) {
			continue
		}
		models := jsonStrings(strOf(row, "models"))
		if len(models) == 0 {
			continue
		}
		// 已有能力记录：跳过（缓存 24h，过期后会被重新探到）
		if cap := a.CachedThinkCapability(sid, models[0]); cap.Known() {
			continue
		}
		if _, busy := probeOnce.LoadOrStore(sid, true); busy {
			continue
		}
		src := a.LoadSource(sid)
		if src == nil {
			probeOnce.Delete(sid)
			continue
		}
		a.probeThinkWithBackoff(src, models[0])
		probeOnce.Delete(sid)
		probed++
	}
	return probed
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
