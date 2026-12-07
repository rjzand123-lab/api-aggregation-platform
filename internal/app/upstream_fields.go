// 上游能力自适应：剥离非标准字段
// 豁免：225 行（200 目标线之上，240 死线之下）。原因：nonStandardFields / thinkingStripFields / StripUnsupportedFields / markUnsupportedFields / UnsupportedFields / PreStripKnownFields 共用同一份「哪些字段可剥、哪些剥了要缓存」的策略表；把表与用表的函数分开，改策略时必然两处不同步。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 为什么需要（2026-11-23 线上实证）：
// 各上游对「非标准字段」的容忍度差异极大。同一份请求
//
//	{preserve_thinking: true, reasoning_effort: "low", ...}
//
// 实测结果分两派：
//
//	宽松派（忽略不认识字段，照常服务）：
//	    deepseek-v4-flash / glm-5.3-flash / spark-x2.6 / agnes-3.0-flash → 200
//	严格派（多一个非标准字段就整体拒绝）：
//	    moss (api.mosi.cn) → 400 {"message":"invalid_request"}
//
// 而 preserve_thinking 是客户端（如宝塔面板 Agent）用来要求
// 「保留思考过程」的合法诉求，不能对所有源都删掉——支持它的源应该照传。
//
// 因此策略是「按源自适应」而不是「一刀切」：
//  1. 先原样发，谁支持就留给谁（不做任何预删）；
//  2. 只有被 400 明确拒绝、且清洗消息后仍 400，才剥离非标准字段重试；
//  3. 成功的剥离结果按源记入 Redis，**后续同源请求直接预剥离**，
//     避免每个请求都要先撞一次 400 才降级（少一半上游请求量）。
//
// 这样「支持的上游继续吃全字段、不支持的上游自动降级」，无需人工维护白名单。
package app

import (
	"strings"
)

// nonStandardFields 非 OpenAI 标准、但客户端可能发送的顶层字段。
//
// 命名判据：OpenAI chat/completions 规范里没有，属于厂商/客户端扩展。
// 只收录「删掉不改变语义、只影响扩展能力」的字段——像 max_tokens、
// tools、reasoning_effort 这些标准或半标准字段绝不在此列，
// 误删会改变请求语义（那是比 400 更严重的事故）。
//
// thinking 为什么收（2026-11-23 实测补充）：它**不在** OpenAI chat/completions
// 规范内，且严格上游明确拒绝而非忽略。删掉后请求退回该上游的默认思考行为，
// 属于「失去一个扩展能力」，不改变请求的任务语义——与 store/metadata 那类
// 「删了会真的改变上游行为」的字段性质不同。
//
// 收录标准刻意保守：只收「纯能力开关/纯元信息，删掉只是失去扩展能力」的字段。
// 以下字段**故意不收**，因为删掉会真的改变上游行为：
//
//	store                 影响上游是否留存对话（部分厂商据此计费/合规）
//	metadata              上游可能用它做路由、审计、限流归属
//	modalities            决定输出模态（纯文本 vs 文本+音频），删了整个请求语义就变了
//	parallel_tool_calls   决定是否并行调用工具，删了会变成串行
//	stream_options        控制 include_usage（用量统计）等，删了拿不到 usage
//	reasoning_effort      半标准字段，多数上游认，删了会丢失思考强度控制
//
// 宁可多撞一次 400（用户侧有清晰文案），也不要静默改变请求语义。
var nonStandardFields = []string{
	// thinking 对象形态：OpenAI chat/completions 规范里没有，只有
	// DeepSeek / Anthropic 兼容层等少数上游认。实测（2026-11-23，AMD 源
	// deepseek-flash）严格上游直接 400：
	//
	//	"thinking" is not supported on /v1/chat/completions and was not applied.
	//	Use "reasoning_effort" (or "reasoning.effort") to control thinking.
	//
	// 删掉它只是失去「思考开关」这一扩展能力，上游按自己的默认跑，
	// 请求仍能成功——比整条请求 400 好得多。真正想保留思考控制的源，
	// 应通过 thinking_protocol 配成它实际认的形态（如 reasoning_effort），
	// 那样根本不会走到剥离这一步。
	"thinking",
	"preserve_thinking",     // 宝塔 Agent / 部分客户端：要求保留思考过程
	"thinking_token_budget", // 思考预算（部分中转支持）
	"enable_thinking",       // 通义千问风格
	"return_reasoning",      // 部分中转
	"include_reasoning",     // OpenRouter 风格
	"reasoning",             // 非标准形态的思考对象
	"service_tier",          // 部分云厂商扩展（可降级为默认档）
}

