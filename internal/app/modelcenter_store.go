// 模型注册中心数据访问层：绑定、能力定义/快照与 model_meta 探测值的集中参数化 SQL。
package app

import (
	"encoding/json"
	"strings"

	"aiapigo/internal/mydb"
)

// 表名常量：所有 SQL 只引用这些固定标识符，不接受请求参数拼表名/列名。
const (
	tableModelAliasBindings       = "model_alias_bindings"
	tableModelDefinitions         = "model_definitions"
	tableModelCapabilitySnapshots = "model_capability_snapshots"
	tableModelMeta                = "model_meta"
	tableAPISources               = "api_sources"
	tableAbilities                = "abilities"
)

const mcBindingCols = "id, public_model, provider_id, channel_id, upstream_model, upstream_model_id, priority, status, migrated_from"

// mcBindingRowToModel 行 → 强类型绑定（NULL 保持 nil 指针）。
func mcBindingRowToModel(r map[string]any) ModelBinding {
	return ModelBinding{
		ID:              int64(intOf(r, "id")),
		PublicModel:     strOf(r, "public_model"),
		ProviderID:      IntPtrOf(r, "provider_id"),
		ChannelID:       IntPtrOf(r, "channel_id"),
		UpstreamModel:   strOf(r, "upstream_model"),
		UpstreamModelID: IntPtrOf(r, "upstream_model_id"),
		Priority:        intOf(r, "priority"),
		Status:          intOf(r, "status"),
		MigratedFrom:    strOf(r, "migrated_from"),
	}
}

// mcLoadChannelBindings 读渠道可用绑定：渠道专属 + 所属供应商范围，启用状态，按 priority、id 升序。
func mcLoadChannelBindings(a *App, channelID int) ([]ModelBinding, error) {
	row, err := a.DB.QueryRow("SELECT provider_id FROM "+tableAPISources+" WHERE id = ? LIMIT 1", channelID)
	if err == mydb.ErrNoRows {
		return []ModelBinding{}, nil
	}
	if err != nil {
		return nil, err
	}
	providerID := intOf(row, "provider_id")
	rows, err := a.DB.Query(
		"SELECT "+mcBindingCols+" FROM "+tableModelAliasBindings+
			" WHERE status = 1 AND (channel_id = ? OR (channel_id IS NULL AND provider_id = ?))"+
			" ORDER BY priority ASC, id ASC", channelID, providerID)
	if err != nil {
		return nil, err
	}
	out := make([]ModelBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcBindingRowToModel(r))
	}
	return out, nil
}

// mcLoadLatestSnapshotCap 最新一条匹配渠道+上游模型的能力快照。
func mcLoadLatestSnapshotCap(a *App, channelID int, upstreamModel string) (*ModelCapability, bool, error) {
	row, err := a.DB.QueryRow(
		"SELECT capabilities FROM "+tableModelCapabilitySnapshots+
			" WHERE channel_id = ? AND upstream_model = ? ORDER BY id DESC LIMIT 1", channelID, upstreamModel)
	if err == mydb.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if c, ok := mcCapFromJSON(strOf(row, "capabilities")); ok {
		return &c, true, nil
	}
	return nil, false, nil
}

// mcLoadUpstreamDefinitionCap scope=upstream 的能力定义。
func mcLoadUpstreamDefinitionCap(a *App, upstreamModel string) (*ModelCapability, bool, error) {
	row, err := a.DB.QueryRow(
		"SELECT capabilities FROM "+tableModelDefinitions+
			" WHERE scope = 'upstream' AND model_key = ? LIMIT 1", upstreamModel)
	if err == mydb.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if c, ok := mcCapFromJSON(strOf(row, "capabilities")); ok {
		return &c, true, nil
	}
	return nil, false, nil
}

// mcLoadModelMetaCap 读 model_meta 探测值；NULL 列保持未知。
func mcLoadModelMetaCap(a *App, channelID int, upstreamModel string) (*ModelCapability, bool, error) {
	row, err := a.DB.QueryRow(
		"SELECT context_window, max_output_tokens, supports_tools, supports_reasoning, vision, effort_json FROM "+
			tableModelMeta+" WHERE source_id = ? AND model_id = ? LIMIT 1", channelID, upstreamModel)
	if err == mydb.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var c ModelCapability
	c.ContextWindow = IntPtrOf(row, "context_window")
	c.MaxOutputTokens = IntPtrOf(row, "max_output_tokens")
	if p := IntPtrOf(row, "supports_tools"); p != nil {
		b := *p != 0
		c.Tools = &b
	}
	if p := IntPtrOf(row, "supports_reasoning"); p != nil {
		b := *p != 0
		c.Reasoning = &b
	}
	if p := IntPtrOf(row, "vision"); p != nil {
		b := *p != 0
		c.Vision = &b
	}
	if raw := strings.TrimSpace(strOf(row, "effort_json")); raw != "" {
		c.ReasoningEffort = mcEffortFromMetaJSON(raw)
	}
	if !c.hasAny() {
		return nil, false, nil
	}
	return &c, true, nil
}

