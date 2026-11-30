// 模型能力读取与上下文模式的解析（模块 A 的「读配置」部分）。
//
// 从 contextbudget.go 按职责拆出（该文件超过 200 行目标线）：
//   - 这里只负责「从 model_meta / api_sources / settings 三级读出能力与模式」
//   - 预算公式与 token 估算留在 contextbudget.go
//   - 超限处置策略在 contexttrim.go + contextaccept.go
package app

// ModelCapInt 读 model_meta 的整型能力列；不存在返回 nil（未知≠0）
func (a *App) ModelCapInt(sourceID int, model, column string) *int {
	// 白名单列名（防注入；列名不能参数化）
	switch column {
	case "context_window", "max_output_tokens", "input_budget_tokens", "context_mode",
		"supports_tools", "supports_parallel_tools", "supports_reasoning":
	default:
		return nil
	}
	// 未接数据库（安装向导阶段/单测）时按「能力未知」处理，
	// 不能让 nil DB 直接 panic——未知是合法状态，不是错误。
	if a.DB == nil {
		return nil
	}
	row, err := a.DB.QueryRow(
		"SELECT "+column+" FROM model_meta WHERE source_id = ? AND model_id = ? LIMIT 1",
		sourceID, model)
	if err != nil || row == nil {
		return nil
	}
	v, ok := row[column]
	if !ok || v == nil {
		return nil
	}
	n := intOf(row, column)
	return &n
}

// CtxModeResolve 本次请求生效的上下文模式：模型级 → 源级 → 全局
func (a *App) CtxModeResolve(src map[string]any, model string) int {
	// 别名感知：能力列按真名录入，model 可能是别名（见 modelcap_for.go）
	if m := a.ModelCapIntFor(src, model, "context_mode"); m != nil {
		if *m >= 0 && *m <= 2 {
			return *m
		}
	}
	if v, ok := src["context_mode"]; ok && v != nil {
		n := intOf(src, "context_mode")
		if n >= 0 && n <= 2 {
			return n
		}
	}
	global := a.SettingInt("context_guard_mode", 0)
	if global >= 0 && global <= 2 {
		return global
	}
	return CtxTransparent
}
