// 保存用户自有源的写库阶段：更新（含归属校验）与新增。
//
// 从 sourcemanage_part2.go 的 SaveUserSource 抽出（原函数 209 行，超 50 行硬上限）。
// 两个阶段的归属判定都有「NULL vs 0」的历史坑，改动前务必读注释。
package app

import (
	"log"
	"strings"
)

// sourceExtClauses 阶段 3 渠道扩展列（api_sources）的 UPDATE/INSERT 片段。
// 只写显式 Set 且库里确实存在的列；未迁移库自动降级为旧列。
// PreserveFeatureFlags（用户端）整体不写。
func (a *App) sourceExtClauses(in SaveSourceInput, n saveSourceNormalized) (updCols string, updArgs []any, insCols, insHolders string, insArgs []any) {
	if in.PreserveFeatureFlags {
		return
	}
	cols := a.tableColumnSet("api_sources")
	type ext struct {
		col string
		val any
	}
	items := []ext{}
	add := func(col string, v any) {
		if cols[col] {
			items = append(items, ext{col: col, val: v})
		}
	}
	if in.ProviderIDSet {
		add("provider_id", in.ProviderID)
	}
	if in.WeightSet {
		add("weight", in.Weight)
	}
	if in.ConnectTimeoutMsSet {
		add("connect_timeout_ms", in.ConnectTimeoutMs)
	}
	if in.MaxConnsSet {
		add("max_conns", in.MaxConns)
	}
	if in.StatusReasonSet {
		add("status_reason", truncateUTF8(strings.TrimSpace(in.StatusReason), 120))
	}
	if in.DisabledAtSet {
		add("disabled_at", n.disabledAt)
	}
	if in.ModelMapCapabilitySet {
		add("model_map_capability", n.modelMapCap)
	}
	for _, e := range items {
		updCols += ", " + e.col + "=?"
		updArgs = append(updArgs, e.val)
		insCols += ", " + e.col
		insHolders += ",?"
		insArgs = append(insArgs, e.val)
	}
	return
}

// saveSourceUpdate 更新已有源并校验归属；全局源 user_id 为 NULL。
func (a *App) saveSourceUpdate(in SaveSourceInput, n saveSourceNormalized) SaveSourceResult {
	var ownerRow map[string]any
	var qerr error
	if in.UserID > 0 {
		ownerRow, qerr = a.DB.QueryRow(
			"SELECT id FROM api_sources WHERE id = ? AND user_id = ?", in.ID, in.UserID)
	} else {
		// 全局源：NULL 是规范写法；同时兼容历史脏数据 user_id=0
		//（早期 INSERT 写 0 而非 NULL，导致这批源建完就改不了）。
		ownerRow, qerr = a.DB.QueryRow(
			"SELECT id FROM api_sources WHERE id = ? AND (user_id IS NULL OR user_id = 0)", in.ID)
	}
	if qerr != nil || ownerRow == nil {
		return SaveSourceResult{Err: "源不存在或无权修改"}
	}
	// 保存前先记下旧别名：保存后据此判断「是否需要重建路由索引」。
	// 不比对就每次保存都全量重建，源多时是无谓开销。
	oldAliasRaw := ""
	if prev, err := a.DB.QueryRow("SELECT model_aliases FROM api_sources WHERE id = ?", in.ID); err == nil && prev != nil {
		oldAliasRaw = strOf(prev, "model_aliases")
	}

	// UPDATE 同样按归属分两支，避免 NULL = 0 让整条更新静默变成 0 行。
	//
	// 三态两列按 PreserveFeatureFlags 决定是否写：用户端表单没有这两个控件，
	// 必须保持库中原值，否则保存一次就把「跟随全局」改成「强制关闭」。
	featureCols, featureArgs := "", []any{}
	if !in.PreserveFeatureFlags {
		// 三态开关 + 三档冷却时长（2026-11-27）：都属「管理端专属控件」，
		// 用户端表单没有它们，必须整体保持库中原值。
		featureCols = ", session_affinity=?, key_exclusive=?" +
			", key_cooldown_sec=?, quota_cooldown_sec=?, credit_cooldown_sec=?" +
			", quota_cooldown_follow_reset=?"
		featureArgs = []any{
			in.SessionAffinity, in.KeyExclusive,
			clampCooldownInput(in.KeyCooldownSec),
			clampCooldownInput(in.QuotaCooldownSec),
			clampCooldownInput(in.CreditCooldownSec),
			BoolToIntVal(in.QuotaCooldownFollowReset == 1),
		}
	}
	extUpdCols, extUpdArgs, _, _, _ := a.sourceExtClauses(in, n)
	if err := a.execSourceUpdate(in, n, featureCols, featureArgs, extUpdCols, extUpdArgs); err != nil {
		return SaveSourceResult{Err: "保存失败"}
	}
	a.CacheClear("sources")
	// 模块 F：别名进了模型集合，路由索引必须跟着更新。
	// 开着 route_use_abilities 时，索引里没有别名 → 候选一开始就空 →
	// SourceSupports 的别名判断根本没机会执行，表现为「配了别名还是 503」。
	// 这里按「该源单源重建」而不是全量重建：开销只有几十行 DELETE/INSERT，
	// 换来索引与源配置永不失配（models 改动同样依赖这条）。
	if a.RouteUseAbilities() || AliasAffectsRouting(oldAliasRaw, n.aliases) {
		a.AbilitiesRebuild(in.ID)
	}
	if err := a.saveSourceKeys(in.ID, in.Keys); err != nil {
		// 对外固定文案：err 里是加密/驱动原文（可能含表名、密钥前缀、
		// 甚至上游返回的 message），只进日志，不进响应。
		log.Printf("保存源密钥失败 source_id=%d: %v", in.ID, err)
		return SaveSourceResult{Err: "密钥保存失败"}
	}
	return SaveSourceResult{ID: in.ID, Warnings: SourceAliasConflicts(n.aliases, in.Models)}
}

