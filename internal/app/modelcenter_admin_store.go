// 模型中心管理端数据访问：能力定义/版本/上游模型/价格版本/能力快照的集中参数化 SQL。
package app

import (
	"errors"
	"strings"

	"aiapigo/internal/mydb"
)

// 表名常量：所有 SQL 只引用固定标识符，不接受请求参数拼表名/列名。
const (
	mcAdminTableModelVersions      = "model_versions"
	mcAdminTableUpstreamModels     = "upstream_models"
	mcAdminTableModelPriceVersions = "model_price_versions"
)

const mcAdminDefinitionCols = "id, model_key, scope, capabilities, params, source"
const mcAdminVersionCols = "id, model_key, scope, version, status, capabilities_def_id, effective_from, effective_to"
const mcAdminUpstreamCols = "id, provider_id, upstream_name, channel_id, display_name, status"
const mcAdminPriceVersionCols = "id, model_key, scope, price_rule_id, version, effective_from, effective_to, created_at"
const mcAdminSnapshotCols = "id, provider_id, channel_id, upstream_model, version, capabilities, capability_hash, captured_from, created_at"

var mcAdminErrDBUnavailable = errors.New("数据库不可用")

// ---- 能力定义 ----

func mcDefRowToModel(r map[string]any) ModelDefinition {
	return ModelDefinition{
		ID:           intOf(r, "id"),
		ModelKey:     strOf(r, "model_key"),
		Scope:        strOf(r, "scope"),
		Capabilities: strOf(r, "capabilities"),
		Params:       strOf(r, "params"),
		Source:       strOf(r, "source"),
	}
}

// ListModelDefinitions 能力定义列表，可按 scope/model_key 过滤。
func (a *App) ListModelDefinitions(scope, modelKey string) ([]ModelDefinition, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	where, args := []string{"1=1"}, []any{}
	if s := strings.TrimSpace(scope); s != "" {
		where = append(where, "scope = ?")
		args = append(args, s)
	}
	if k := strings.TrimSpace(modelKey); k != "" {
		where = append(where, "model_key = ?")
		args = append(args, k)
	}
	rows, err := a.DB.Query("SELECT "+mcAdminDefinitionCols+" FROM "+tableModelDefinitions+
		" WHERE "+strings.Join(where, " AND ")+" ORDER BY scope ASC, model_key ASC", args...)
	if err != nil {
		return nil, err
	}
	out := make([]ModelDefinition, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcDefRowToModel(r))
	}
	return out, nil
}

// SaveModelDefinition 新增/更新能力定义（ID=0 时按 scope+model_key 复用已有行）。
func (a *App) SaveModelDefinition(in ModelDefinitionInput) (int, string) {
	if a == nil || a.DB == nil {
		return 0, "数据库不可用"
	}
	in, msg := ValidateModelDefinitionInput(in)
	if msg != "" {
		return 0, msg
	}
	if in.ID <= 0 {
		row, err := a.DB.QueryRow("SELECT id FROM "+tableModelDefinitions+" WHERE scope = ? AND model_key = ? LIMIT 1", in.Scope, in.ModelKey)
		if err == nil && row != nil {
			in.ID = intOf(row, "id")
		} else if err != nil && err != mydb.ErrNoRows {
			return 0, "查询能力定义失败"
		}
	}
	if in.ID > 0 {
		existRow, err := a.DB.QueryRow("SELECT id FROM "+tableModelDefinitions+" WHERE id = ? LIMIT 1", in.ID)
		if err == mydb.ErrNoRows || (err == nil && existRow == nil) {
			return 0, "能力定义不存在"
		}
		if err != nil {
			return 0, "查询能力定义失败"
		}
		_, _, err = a.DB.Exec(
			"UPDATE "+tableModelDefinitions+" SET model_key=?, scope=?, capabilities=?, params=?, source=? WHERE id=?",
			in.ModelKey, in.Scope, in.Capabilities, in.Params, in.Source, in.ID)
		if err != nil {
			if isDuplicateRowErr(err) {
				return 0, "同一 scope 下模型键已存在"
			}
			return 0, "保存能力定义失败"
		}
		return in.ID, ""
	}
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+tableModelDefinitions+" (model_key, scope, capabilities, params, source) VALUES (?,?,?,?,?)",
		in.ModelKey, in.Scope, in.Capabilities, in.Params, in.Source)
	if err != nil {
		if isDuplicateRowErr(err) {
			return 0, "同一 scope 下模型键已存在"
		}
		return 0, "保存能力定义失败"
	}
	return int(lastID), ""
}

