// 模型别名绑定 CRUD：纯函数校验 + 数据库读写，保存成功后清绑定缓存。
package app

import "strings"

// BindingInput 绑定保存入参（ID=0 为新增，>0 为更新）。
type BindingInput struct {
	ID              int64
	PublicModel     string
	ProviderID      *int
	ChannelID       *int
	UpstreamModel   string
	UpstreamModelID *int
	Priority        int
	Status          int
	MigratedFrom    string
}

// BindingFilter 绑定列表过滤条件。
type BindingFilter struct {
	PublicModel string
	ChannelID   int
	ProviderID  int
	Status      *int
	Limit       int
	Offset      int
}

// validateBindingInput 纯函数校验：返回归一后的入参与中文错误文案（空串=通过）。
func validateBindingInput(in BindingInput) (BindingInput, string) {
	in.PublicModel = strings.TrimSpace(in.PublicModel)
	in.UpstreamModel = strings.TrimSpace(in.UpstreamModel)
	in.MigratedFrom = strings.TrimSpace(in.MigratedFrom)
	if in.PublicModel == "" {
		return in, "公共模型名不能为空"
	}
	if strings.Contains(in.PublicModel, "/") {
		return in, "公共模型名不能包含斜杠 /"
	}
	if in.PublicModel == "*" {
		return in, "公共模型名不能为 *（通配保留给渠道模型列表）"
	}
	if len([]rune(in.PublicModel)) > AliasMaxLen {
		return in, "公共模型名过长（上限 " + Itoa(AliasMaxLen) + " 字符）"
	}
	if in.ChannelID == nil || *in.ChannelID <= 0 {
		return in, "渠道 ID 必须大于 0"
	}
	if in.UpstreamModel == "" {
		return in, "上游模型名不能为空"
	}
	if len([]rune(in.UpstreamModel)) > AliasMaxLen {
		return in, "上游模型名过长（上限 " + Itoa(AliasMaxLen) + " 字符）"
	}
	if in.Priority < 0 {
		return in, "优先级不能为负数"
	}
	if in.Priority == 0 {
		in.Priority = 100
	}
	if in.Status != 0 && in.Status != 1 {
		return in, "状态只能是 0（停用）或 1（启用）"
	}
	if in.MigratedFrom == "" {
		in.MigratedFrom = "manual"
	}
	return in, ""
}

// conflictWithOtherPublic 纯函数：同渠道同上游模型已绑定到其他公共模型时返回冲突的公共模型名。
func conflictWithOtherPublic(existing []ModelBinding, in BindingInput) string {
	for _, b := range existing {
		if b.ID == in.ID {
			continue
		}
		if b.ChannelID == nil || *b.ChannelID != *in.ChannelID {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(b.UpstreamModel), in.UpstreamModel) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(b.PublicModel), in.PublicModel) {
			return b.PublicModel
		}
	}
	return ""
}

// ListBindings 按过滤条件列出绑定；DB 不可用或表不存在返回空列表。
func (a *App) ListBindings(filter BindingFilter) []ModelBinding {
	if a == nil || a.DB == nil {
		return nil
	}
	list, err := mcListBindings(a, filter)
	if err != nil {
		return nil
	}
	return list
}

// SaveBinding 新增/更新绑定，返回 (id, 中文错误文案)。
// 约束：同 (channel_id, upstream_model) 只能绑定到一个 public_model；同 (channel_id, public_model) 允许多上游按 priority。
func (a *App) SaveBinding(in BindingInput) (int64, string) {
	if a == nil || a.DB == nil {
		return 0, "数据库不可用"
	}
	in, msg := validateBindingInput(in)
	if msg != "" {
		return 0, msg
	}
	if in.ID == 0 && in.Status == 0 {
		in.Status = 1
	}
	existing, err := mcBindingsByChannelUpstream(a, *in.ChannelID, in.UpstreamModel, in.ID)
	if err != nil {
		return 0, "读取现有绑定失败"
	}
	if other := conflictWithOtherPublic(existing, in); other != "" {
		return 0, "上游模型「" + in.UpstreamModel + "」在该渠道已绑定到公共模型「" + other + "」，不能再绑定到「" + in.PublicModel + "」"
	}
	var id int64
	if in.ID > 0 {
		affected, err := mcUpdateBinding(a, in)
		if err != nil {
			if isDuplicateRowErr(err) {
				return 0, "该渠道下公共模型与上游模型的绑定已存在"
			}
			return 0, "更新绑定失败"
		}
		if affected == 0 {
			return 0, "绑定不存在"
		}
		id = in.ID
	} else {
		newID, err := mcInsertBinding(a, in)
		if err != nil {
			if isDuplicateRowErr(err) {
				return 0, "该渠道下公共模型与上游模型的绑定已存在"
			}
			return 0, "保存绑定失败"
		}
		id = newID
	}
	mcClearBindingsCache(a, *in.ChannelID)
	return id, ""
}

// DeleteBinding 删除绑定，返回中文错误文案（空串=成功）。
func (a *App) DeleteBinding(id int64) string {
	if a == nil || a.DB == nil {
		return "数据库不可用"
	}
	if id <= 0 {
		return "绑定 ID 无效"
	}
	before, _ := mcBindingByID(a, id)
	affected, err := mcDeleteBinding(a, id)
	if err != nil {
		return "删除绑定失败"
	}
	if affected == 0 {
		return "绑定不存在"
	}
	if before != nil && before.ChannelID != nil {
		mcClearBindingsCache(a, *before.ChannelID)
	} else {
		mcClearBindingsCache(a, 0)
	}
	return ""
}
