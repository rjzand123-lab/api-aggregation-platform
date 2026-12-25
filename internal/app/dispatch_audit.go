// 调度审计：决策落库（采样、失败 100%、超长截断标记）与管理端查询（脱敏）。
package app

import (
	"encoding/json"
	"math/rand"
	"strings"

	"aiapigo/internal/config"
)

const (
	dispatchAuditJSONLimit    = 16384
	dispatchAuditDefaultLimit = 50
	dispatchAuditMaxLimit     = 200
)

// dispatchAuditRoll 采样掷点（返回 [0,100)；测试可替换）。
var dispatchAuditRoll = func() int { return rand.Intn(100) }

// DispatchAuditSample 采样百分比（0~100；注册表校验，越界回退默认 1）。
func (a *App) DispatchAuditSample() int {
	if a == nil {
		return 1
	}
	if spec, ok := config.SpecOf("dispatch_audit_sample"); ok {
		n, _ := config.ParseSpecInt(spec, a.SettingGet("dispatch_audit_sample", ""))
		return n
	}
	n := a.SettingInt("dispatch_audit_sample", 1)
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

// dispatchAuditSampled 采样判定：失败请求恒写；成功请求按百分比（roll∈[0,100)）。
func dispatchAuditSampled(failed bool, sample, roll int) bool {
	if failed {
		return true
	}
	if sample <= 0 {
		return false
	}
	if sample >= 100 {
		return true
	}
	return roll < sample
}

// WriteDispatchDecision 写调度决策；采样未命中/DB 不可用/表缺失返回 0（不阻断请求）。
func (a *App) WriteDispatchDecision(req DispatchRequest, dec DispatchDecision) int64 {
	return a.writeDispatchDecision(req, dec, false)
}

// writeDispatchDecision preSampled=true 时跳过采样（调用方已掷点或失败强制记录）。
func (a *App) writeDispatchDecision(req DispatchRequest, dec DispatchDecision, preSampled bool) int64 {
	if a == nil || a.DB == nil {
		return 0
	}
	if !preSampled && !dispatchAuditSampled(dec.Failed, a.DispatchAuditSample(), dispatchAuditRoll()) {
		return 0
	}
	row := buildDispatchDecisionRow(req, dec)
	_, id, err := a.DB.Exec(
		"INSERT INTO dispatch_decisions (request_id, client_key_id, public_model, strategy, "+
			"candidates_json, excluded_json, chosen_channel_id, chosen_account_id, chosen_upstream_model, "+
			"capability_snapshot_id, reason, session_id) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
		row["request_id"], row["client_key_id"], row["public_model"], row["strategy"],
		row["candidates_json"], row["excluded_json"], row["chosen_channel_id"], row["chosen_account_id"],
		row["chosen_upstream_model"], row["capability_snapshot_id"], row["reason"], row["session_id"])
	if err != nil {
		return 0
	}
	return id
}

// buildDispatchDecisionRow 构造落库行（脱敏：不写任何凭据，账号仅 id 与公开 account_key 摘要）。
func buildDispatchDecisionRow(req DispatchRequest, dec DispatchDecision) map[string]any {
	sessionID := dec.SessionID
	if sessionID == "" {
		sessionID = req.SessionID
	}
	row := map[string]any{
		"request_id":             truncateUTF8(req.RequestID, 64),
		"client_key_id":          nil,
		"public_model":           truncateUTF8(req.PublicModel, 191),
		"strategy":               truncateUTF8(dec.Strategy, 64),
		"candidates_json":        dispatchAuditJSON(dispatchCandidateAudit(dec.Candidates), dispatchAuditJSONLimit),
		"excluded_json":          dispatchAuditJSON(dispatchExcludedAudit(dec.Excluded), dispatchAuditJSONLimit),
		"chosen_channel_id":      nil,
		"chosen_account_id":      nil,
		"chosen_upstream_model":  truncateUTF8(dec.UpstreamModel, 191),
		"capability_snapshot_id": nil,
		"reason":                 truncateUTF8(dec.Reason, 255),
		"session_id":             truncateUTF8(sessionID, 191),
	}
	if req.ClientKeyID > 0 {
		row["client_key_id"] = req.ClientKeyID
	}
	if dec.Chosen != nil {
		if dec.Chosen.ChannelID > 0 {
			row["chosen_channel_id"] = dec.Chosen.ChannelID
		}
		if dec.Chosen.AccountID > 0 {
			row["chosen_account_id"] = dec.Chosen.AccountID
		}
		if dec.UpstreamModel == "" && dec.Chosen.UpstreamModel != "" {
			row["chosen_upstream_model"] = truncateUTF8(dec.Chosen.UpstreamModel, 191)
		}
	}
	if dec.CapabilitySnapshotID > 0 {
		row["capability_snapshot_id"] = dec.CapabilitySnapshotID
	}
	return row
}

// dispatchAuditJSON 序列化审计列表；超长时截断并输出 {"truncated":true,"items":[...]}。
func dispatchAuditJSON(items any, limit int) string {
	if limit <= 0 {
		limit = dispatchAuditJSONLimit
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	if len(raw) <= limit {
		return string(raw)
	}
	list, ok := items.([]map[string]any)
	if !ok {
		return `{"truncated":true,"items":[]}`
	}
	kept := make([]map[string]any, 0, len(list))
	size := 0
	budget := limit - 40
	for _, it := range list {
		b, e := json.Marshal(it)
		if e != nil {
			continue
		}
		if size+len(b)+1 > budget {
			break
		}
		kept = append(kept, it)
		size += len(b) + 1
	}
	out, e := json.Marshal(map[string]any{"truncated": true, "items": kept})
	if e != nil || len(out) > limit {
		return `{"truncated":true,"items":[]}`
	}
	return string(out)
}

// dispatchCandidateAudit 候选审计摘要（不含凭据与账号密钥值）。
func dispatchCandidateAudit(cands []DispatchCandidate) []map[string]any {
	out := make([]map[string]any, 0, len(cands))
	for _, c := range cands {
		m := map[string]any{
			"provider_id": c.ProviderID, "channel_id": c.ChannelID, "account_id": c.AccountID,
			"score": c.Score, "strategy": c.Strategy, "strategy_rank": c.StrategyRank,
			"channel_weight": c.ChannelWeight, "account_weight": c.AccountWeight,
			"cost": c.Cost, "latency_ms": c.LatencyMs, "success_rate": c.SuccessRate,
			"concurrency": c.Concurrency,
		}
		if c.UpstreamModel != "" {
			m["upstream_model"] = c.UpstreamModel
		}
		out = append(out, m)
	}
	return out
}

// dispatchExcludedAudit 排除原因审计摘要。
func dispatchExcludedAudit(ex []DispatchExcluded) []map[string]any {
	out := make([]map[string]any, 0, len(ex))
	for _, e := range ex {
		out = append(out, map[string]any{
			"scope": e.Scope, "id": e.ID, "reason": e.Reason, "detail": truncateUTF8(e.Detail, 200),
		})
	}
	return out
}

// ListDispatchDecisions 管理端查询调度决策（仅白名单列，结果脱敏）。
func (a *App) ListDispatchDecisions(filter map[string]any) []map[string]any {
	if a == nil || a.DB == nil {
		return nil
	}
	query, args := dispatchDecisionQuery(filter)
	rows, err := a.DB.Query(query, args...)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, dispatchSanitizeRow(r))
	}
	return out
}