// DeleteModelDefinition 删除能力定义；仍被模型版本引用时拒绝。
func (a *App) DeleteModelDefinition(id int) string {
	if a == nil || a.DB == nil {
		return "数据库不可用"
	}
	if id <= 0 {
		return "能力定义 ID 无效"
	}
	var refs int
	if row, err := a.DB.QueryRow("SELECT COUNT(*) AS c FROM "+mcAdminTableModelVersions+" WHERE capabilities_def_id = ?", id); err == nil && row != nil {
		refs = intOf(row, "c")
	} else if err != nil && err != mydb.ErrNoRows {
		return "查询能力定义引用失败"
	}
	if refs > 0 {
		return "该能力定义仍被 " + Itoa(refs) + " 个模型版本引用，无法删除"
	}
	affected, _, err := a.DB.Exec("DELETE FROM "+tableModelDefinitions+" WHERE id = ?", id)
	if err != nil {
		return "删除能力定义失败"
	}
	if affected == 0 {
		return "能力定义不存在"
	}
	return ""
}

// ---- 模型版本 ----

func mcVersionRowToModel(r map[string]any) ModelVersion {
	return ModelVersion{
		ID:                intOf(r, "id"),
		ModelKey:          strOf(r, "model_key"),
		Scope:             strOf(r, "scope"),
		Version:           strOf(r, "version"),
		Status:            intOf(r, "status"),
		CapabilitiesDefID: IntPtrOf(r, "capabilities_def_id"),
		EffectiveFrom:     nonEmptyStrPtr(strOf(r, "effective_from")),
		EffectiveTo:       nonEmptyStrPtr(strOf(r, "effective_to")),
	}
}

// ListModelVersions 模型版本列表，可按 scope/model_key 过滤。
func (a *App) ListModelVersions(scope, modelKey string) ([]ModelVersion, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	where, args := []string{"1=1"}, []any{}
	if s := strings.TrimSpace(scope); s != "" {
		where = append(where, "scope = ?")
		args = append(args, s)
	}
	if k := strings.TrimSpace(modelKey); k != "" {
		where = append(where, "model_key = ?")
		args = append(args, k)
	}
	rows, err := a.DB.Query("SELECT "+mcAdminVersionCols+" FROM "+mcAdminTableModelVersions+
		" WHERE "+strings.Join(where, " AND ")+" ORDER BY scope ASC, model_key ASC, id ASC", args...)
	if err != nil {
		return nil, err
	}
	out := make([]ModelVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcVersionRowToModel(r))
	}
	return out, nil
}

