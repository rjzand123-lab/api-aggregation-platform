// 豆包：模型候选清单（model_item_key）。
//
// 为什么是静态表而不是拉上游：豆包的模型清单来自**网页菜单**
// （brief_list 的 menuConfV2.model_list.item_list），条目是 model_item_key
// 而不是模型名，且「选哪个模型」实际由 mode_id + agent_mode 决定、
// 不由 key 决定（实测：填一个不存在的 key 上游照样回 200 与完整流）。
// 所以这里给的是「菜单里真实出现过的 key」，管理员可按自己账号的菜单增删。
//
// 数据来源：dsh-connect-doubao@0.8.3 的内置清单 + README 的实测抓包
// （2026-11-12，13 条）。显示名只作参考，真正生效的是 ID。
package app

// DoubaoCatalogItem 一个模型候选
type DoubaoCatalogItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	TaskMode bool   `json:"task_mode"` // 工作任务模式（走会员付费额度）
	Note     string `json:"note,omitempty"`
}

// DoubaoCatalogModels 豆包模型候选清单
//
// 顺序与网页菜单一致：对话模型在前，工作任务在后。
// 刻意不含已被上游标记「即将下线」的 4（2.1 Turbo 旧版）。
func DoubaoCatalogModels() []DoubaoCatalogItem {
	return []DoubaoCatalogItem{
		{ID: "0", Name: "豆包 快速", Note: "默认对话模型，不支持深度思考"},
		{ID: "3", Name: "豆包 2.1 Turbo", Note: "对话模型，支持深度思考"},
		{ID: "5", Name: "豆包 2.1 Pro", TaskMode: true, Note: "工作任务模式，走会员额度"},
		{ID: "9", Name: "自动", TaskMode: true, Note: "工作任务模式，上游自动选模型"},
		{ID: "seed-lite-7b", Name: "豆包 2.1 Lite", TaskMode: true, Note: "工作任务模式，限时低价"},
		{ID: "person-deepseek-v4-pro-ga-260813", Name: "DeepSeek V4 Pro", TaskMode: true, Note: "第三方模型，任务模式"},
		{ID: "person-deepseek-v4-1-flash-261017", Name: "DeepSeek V4.1 Flash", TaskMode: true, Note: "第三方模型，任务模式"},
		{ID: "person-kimi-k3-261111", Name: "Kimi K3", TaskMode: true, Note: "第三方模型，任务模式"},
		{ID: "person-kimi-k3-1-pro-261111", Name: "Kimi K3.1 Pro", TaskMode: true, Note: "第三方模型，任务模式"},
		{ID: "person-kimi-k3-1-pro-highspeed-261111", Name: "Kimi K3.1 Pro 高速", TaskMode: true, Note: "第三方模型，任务模式"},
		{ID: "person-glm-5-3-261111", Name: "GLM 5.3", TaskMode: true, Note: "第三方模型，任务模式"},
		{ID: "person-glm-5-3-flash-261111", Name: "GLM 5.3 Flash", TaskMode: true, Note: "第三方模型，任务模式"},
	}
}