// dispatchDecisionQuery 构造参数化查询（过滤字段白名单，limit 夹紧 1..200）。
func dispatchDecisionQuery(filter map[string]any) (string, []any) {
	where := make([]string, 0, 8)
	args := make([]any, 0, 10)
	strFilter := func(key, col string) {
		if v, ok := filter[key].(string); ok && strings.TrimSpace(v) != "" {
			where = append(where, col+" = ?")
			args = append(args, strings.TrimSpace(v))
		}
	}
	intFilter := func(key, col string) {
		if n := dispatchAnyInt(filter[key]); n > 0 {
			where = append(where, col+" = ?")
			args = append(args, n)
		}
	}
	strFilter("request_id", "request_id")
	strFilter("strategy", "strategy")
	strFilter("session_id", "session_id")
	strFilter("public_model", "public_model")
	intFilter("channel_id", "chosen_channel_id")
	intFilter("account_id", "chosen_account_id")
	intFilter("client_key_id", "client_key_id")
	if from, ok := filter["from"].(string); ok && strings.TrimSpace(from) != "" {
		where = append(where, "created_at >= ?")
		args = append(args, strings.TrimSpace(from))
	}
	if to, ok := filter["to"].(string); ok && strings.TrimSpace(to) != "" {
		where = append(where, "created_at <= ?")
		args = append(args, strings.TrimSpace(to))
	}
	limit := dispatchAuditDefaultLimit
	if n := dispatchAnyInt(filter["limit"]); n > 0 {
		limit = n
	}
	if limit > dispatchAuditMaxLimit {
		limit = dispatchAuditMaxLimit
	}
	offset := dispatchAnyInt(filter["offset"])
	if offset < 0 {
		offset = 0
	}
	query := "SELECT id, request_id, client_key_id, public_model, strategy, candidates_json, excluded_json, " +
		"chosen_channel_id, chosen_account_id, chosen_upstream_model, capability_snapshot_id, reason, " +
		"session_id, created_at FROM dispatch_decisions"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	return query, args
}

// dispatchAnyInt 任意数值形态转 int（过滤用）。
func dispatchAnyInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		return atoiSafe(strings.TrimSpace(x))
	}
	return 0
}

// dispatchSanitizeRow 查询结果脱敏：防御性剔除任何凭据/密钥字段。
func dispatchSanitizeRow(row map[string]any) map[string]any {
	out := make(map[string]any, len(row))
	for k, v := range row {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "key_value") || strings.Contains(lk, "api_key") ||
			strings.Contains(lk, "authorization") || strings.Contains(lk, "secret") ||
			strings.Contains(lk, "password") || strings.Contains(lk, "token") {
			continue
		}
		out[k] = v
	}
	return out
}