// SaveModelVersion 新增/更新模型版本（ID=0 时按 scope+model_key+version 复用已有行）。
func (a *App) SaveModelVersion(in ModelVersionInput) (int, string) {
	if a == nil || a.DB == nil {
		return 0, "数据库不可用"
	}
	in, msg := ValidateModelVersionInput(in)
	if msg != "" {
		return 0, msg
	}
	if in.ID <= 0 {
		row, err := a.DB.QueryRow(
			"SELECT id FROM "+mcAdminTableModelVersions+" WHERE scope = ? AND model_key = ? AND version = ? LIMIT 1",
			in.Scope, in.ModelKey, in.Version)
		if err == nil && row != nil {
			in.ID = intOf(row, "id")
		} else if err != nil && err != mydb.ErrNoRows {
			return 0, "查询模型版本失败"
		}
	}
	if in.ID > 0 {
		status := 1
		old, err := a.DB.QueryRow("SELECT status FROM "+mcAdminTableModelVersions+" WHERE id = ? LIMIT 1", in.ID)
		if err == mydb.ErrNoRows || (err == nil && old == nil) {
			return 0, "模型版本不存在"
		}
		if err != nil {
			return 0, "查询模型版本失败"
		}
		status = intOf(old, "status")
		if in.Status != nil {
			status = *in.Status
		}
		if _, _, err := a.DB.Exec(
			"UPDATE "+mcAdminTableModelVersions+" SET model_key=?, scope=?, version=?, status=?, capabilities_def_id=?, effective_from=?, effective_to=? WHERE id=?",
			in.ModelKey, in.Scope, in.Version, status, in.CapabilitiesDefID, in.EffectiveFrom, in.EffectiveTo, in.ID); err != nil {
			if isDuplicateRowErr(err) {
				return 0, "同一 scope 下模型键与版本已存在"
			}
			return 0, "保存模型版本失败"
		}
		return in.ID, ""
	}
	status := 1
	if in.Status != nil {
		status = *in.Status
	}
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+mcAdminTableModelVersions+" (model_key, scope, version, status, capabilities_def_id, effective_from, effective_to) VALUES (?,?,?,?,?,?,?)",
		in.ModelKey, in.Scope, in.Version, status, in.CapabilitiesDefID, in.EffectiveFrom, in.EffectiveTo)
	if err != nil {
		if isDuplicateRowErr(err) {
			return 0, "同一 scope 下模型键与版本已存在"
		}
		return 0, "保存模型版本失败"
	}
	return int(lastID), ""
}

// DeleteModelVersion 删除模型版本。
func (a *App) DeleteModelVersion(id int) string {
	if a == nil || a.DB == nil {
		return "数据库不可用"
	}
	if id <= 0 {
		return "模型版本 ID 无效"
	}
	affected, _, err := a.DB.Exec("DELETE FROM "+mcAdminTableModelVersions+" WHERE id = ?", id)
	if err != nil {
		return "删除模型版本失败"
	}
	if affected == 0 {
		return "模型版本不存在"
	}
	return ""
}

// ---- 上游模型 ----

func mcUpstreamRowToModel(r map[string]any) UpstreamModel {
	return UpstreamModel{
		ID:           intOf(r, "id"),
		ProviderID:   intOf(r, "provider_id"),
		UpstreamName: strOf(r, "upstream_name"),
		ChannelID:    IntPtrOf(r, "channel_id"),
		DisplayName:  strOf(r, "display_name"),
		Status:       intOf(r, "status"),
	}
}

// ListUpstreamModels 上游模型列表，可按供应商/渠道过滤。
func (a *App) ListUpstreamModels(providerID, channelID int) ([]UpstreamModel, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	where, args := []string{"1=1"}, []any{}
	if providerID > 0 {
		where = append(where, "provider_id = ?")
		args = append(args, providerID)
	}
	if channelID > 0 {
		where = append(where, "channel_id = ?")
		args = append(args, channelID)
	}
	rows, err := a.DB.Query("SELECT "+mcAdminUpstreamCols+" FROM "+mcAdminTableUpstreamModels+
		" WHERE "+strings.Join(where, " AND ")+" ORDER BY provider_id ASC, id ASC", args...)
	if err != nil {
		return nil, err
	}
	out := make([]UpstreamModel, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcUpstreamRowToModel(r))
	}
	return out, nil
}

