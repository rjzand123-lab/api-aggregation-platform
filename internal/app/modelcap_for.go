// 模型能力的「身份感知」读取：先经身份解析拿 CapabilityModelID，再查 EffectiveCapability。
// 未命中能力快照/定义时回退旧 model_meta 读取，保持兼容行为。
package app

// capabilityColumnInt 从强类型能力取整型列；covered=false 表示该列不在能力结构里。
//
// nil 指针保持 nil（未知≠0）；明确 false 映射为 0。
func capabilityColumnInt(c *ModelCapability, column string) (*int, bool) {
	if c == nil {
		return nil, false
	}
	boolInt := func(b *bool) *int {
		if b == nil {
			return nil
		}
		n := 0
		if *b {
			n = 1
		}
		return &n
	}
	switch column {
	case "context_window":
		return c.ContextWindow, true
	case "max_input_tokens":
		return c.MaxInputTokens, true
	case "max_output_tokens":
		return c.MaxOutputTokens, true
	case "supports_tools":
		return boolInt(c.Tools), true
	case "supports_reasoning":
		return boolInt(c.Reasoning), true
	case "vision":
		return boolInt(c.Vision), true
	}
	return nil, false
}

// ModelCapIntFor 身份感知的模型能力读取
//
// 1) 经 ResolveModelIdentityFor 得 CapabilityModelID（绑定/别名/model_map_capability）；
// 2) EffectiveCapability 命中则按列返回（nil=未知，不再回退旧值）；
// 3) 未命中或列不在能力结构内（如 context_mode），回退旧 ModelCapInt。
func (a *App) ModelCapIntFor(src map[string]any, model, column string) *int {
	if a == nil || src == nil {
		return nil
	}
	sid := intOf(src, "id")
	id := a.ResolveModelIdentityFor(src, model)
	capModel := id.CapabilityModelID
	if sid > 0 && capModel != "" {
		if cap, ok := a.EffectiveCapability(sid, capModel); ok {
			if v, covered := capabilityColumnInt(cap, column); covered {
				return v
			}
		}
	}
	return a.ModelCapInt(sid, capModel, column)
}
