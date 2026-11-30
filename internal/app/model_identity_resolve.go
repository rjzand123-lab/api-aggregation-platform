// 统一模型身份解析（2026-11-30 架构改造 · 阶段 2 基础）
//
// ## 要解决的错位
//
// 2026-11-30 专项审查确认：请求链路上同时存在四个「模型名」，
// 它们由两个不同函数算出，而这两个函数的结果**结构上不保证相等**：
//
//	B = SourceRequestModelName(src, A)   // 只做别名层
//	C = SourceMapModel(src, A)           // 别名层 + model_map
//
// 能力查询用 B（modelcap_for.go:42），发送上游用 C（prepare_part3.go:17）。
// 当 model_map 的键恰好等于别名反查出的真名时，B != C ——
// 能力配在 C 上就永远查不到。
//
// 生产库实测（2026-11-30）：源 66 / 73 的 model_map 键与别名真名大小写不同，
// 靠 model_meta.model_id 的 utf8mb4_unicode_ci 排序规则才碰巧命中。
// 这是数据巧合，不是设计保证。
//
// ## 本文件确立的口径
//
// 引入 CapabilityModelID 作为**唯一**的能力查询身份，由本解析器给出，
// 不允许各功能自行调用 SourceRequestModelName 或 SourceMapModel 去猜。
//
//	ClientAlias       客户端请求的模型名（如 deepseek-flash）
//	SourceModelID     别名解析后的源内模型身份（能力默认挂这里）
//	UpstreamModel     最终写入上游请求 model 字段的名字
//	CapabilityModelID 读取 model_meta 用的名字（默认 = SourceModelID）
//
// 默认规则：model_map 是**传输层改名**，不改变能力归属。
// 若某个 model_map 确实代表换了模型（而非仅换名字），
// 必须通过 model_map_capability 显式指定能力归属，不靠字符串碰巧相等。
package app

import "strings"

// ModelIdentity 一次上游尝试的完整模型身份
type ModelIdentity struct {
	// ClientAlias 客户端请求的模型名
	ClientAlias string
	// SourceID 本次选定的上游源
	SourceID int
	// SourceModelID 别名解析后的源内模型身份
	SourceModelID string
	// UpstreamModel 最终发给上游的 model 字段值
	UpstreamModel string
	// CapabilityModelID 读取 model_meta 使用的模型身份
	CapabilityModelID string
}

// ResolveModelIdentity 解析一次上游尝试的模型身份
//
// 这是唯一入口。任何需要「这个请求在哪个源上、用什么模型名、按哪份能力配置」
// 的地方都必须调用它，不得自行调用 SourceRequestModelName / SourceMapModel。
//
// 解析顺序：
//  1. SourceModelID：别名层（真名优先 → 别名反查 → 原值）
//  2. UpstreamModel：在 SourceModelID 基础上再过 model_map
//  3. CapabilityModelID：默认 = SourceModelID；
//     若源配置了 model_map_capability 且命中 SourceModelID，则用它
func ResolveModelIdentity(src map[string]any, clientModel string) ModelIdentity {
	id := ModelIdentity{
		ClientAlias:   strings.TrimSpace(clientModel),
		SourceID:      intOf(src, "id"),
		SourceModelID: SourceRequestModelName(src, clientModel),
	}
	// 上游发送名：在源内身份基础上过 model_map（传输层改名）
	id.UpstreamModel = mapModelFromSourceModel(src, id.SourceModelID)

	// 能力归属：默认跟随源内身份
	id.CapabilityModelID = id.SourceModelID

	// 显式覆盖：model_map 若确实改变了模型身份，运营用这张表声明能力归属
	if cap := capabilityModelOverride(src, id.SourceModelID); cap != "" {
		id.CapabilityModelID = cap
	}
	return id
}

// mapModelFromSourceModel 在「已知源内模型身份」的前提下求上游发送名
//
// 与 SourceMapModel 的区别：SourceMapModel 从**客户端请求名**出发，
// 会再做一次别名解析；本函数假定别名层已完成，只走 model_map 一层。
//
// 这样避免了「别名真名恰好也是 model_map 的键」时的二次改写歧义。
func mapModelFromSourceModel(src map[string]any, sourceModel string) string {
	if sourceModel == "" {
		return sourceModel
	}
	m := jsonMap(strOf(src, "model_map"))
	if v, ok := m[sourceModel]; ok {
		return v
	}
	// 大小写不敏感兜底：model_map 的键可能与源内声明的大小写不一致
	// （生产实测：源 66 model_map 键 deepseek-v4-flash，源内真名 DeepSeek-V4-Flash）
	low := strings.ToLower(sourceModel)
	for k, v := range m {
		if strings.ToLower(strings.TrimSpace(k)) == low {
			return v
		}
	}
	return sourceModel
}

// capabilityModelOverride 读 model_map_capability 覆盖表
//
// 格式：{"源内模型名": "能力归属模型名"}
//
// 只有「model_map 换了真实模型、不只是换名字」的源才需要配这张表。
// 未配置时返回空串，调用方使用默认口径（= SourceModelID）。
func capabilityModelOverride(src map[string]any, sourceModel string) string {
	raw := strings.TrimSpace(strOf(src, "model_map_capability"))
	if raw == "" || raw == "null" || raw == "{}" {
		return ""
	}
	m := jsonMap(raw)
	if len(m) == 0 {
		return ""
	}
	if v, ok := m[sourceModel]; ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	low := strings.ToLower(sourceModel)
	for k, v := range m {
		if strings.ToLower(strings.TrimSpace(k)) == low && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// UpstreamModelNameOf 供日志使用：本次尝试实际发往上游的模型名
func (id ModelIdentity) UpstreamModelNameOf() string {
	if id.UpstreamModel != "" {
		return id.UpstreamModel
	}
	return id.SourceModelID
}