// SaveUpstreamModel 新增/更新上游模型；供应商必须存在。
func (a *App) SaveUpstreamModel(in UpstreamModelInput) (int, string) {
	if a == nil || a.DB == nil {
		return 0, "数据库不可用"
	}
	in, msg := ValidateUpstreamModelInput(in)
	if msg != "" {
		return 0, msg
	}
	if row, err := a.DB.QueryRow("SELECT id FROM "+tableProviders+" WHERE id = ? LIMIT 1", in.ProviderID); err != nil {
		if err == mydb.ErrNoRows {
			return 0, "供应商不存在"
		}
		return 0, "查询供应商失败"
	} else if row == nil {
		return 0, "供应商不存在"
	}
	if in.ID > 0 {
		old, err := a.upstreamModelByID(in.ID)
		if err != nil {
			return 0, "查询上游模型失败"
		}
		if old == nil {
			return 0, "上游模型不存在"
		}
		status := old.Status
		if in.Status != nil {
			status = *in.Status
		}
		_, _, err = a.DB.Exec(
			"UPDATE "+mcAdminTableUpstreamModels+" SET provider_id=?, upstream_name=?, channel_id=?, display_name=?, status=? WHERE id=?",
			in.ProviderID, in.UpstreamName, in.ChannelID, in.DisplayName, status, in.ID)
		if err != nil {
			if isDuplicateRowErr(err) {
				return 0, "该供应商下上游模型已存在"
			}
			return 0, "保存上游模型失败"
		}
		return in.ID, ""
	}
	status := 1
	if in.Status != nil {
		status = *in.Status
	}
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+mcAdminTableUpstreamModels+" (provider_id, upstream_name, channel_id, display_name, status) VALUES (?,?,?,?,?)",
		in.ProviderID, in.UpstreamName, in.ChannelID, in.DisplayName, status)
	if err != nil {
		if isDuplicateRowErr(err) {
			return 0, "该供应商下上游模型已存在"
		}
		return 0, "保存上游模型失败"
	}
	return int(lastID), ""
}

func (a *App) upstreamModelByID(id int) (*UpstreamModel, error) {
	row, err := a.DB.QueryRow("SELECT "+mcAdminUpstreamCols+" FROM "+mcAdminTableUpstreamModels+" WHERE id = ? LIMIT 1", id)
	if err == mydb.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := mcUpstreamRowToModel(row)
	return &m, nil
}

// DeleteUpstreamModel 删除上游模型。
func (a *App) DeleteUpstreamModel(id int) string {
	if a == nil || a.DB == nil {
		return "数据库不可用"
	}
	if id <= 0 {
		return "上游模型 ID 无效"
	}
	affected, _, err := a.DB.Exec("DELETE FROM "+mcAdminTableUpstreamModels+" WHERE id = ?", id)
	if err != nil {
		return "删除上游模型失败"
	}
	if affected == 0 {
		return "上游模型不存在"
	}
	return ""
}

// ---- 价格版本 ----

func mcPriceVersionRowToModel(r map[string]any) ModelPriceVersion {
	return ModelPriceVersion{
		ID:            intOf(r, "id"),
		ModelKey:      strOf(r, "model_key"),
		Scope:         strOf(r, "scope"),
		PriceRuleID:   intOf(r, "price_rule_id"),
		Version:       strOf(r, "version"),
		EffectiveFrom: strOf(r, "effective_from"),
		EffectiveTo:   nonEmptyStrPtr(strOf(r, "effective_to")),
		CreatedAt:     strOf(r, "created_at"),
	}
}

// ListModelPriceVersions 价格版本列表，可按 scope/model_key 过滤。
func (a *App) ListModelPriceVersions(scope, modelKey string) ([]ModelPriceVersion, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	where, args := []string{"1=1"}, []any{}
	if s := strings.TrimSpace(scope); s != "" {
		where = append(where, "scope = ?")
		args = append(args, s)
	}
	if k := strings.TrimSpace(modelKey); k != "" {
		where = append(where, "model_key = ?")
		args = append(args, k)
	}
	rows, err := a.DB.Query("SELECT "+mcAdminPriceVersionCols+" FROM "+mcAdminTableModelPriceVersions+
		" WHERE "+strings.Join(where, " AND ")+" ORDER BY scope ASC, model_key ASC, effective_from DESC, id DESC", args...)
	if err != nil {
		return nil, err
	}
	out := make([]ModelPriceVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcPriceVersionRowToModel(r))
	}
	return out, nil
}

