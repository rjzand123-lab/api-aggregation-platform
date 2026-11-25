// /v1/models 模型列表。
//
// 输出格式由 settings.naming_mode 决定：档位前缀（free/xxx）或族前缀（deepseek/xxx）。
// 列表里给什么 ID，客户端就用什么 ID 调用。
//
// 语义严格对齐 PHP v1/models.php：
//   _models_aggregate_caps  —— 同一对外模型 ID 跨源取能力并集
//   _models_build_list      —— 逐源展开模型（auto 恒第一）
//   _models_dedup_and_attach_caps —— 去重 + 挂 labels/capabilities/档位
//   _models_sort_rows       —— auto 第一；coding 倾向按参考分降序，其余免费优先→速度快
package app

// ModelRow 模型列表行
type ModelRow struct {
	ID         string         `json:"id"`
	Object     string         `json:"object"`
	Created    int64          `json:"created"`
	OwnedBy    string         `json:"owned_by"`
	Capability map[string]any `json:"capabilities,omitempty"`
	Labels     map[string]any `json:"labels,omitempty"`
	ReasonLvls []string       `json:"reasoning_effort_levels,omitempty"`

	// 内部字段（序列化时自动忽略）
	sid int
	mid string
}


// srcModelRef 一次「源 × 模型」出现记录
type srcModelRef struct {
	srcID int
	model string
	pubID string
	tier  int
}