// saveSourceInsert 新增源；全局源 user_id 必须写 NULL（不是 0）。
func (a *App) saveSourceInsert(in SaveSourceInput, n saveSourceNormalized) SaveSourceResult {
	var owner any
	if in.UserID > 0 {
		owner = in.UserID
	} // 否则保持 nil → 写入 NULL

	// 三态两列同样按 PreserveFeatureFlags 决定：用户端新建源时表单没有该控件，
	// 不能写结构体零值 0（=强制关闭），而是**不写这两列**、交给列默认值 -1
	// （跟随全局）。这正是 triState 在管理端缺省时回 -1 的同一意图。
	insertCols, insertHolders, insertExtra := "", "", []any{}
	if !in.PreserveFeatureFlags {
		insertCols = ", session_affinity, key_exclusive" +
			", key_cooldown_sec, quota_cooldown_sec, credit_cooldown_sec" +
			", quota_cooldown_follow_reset"
		insertHolders = ",?,?,?,?,?,?"
		insertExtra = []any{
			in.SessionAffinity, in.KeyExclusive,
			clampCooldownInput(in.KeyCooldownSec),
			clampCooldownInput(in.QuotaCooldownSec),
			clampCooldownInput(in.CreditCooldownSec),
			BoolToIntVal(in.QuotaCooldownFollowReset == 1),
		}
	}
	insertArgs := []any{
		owner, in.Name, in.BaseURL, n.proto, in.BalanceURL, in.Priority, in.Status, in.UseProxy,
		string(n.modelsJSON), string(n.visionJSON), string(n.mapJSON), string(n.aliasesJSON),
		string(n.headersJSON), n.rateLimit, n.alipayJSON,
	}
	_, _, extInsCols, extInsHolders, extInsArgs := a.sourceExtClauses(in, n)
	insertArgs = append(insertArgs, insertExtra...)
	insertArgs = append(insertArgs, extInsArgs...)
	_, lastID, err := a.DB.Exec(
		`INSERT INTO api_sources
			(user_id, name, base_url, protocol, tier, balance_url, priority, status, use_proxy,
			 models, vision_models, model_map, model_aliases, extra_headers, rate_limit_codes, alipay_json`+
			insertCols+extInsCols+`)
		 VALUES (?,?,?,?,0,?,?,?,?,?,?,?,?,?,?,?`+insertHolders+extInsHolders+`)`, insertArgs...)
	if err != nil {
		return SaveSourceResult{Err: "保存失败"}
	}
	a.CacheClear("sources")
	// 新建源同样要进路由索引（含别名），否则开了 route_use_abilities 后新源不可达
	if a.RouteUseAbilities() || len(n.aliases) > 0 {
		a.AbilitiesRebuild(int(lastID))
	}
	if err := a.saveSourceKeys(int(lastID), in.Keys); err != nil {
		log.Printf("保存源密钥失败 source_id=%d: %v", lastID, err)
		return SaveSourceResult{Err: "密钥保存失败"}
	}
	return SaveSourceResult{ID: int(lastID), Warnings: SourceAliasConflicts(n.aliases, in.Models)}
}

// execSourceUpdate 执行 UPDATE（按归属分两支，避免 NULL = 0 让更新静默变成 0 行）
func (a *App) execSourceUpdate(in SaveSourceInput, n saveSourceNormalized, featureCols string, featureArgs []any, extCols string, extArgs []any) error {
	baseArgs := []any{
		in.Name, in.BaseURL, n.proto, in.BalanceURL, in.Priority,
		in.Status, in.UseProxy, string(n.modelsJSON), string(n.visionJSON),
		string(n.mapJSON), string(n.aliasesJSON), string(n.headersJSON), n.rateLimit, n.alipayJSON,
	}
	baseArgs = append(baseArgs, featureArgs...)
	baseArgs = append(baseArgs, extArgs...)

	if in.UserID > 0 {
		args := append(append([]any{}, baseArgs...), in.ID, in.UserID)
		_, _, err := a.DB.Exec(
			`UPDATE api_sources SET name=?, base_url=?, protocol=?, balance_url=?, priority=?,
			        status=?, use_proxy=?, models=?, vision_models=?, model_map=?, model_aliases=?,
			        extra_headers=?, rate_limit_codes=?, alipay_json=?`+featureCols+extCols+`
			 WHERE id = ? AND user_id = ?`, args...)
		return err
	}
	args := append(append([]any{}, baseArgs...), in.ID)
	_, _, err := a.DB.Exec(
		`UPDATE api_sources SET name=?, base_url=?, protocol=?, balance_url=?, priority=?,
		        status=?, use_proxy=?, models=?, vision_models=?, model_map=?, model_aliases=?,
		        extra_headers=?, rate_limit_codes=?, alipay_json=?`+featureCols+extCols+`
		 WHERE id = ? AND (user_id IS NULL OR user_id = 0)`, args...)
	return err
}