// SaveModelPriceVersion 新增/更新价格版本关联（ID>0 为更新）。
func (a *App) SaveModelPriceVersion(in ModelPriceVersionInput) (int, string) {
	if a == nil || a.DB == nil {
		return 0, "数据库不可用"
	}
	in, msg := ValidateModelPriceVersionInput(in)
	if msg != "" {
		return 0, msg
	}
	if in.ID > 0 {
		existRow, err := a.DB.QueryRow("SELECT id FROM "+mcAdminTableModelPriceVersions+" WHERE id = ? LIMIT 1", in.ID)
		if err == mydb.ErrNoRows || (err == nil && existRow == nil) {
			return 0, "价格版本不存在"
		}
		if err != nil {
			return 0, "查询价格版本失败"
		}
		_, _, err = a.DB.Exec(
			"UPDATE "+mcAdminTableModelPriceVersions+" SET model_key=?, scope=?, price_rule_id=?, version=?, effective_from=?, effective_to=? WHERE id=?",
			in.ModelKey, in.Scope, in.PriceRuleID, in.Version, in.EffectiveFrom, in.EffectiveTo, in.ID)
		if err != nil {
			return 0, "保存价格版本失败"
		}
		return in.ID, ""
	}
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+mcAdminTableModelPriceVersions+" (model_key, scope, price_rule_id, version, effective_from, effective_to) VALUES (?,?,?,?,?,?)",
		in.ModelKey, in.Scope, in.PriceRuleID, in.Version, in.EffectiveFrom, in.EffectiveTo)
	if err != nil {
		return 0, "保存价格版本失败"
	}
	return int(lastID), ""
}

// DeleteModelPriceVersion 删除价格版本关联。
func (a *App) DeleteModelPriceVersion(id int) string {
	if a == nil || a.DB == nil {
		return "数据库不可用"
	}
	if id <= 0 {
		return "价格版本 ID 无效"
	}
	affected, _, err := a.DB.Exec("DELETE FROM "+mcAdminTableModelPriceVersions+" WHERE id = ?", id)
	if err != nil {
		return "删除价格版本失败"
	}
	if affected == 0 {
		return "价格版本不存在"
	}
	return ""
}

// ---- 能力快照 ----

// ListCapabilitySnapshots 能力快照只读查询（按渠道/上游模型过滤，id 倒序）。
func (a *App) ListCapabilitySnapshots(channelID int, upstreamModel string, limit int) ([]ModelCapabilitySnapshot, error) {
	if a == nil || a.DB == nil {
		return nil, mcAdminErrDBUnavailable
	}
	where, args := []string{"1=1"}, []any{}
	if channelID > 0 {
		where = append(where, "channel_id = ?")
		args = append(args, channelID)
	}
	if um := strings.TrimSpace(upstreamModel); um != "" {
		where = append(where, "upstream_model = ?")
		args = append(args, um)
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	args = append(args, limit)
	rows, err := a.DB.Query("SELECT "+mcAdminSnapshotCols+" FROM "+tableModelCapabilitySnapshots+
		" WHERE "+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	out := make([]ModelCapabilitySnapshot, 0, len(rows))
	for _, r := range rows {
		out = append(out, ModelCapabilitySnapshot{
			ID:             intOf(r, "id"),
			ProviderID:     IntPtrOf(r, "provider_id"),
			ChannelID:      IntPtrOf(r, "channel_id"),
			UpstreamModel:  strOf(r, "upstream_model"),
			Version:        strOf(r, "version"),
			Capabilities:   strOf(r, "capabilities"),
			CapabilityHash: strOf(r, "capability_hash"),
			CapturedFrom:   strOf(r, "captured_from"),
			CreatedAt:      strOf(r, "created_at"),
		})
	}
	return out, nil
}

// ---- 绑定读取辅助 ----

// BindingByID 按主键取绑定（供管理端更新时保留未提交的 status）。
func (a *App) BindingByID(id int64) (*ModelBinding, bool) {
	if a == nil || a.DB == nil || id <= 0 {
		return nil, false
	}
	b, err := mcBindingByID(a, id)
	if err != nil || b == nil {
		return nil, false
	}
	return b, true
}