// mcEffortFromMetaJSON 把 model_meta.effort_json 归一到 reasoning_effort。
func mcEffortFromMetaJSON(raw string) *ReasoningEffort {
	var d effortJSONShape
	if json.Unmarshal([]byte(raw), &d) != nil {
		return nil
	}
	var native []string
	for _, o := range d.Options {
		if s, ok := o.(string); ok {
			native = append(native, s)
		}
	}
	for _, cfg := range d.ByFunction {
		if !cfg.SupportThinking {
			continue
		}
		for _, o := range cfg.Options {
			if s, ok := o.(string); ok {
				native = append(native, s)
			}
		}
	}
	var levels []string
	seen := map[string]bool{}
	for _, n := range native {
		if c, ok := effortCanonical(n); ok && !seen[c] {
			seen[c] = true
			levels = append(levels, c)
		}
	}
	if len(levels) > 0 {
		return &ReasoningEffort{Levels: levels}
	}
	if d.Unsupported {
		b := false
		return &ReasoningEffort{Enabled: &b}
	}
	return nil
}

// mcFindSnapshotByHash 同渠道+上游模型+能力哈希复用快照。
func mcFindSnapshotByHash(a *App, channelID int, upstreamModel, hash string) (int64, bool, error) {
	row, err := a.DB.QueryRow(
		"SELECT id FROM "+tableModelCapabilitySnapshots+
			" WHERE channel_id = ? AND upstream_model = ? AND capability_hash = ? ORDER BY id ASC LIMIT 1",
		channelID, upstreamModel, hash)
	if err == mydb.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return int64(intOf(row, "id")), true, nil
}

// mcInsertSnapshot 写入能力快照（provider_id 留空，后续按需回填）。
func mcInsertSnapshot(a *App, channelID int, upstreamModel, capabilities, hash, from string) (int64, error) {
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+tableModelCapabilitySnapshots+
			" (provider_id, channel_id, upstream_model, version, capabilities, capability_hash, captured_from)"+
			" VALUES (NULL, ?, ?, '', ?, ?, ?)",
		channelID, upstreamModel, capabilities, hash, from)
	return lastID, err
}

// mcListBindings 绑定列表查询（仅固定列名，条件参数化）。
func mcListBindings(a *App, f BindingFilter) ([]ModelBinding, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.PublicModel != "" {
		where = append(where, "public_model = ?")
		args = append(args, f.PublicModel)
	}
	if f.ChannelID > 0 {
		where = append(where, "channel_id = ?")
		args = append(args, f.ChannelID)
	}
	if f.ProviderID > 0 {
		where = append(where, "provider_id = ?")
		args = append(args, f.ProviderID)
	}
	if f.Status != nil {
		where = append(where, "status = ?")
		args = append(args, *f.Status)
	}
	sql := "SELECT " + mcBindingCols + " FROM " + tableModelAliasBindings + " WHERE " + strings.Join(where, " AND ") + " ORDER BY priority ASC, id ASC"
	if f.Limit > 0 {
		sql += " LIMIT ?"
		args = append(args, f.Limit)
		if f.Offset > 0 {
			sql += " OFFSET ?"
			args = append(args, f.Offset)
		}
	}
	rows, err := a.DB.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	out := make([]ModelBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcBindingRowToModel(r))
	}
	return out, nil
}

// mcBindingByID 按主键取绑定；不存在返回 (nil,nil)。
func mcBindingByID(a *App, id int64) (*ModelBinding, error) {
	row, err := a.DB.QueryRow("SELECT "+mcBindingCols+" FROM "+tableModelAliasBindings+" WHERE id = ? LIMIT 1", id)
	if err == mydb.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b := mcBindingRowToModel(row)
	return &b, nil
}

// mcBindingsByChannelUpstream 查同渠道同上游模型的全部绑定（大小写由库 collation 处理）。
func mcBindingsByChannelUpstream(a *App, channelID int, upstreamModel string, excludeID int64) ([]ModelBinding, error) {
	rows, err := a.DB.Query(
		"SELECT "+mcBindingCols+" FROM "+tableModelAliasBindings+
			" WHERE channel_id = ? AND upstream_model = ? AND id <> ? ORDER BY id ASC",
		channelID, upstreamModel, excludeID)
	if err != nil {
		return nil, err
	}
	out := make([]ModelBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcBindingRowToModel(r))
	}
	return out, nil
}

// mcInsertBinding 新增绑定，返回自增 id。
func mcInsertBinding(a *App, in BindingInput) (int64, error) {
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+tableModelAliasBindings+
			" (public_model, provider_id, channel_id, upstream_model, upstream_model_id, priority, status, migrated_from)"+
			" VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		in.PublicModel, in.ProviderID, in.ChannelID, in.UpstreamModel, in.UpstreamModelID,
		in.Priority, in.Status, in.MigratedFrom)
	return lastID, err
}

// mcUpdateBinding 按主键更新绑定，返回受影响行数。
func mcUpdateBinding(a *App, in BindingInput) (int64, error) {
	affected, _, err := a.DB.Exec(
		"UPDATE "+tableModelAliasBindings+
			" SET public_model = ?, provider_id = ?, channel_id = ?, upstream_model = ?, upstream_model_id = ?,"+
			" priority = ?, status = ?, migrated_from = ? WHERE id = ?",
		in.PublicModel, in.ProviderID, in.ChannelID, in.UpstreamModel, in.UpstreamModelID,
		in.Priority, in.Status, in.MigratedFrom, in.ID)
	return affected, err
}

// mcDeleteBinding 删除绑定，返回受影响行数。
func mcDeleteBinding(a *App, id int64) (int64, error) {
	affected, _, err := a.DB.Exec("DELETE FROM "+tableModelAliasBindings+" WHERE id = ?", id)
	return affected, err
}
