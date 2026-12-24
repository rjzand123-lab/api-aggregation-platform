// 统一模型身份解析：绑定表优先、兼容回退旧别名列，给出上游名与能力归属。
// 解析口径见 p3-model-provider.md §5.2；纯函数入口只做旧列语义，供无 App 场景使用。
package app

import "strings"

// ModelIdentity 一次上游尝试的完整模型身份
type ModelIdentity struct {
	// ClientAlias 客户端请求的模型名
	ClientAlias string
	// SourceID 本次选定的上游源
	SourceID int
	// ProviderID 供应商 id（绑定或渠道归属，0=未归属）
	ProviderID int
	// SourceModelID 别名解析后的源内模型身份
	SourceModelID string
	// UpstreamModel 最终发给上游的 model 字段值
	UpstreamModel string
	// UpstreamVersion 上游模型版本（可为空）
	UpstreamVersion string
	// CapabilityModelID 读取 model_meta 使用的模型身份
	CapabilityModelID string
	// BindingID model_alias_bindings.id（审计用，0=未命中绑定）
	BindingID int64
}

// ResolveModelIdentity 纯函数入口（无 App，等价 legacy 语义，不查绑定表）
func ResolveModelIdentity(src map[string]any, clientModel string) ModelIdentity {
	return resolveModelIdentity(src, clientModel, nil, "legacy", modelIdentityBase(src, clientModel))
}

// modelIdentityBase 构造身份的基础字段（请求名、源 id、渠道归属供应商）。
func modelIdentityBase(src map[string]any, clientModel string) ModelIdentity {
	return ModelIdentity{
		ClientAlias: strings.TrimSpace(clientModel),
		SourceID:    intOf(src, "id"),
		ProviderID:  intOf(src, "provider_id"),
	}
}

// resolveModelIdentity 纯核心：binding 非空且有效时优先绑定，否则按 mode 决定是否回退旧别名层。
func resolveModelIdentity(src map[string]any, clientModel string, binding *ModelBinding, mode string, id ModelIdentity) ModelIdentity {
	alias := strings.TrimSpace(clientModel)
	realDeclared := SourceDeclaresRealModel(src, alias)
	useBinding := mode != "legacy" && binding != nil && binding.Status != 0 &&
		strings.TrimSpace(binding.UpstreamModel) != ""
	if useBinding && realDeclared && !strings.EqualFold(strings.TrimSpace(binding.UpstreamModel), alias) {
		useBinding = false // 真名优先：绑定不能把本源真实模型名改写到别的模型
	}
	switch {
	case useBinding:
		id.SourceModelID = strings.TrimSpace(binding.UpstreamModel)
		id.BindingID = binding.ID
		if binding.ProviderID != nil && *binding.ProviderID > 0 {
			id.ProviderID = *binding.ProviderID
		}
	case mode == "new":
		id.SourceModelID = alias // 只用绑定：未命中不做旧别名转换
	default:
		id.SourceModelID = legacyAliasModelName(src, alias)
	}

	id.UpstreamModel = mapModelFromSourceModel(src, id.SourceModelID)
	id.CapabilityModelID = id.SourceModelID
	if cap := capabilityModelOverride(src, id.SourceModelID); cap != "" {
		id.CapabilityModelID = cap
	}
	id.UpstreamVersion = strings.TrimSpace(strOf(src, "upstream_version"))
	return id
}

// mapModelFromSourceModel 在已知源内身份的前提下求上游发送名（只走 model_map 一层）。
func mapModelFromSourceModel(src map[string]any, sourceModel string) string {
	if sourceModel == "" {
		return sourceModel
	}
	m := jsonMap(strOf(src, "model_map"))
	if v, ok := m[sourceModel]; ok {
		return v
	}
	low := strings.ToLower(sourceModel)
	for k, v := range m {
		if strings.ToLower(strings.TrimSpace(k)) == low {
			return v
		}
	}
	return sourceModel
}

// capabilityModelOverride 读 model_map_capability（源内模型名 → 能力归属模型名），大小写不敏感。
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

// UpstreamModelNameOf 本次尝试实际发往上游的模型名（空时退回源内身份）
func (id ModelIdentity) UpstreamModelNameOf() string {
	if id.UpstreamModel != "" {
		return id.UpstreamModel
	}
	return id.SourceModelID
}
