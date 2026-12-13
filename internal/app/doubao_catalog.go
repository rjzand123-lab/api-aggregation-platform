// 豆包：模型候选清单（model_item_key）。兜底静态表，真值由 DoubaoFetchCatalog 从上游拉。
//
// DefaultEffort 是该模型在上游菜单里的默认档位；不填会回落 5（高），
// 而「自动」「Lite」默认是 8，硬发 5 会让自动选档失效。
package app

// DoubaoCatalogItem 一个模型候选
type DoubaoCatalogItem struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	TaskMode      bool   `json:"task_mode"`      // 工作任务模式（走会员付费额度）
	DefaultEffort int    `json:"default_effort"` // 上游菜单里该模型的默认档位
	// Multiplier 上游菜单里的价格倍率（tag_list 的 "0.65x"）；nil = 上游未声明
	Multiplier *float64 `json:"multiplier,omitempty"`
	Note          string `json:"note,omitempty"`
}

// DoubaoCatalogModels 豆包模型候选清单
//
// 顺序与网页菜单一致：对话模型在前，工作任务在后。
// 刻意不含已被上游标记「即将下线」的 4（2.1 Turbo 旧版）。
func DoubaoCatalogModels() []DoubaoCatalogItem {
	return []DoubaoCatalogItem{
		{ID: "0", Name: "豆包 快速", DefaultEffort: 3, Note: "默认对话模型，不支持深度思考"},
		{ID: "3", Name: "豆包 专家", DefaultEffort: 4, Note: "对话模型，支持深度思考"},
		{ID: "5", Name: "豆包 2.1 Pro", TaskMode: true, DefaultEffort: 5, Note: "工作任务模式，走会员额度"},
		{ID: "9", Name: "豆包 2.1 Auto", TaskMode: true, DefaultEffort: 4, Note: "工作任务模式，上游自动选模型"},
		{ID: "seed-lite-7b", Name: "豆包 2.1 Lite", TaskMode: true, DefaultEffort: 4, Note: "工作任务模式，限时低价"},
		{ID: "person-deepseek-v4-pro-ga-260813", Name: "DeepSeek V4 Pro", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-deepseek-v4-1-flash-261017", Name: "DeepSeek V4.1 Flash", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-glm-5-4", Name: "GLM 5.4", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-glm-5-3-261111", Name: "GLM 5.3", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-glm-5-3-flash-261111", Name: "GLM 5.3 Flash", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-kimi-k3-261111", Name: "Kimi K3", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-kimi-k3-1-pro-261111", Name: "Kimi K3.1 Pro", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-kimi-k3-1-pro-highspeed-261111", Name: "Kimi K3.1 Pro 高速", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-qwen4-max", Name: "Qwen 4 Max", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-qwen3-8-max", Name: "Qwen 3.8 Max", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-qwen3-8-flash", Name: "Qwen 3.8 Flash", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-mimo-v2-6-pro", Name: "MiMo V2.6 Pro", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-mimo-v2-6-flash", Name: "MiMo V2.6 Flash", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-minimax-m4", Name: "MiniMax M4", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
		{ID: "person-step-5", Name: "Step 5", TaskMode: true, DefaultEffort: 5, Note: "第三方模型，任务模式"},
	}
}

// DoubaoDefaultEffort 该模型的默认档位；不在清单里回落 5（高）
func DoubaoDefaultEffort(model string) int {
	for _, it := range DoubaoCatalogModels() {
		if it.ID == model && it.DefaultEffort > 0 {
			return it.DefaultEffort
		}
	}
	return 5
}