// thinkingStripFields 「思考控制类」字段——剥离后**不得**记入 1 小时预剥离缓存。
//
// 为什么区别对待（2026-12-02 修复，对应「思考控制被静默清除」P0）：
// nonStandardFields 里大多是「纯扩展能力」（service_tier 等），某源不认就
// 永久不认，缓存预剥离是纯收益。但思考类字段不同：
//
//   · 它可能只是「本次请求形态不对」被 400，而不是「上游不支持思考」。
//     failover_degrade.go 在剥离前会先尝试 retryWithSuggestedForm（转成
//     reasoning_effort 等上游认的形态），只有转换不了才落到剥离。
//   · 一旦把 thinking/preserve_thinking 记进 Redis 缓存，接下来 1 小时内
//     该源的**所有**请求（包括那些形态正确、本该保住思考的请求）都会被
//     PreStripKnownFields 提前删掉思考字段 → 用户明明开了思考，模型却
//     全程不思考，表现为「明显变呆」。
//
// 代价：思考字段不缓存，同源后续请求若又撞 400 会多一次降级往返。但这是
// 正确的取舍——一次 400 重试远好过「1 小时静默降智」，且思考意图翻译
// （retryWithSuggestedForm / NormalizeRelayEffort）已覆盖大部分上游，
// 真正落到剥离+400 的场景很少。
var thinkingStripFields = map[string]bool{
	"thinking":              true,
	"preserve_thinking":     true,
	"thinking_token_budget": true,
	"enable_thinking":       true,
	"return_reasoning":      true,
	"include_reasoning":     true,
	"reasoning":             true,
}

// isThinkingStripField 是否是思考控制类字段（不进预剥离缓存）
//
// 2026-12-02 补：field_reject.go 的 recordThinkingDisableUnsupported 在「上游拒绝
// 关闭思考」时调 MarkSemanticUnsupported，写入的是 "sem:thinking"（语义标记而非
// 字段名）。此前 isThinkingStripField 只认字段名，"sem:thinking" 漏网被写进
// 1 小时缓存 → 该源接下来所有请求的思考渲染都被 field_adapt.go 跳过（fieldUnsupported
// 命中 sem: 前缀）→ 客户端开了思考却不思考，是第二条「1 小时静默降智」路径。
func isThinkingStripField(f string) bool {
	if thinkingStripFields[f] {
		return true
	}
	return strings.HasPrefix(f, "sem:") && FieldSemantic(strings.TrimPrefix(f, "sem:")) == SemThinking
}

// StripUnsupportedFields 剥离非标准顶层字段，返回新 body 与被删字段名
//
// 返回 nil 表示无可剥离字段（调用方据此跳过重试）。
// 不修改入参：原地删除会污染调用方后续的换源尝试。
func StripUnsupportedFields(body map[string]any) (map[string]any, []string) {
	removed := make([]string, 0, 4)
	for _, f := range nonStandardFields {
		if _, ok := body[f]; ok {
			removed = append(removed, f)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}
	cp := copyMap(body)
	for _, f := range removed {
		delete(cp, f)
	}
	return cp, removed
}

// unsupportedFieldsKey 记录「某源不认哪些字段」的 Redis 键
func unsupportedFieldsKey(sourceID int) string {
	return "src_nostd:" + Itoa(sourceID)
}

// markUnsupportedFields 记住该源不认这些字段（TTL 1 小时，随上游行为变化自然收敛）
//
// 为什么用 Redis 而非库表：这是「运行期探测到的上游能力」，属于易变的运行时事实，
// 不需要持久化，重启后重新探测即可；放库表还得操心清理与并发写。
func (a *App) markUnsupportedFields(sourceID int, fields []string) {
	if sourceID <= 0 || len(fields) == 0 {
		return
	}
	key := unsupportedFieldsKey(sourceID)
	existing := a.UnsupportedFields(sourceID)
	set := map[string]bool{}
	for _, f := range existing {
		set[f] = true
	}
	for _, f := range fields {
		// 思考控制类字段不进预剥离缓存（见 thinkingStripFields 注释）：
		// 本次剥离让请求跑通即可，不能因此让该源 1 小时内失去思考能力。
		if isThinkingStripField(f) {
			continue
		}
		set[f] = true
	}
	all := make([]string, 0, len(set))
	for f := range set {
		all = append(all, f)
	}
	a.Redis.SetEX(key, 3600, strings.Join(all, ","))
}

// UnsupportedFields 读该源已知不认的字段（无记录返回 nil）
func (a *App) UnsupportedFields(sourceID int) []string {
	if sourceID <= 0 {
		return nil
	}
	v, err := a.Redis.Get(unsupportedFieldsKey(sourceID))
	if err != nil || strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		// 历史缓存里可能残留思考字段（修复前的版本写入的），
		// 读取时也过滤掉，避免它们继续被预剥离。
		if isThinkingStripField(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// PreStripKnownFields 发请求前按「该源已知不认的字段」预先剥离
//
// 这是纯优化，不影响正确性：即使不预剥离，撞到 400 后也会自动降级。
// 但预剥离能让**后续请求一次成功**，省掉一次必然失败的往返。
//
// 返回 nil 表示无需改动。
func (a *App) PreStripKnownFields(body map[string]any, sourceID int) map[string]any {
	known := a.UnsupportedFields(sourceID)
	if len(known) == 0 {
		return nil
	}
	hit := make([]string, 0, len(known))
	for _, f := range known {
		if _, ok := body[f]; ok {
			hit = append(hit, f)
		}
	}
	if len(hit) == 0 {
		return nil
	}
	cp := copyMap(body)
	for _, f := range hit {
		delete(cp, f)
	}
	return cp
}
