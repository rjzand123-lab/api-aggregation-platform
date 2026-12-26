// 管理端调度接口：策略配置读写、熔断/健康状态与手动恢复、调度审计/会话绑定/请求日志查询。
package httpsrv

import (
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/config"
)

// dispatchSettingKeys 调度配置键白名单（与 internal/config/registry.go 注册表同源）。
var dispatchSettingKeys = []string{
	"dispatch_engine", "dispatch_strategy", "dispatch_weight_source", "dispatch_audit_sample",
	"cb_fail_rate", "cb_min_requests", "cb_open_seconds", "cb_open_max_seconds", "cb_half_open_probes",
	"dispatch_circuit_enabled", "dispatch_lease_token", "dispatch_health_check_enabled",
	"dispatch_health_interval", "dispatch_health_fail_threshold",
	"random_assign_scope",
}

const adminDispatchMaxLimit = 200

// ---- 路由分发与配置读写 ----

// adminDispatch 调度相关管理端路由分发。
func (s *Server) adminDispatch(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "dispatch_settings":
		s.adminDispatchSettingsGet(w, r)
	case "dispatch_set":
		s.adminDispatchSettingsSet(w, r, sess)
	case "dispatch_circuit_status":
		s.adminDispatchCircuitStatus(w, r)
	case "dispatch_circuit_reset":
		s.adminDispatchCircuitReset(w, r, sess)
	case "dispatch_health_status":
		s.adminDispatchHealthStatus(w, r)
	case "dispatch_audit_list":
		s.adminDispatchAuditList(w, r)
	case "dispatch_session_bindings":
		s.adminDispatchSessionBindings(w, r)
	case "dispatch_logs":
		s.adminDispatchLogs(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminDispatchSettingsGet 读取调度引擎状态与全部策略配置（当前值 + 注册表默认值）。
func (s *Server) adminDispatchSettingsGet(w http.ResponseWriter, _ *http.Request) {
	vals := map[string]any{}
	defaults := map[string]any{}
	for _, k := range dispatchSettingKeys {
		def := ""
		if spec, ok := config.SpecOf(k); ok {
			def = spec.Default
		}
		defaults[k] = def
		vals[k] = s.App.SettingGet(k, def)
	}
	apiOK(w, map[string]any{
		"settings":              vals,
		"defaults":              defaults,
		"engine_mode":           s.App.DispatchEngineMode(),
		"circuit_enabled":       s.App.CircuitEnabled(),
		"cb":                    s.App.CBConfig(),
		"audit_sample":          s.App.DispatchAuditSample(),
		"health_check_enabled":  s.App.HealthCheckEnabled(),
		"health_interval":       s.App.HealthCheckInterval(),
		"health_fail_threshold": s.App.HealthFailThreshold(),
		"random_assign_scope":   randomAssignScopeOf(s.App.SettingGet(randomAssignScopeKey, "")),
	})
}

// adminDispatchSettingsSet 保存调度配置：逐项校验后写入，任一非法即整体拒绝。
func (s *Server) adminDispatchSettingsSet(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	pending := map[string]string{}
	for _, k := range dispatchSettingKeys {
		raw, ok := body[k]
		if !ok {
			continue
		}
		val, msg := normalizeDispatchSetting(k, raw)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		pending[k] = val
	}
	if len(pending) == 0 {
		apiErr(w, "没有要保存的配置项", 400)
		return
	}
	saved := make([]string, 0, len(pending))
	for _, k := range dispatchSettingKeys {
		val, ok := pending[k]
		if !ok {
			continue
		}
		if err := s.App.SettingPut(k, val); err != nil {
			serverErr(w, r, "admin_dispatch_set", "保存失败，请稍后重试", err)
			return
		}
		saved = append(saved, k+"="+val)
	}
	s.logAdminDispatchAudit(sess, r, "dispatch_set", "items="+strings.Join(saved, ","))
	apiOK(w, map[string]any{"saved": pending, "count": len(pending)})
}

// ---- 配置校验 ----

// normalizeDispatchSetting 校验并归一单个配置值；返回中文错误（空串表示通过）。
func normalizeDispatchSetting(key string, raw any) (string, string) {
	// random_assign_scope 允许 JSON 对象或 JSON 字符串，校验逻辑单独成文件。
	if key == randomAssignScopeKey {
		return normalizeRandomAssignScope(raw)
	}
	s, ok := dispatchRawString(raw)
	if !ok {
		return "", "配置 " + key + " 的值类型不支持"
	}
	s = strings.TrimSpace(s)
	switch key {
	case "dispatch_engine":
		v := strings.ToLower(s)
		if v != app.DispatchModeLegacy && v != app.DispatchModeEnabled {
			return "", "dispatch_engine 仅支持 legacy 或 enabled"
		}
		return v, ""
	case "dispatch_strategy":
		v := strings.ToLower(s)
		switch v {
		case "weighted", "round_robin", "least_concurrency", "lowest_latency", "success_rate", "cost":
			return v, ""
		}
		return "", "dispatch_strategy 仅支持 weighted|round_robin|least_concurrency|lowest_latency|success_rate|cost"
	case "dispatch_weight_source":
		v := strings.ToLower(s)
		switch v {
		case "channel_then_account", "channel", "account":
			return v, ""
		}
		return "", "dispatch_weight_source 仅支持 channel_then_account|channel|account"
	case "cb_fail_rate":
		if _, isBool := raw.(bool); isBool {
			return "", "cb_fail_rate 必须是数字"
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", "cb_fail_rate 必须是数字"
		}
		if f < 0 || f > 1 {
			return "", "cb_fail_rate 需在 0~1 之间"
		}
		return strconv.FormatFloat(f, 'f', -1, 64), ""
	}
	spec, hasSpec := config.SpecOf(key)
	if !hasSpec {
		return "", "未知配置项：" + key
	}
	switch spec.Kind {
	case "int":
		n, err := strconv.Atoi(s)
		if err != nil {
			return "", "配置 " + key + " 必须是整数"
		}
		if err := config.ValidateSpecValue(spec, strconv.Itoa(n)); err != nil {
			return "", "配置 " + key + " 超出范围 [" + app.Itoa(spec.Min) + "," + app.Itoa(spec.Max) + "]"
		}
		return strconv.Itoa(n), ""
	case "bool":
		v := strings.ToLower(s)
		if err := config.ValidateSpecValue(spec, v); err != nil {
			return "", "配置 " + key + " 必须是布尔值（0/1/true/false）"
		}
		switch v {
		case "1", "true", "on", "yes":
			return "1", ""
		default:
			return "0", ""
		}
	}
	return s, ""
}

// dispatchRawString 把 JSON 字符串/数字/布尔归一成文本。
func dispatchRawString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		if x {
			return "1", true
		}
		return "0", true
	}
	return "", false
}

// ---- 熔断与健康状态 ----

// adminDispatchCircuitStatus 熔断状态查询：带 id 查单目标状态，否则列该 scope 全部状态。
func (s *Server) adminDispatchCircuitStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	if scope != "provider" && scope != "channel" && scope != "account" {
		apiErr(w, "scope 仅支持 provider|channel|account", 400)
		return
	}
	if id := app.AtoiSafe(q.Get("id")); id > 0 {
		apiOK(w, map[string]any{"scope": scope, "target_id": id, "state": s.App.CircuitStateOf(scope, id)})
		return
	}
	list := s.App.CircuitStatusList(scope)
	if list == nil {
		list = []map[string]any{}
	}
	apiOK(w, map[string]any{"scope": scope, "items": list, "total": len(list)})
}

// adminDispatchCircuitReset 手动恢复熔断（强制 closed 并写 manual_override）。
func (s *Server) adminDispatchCircuitReset(w http.ResponseWriter, r *http.Request, sess *session) {
	body, _ := decodeJSONBody(r)
	scope := strings.ToLower(strings.TrimSpace(strOf(body, "scope")))
	id := appInt(body, "id")
	q := r.URL.Query()
	if scope == "" {
		scope = strings.ToLower(strings.TrimSpace(q.Get("scope")))
	}
	if id <= 0 {
		id = app.AtoiSafe(q.Get("id"))
	}
	if msg := s.App.CircuitManualReset(scope, id); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	s.logAdminDispatchAudit(sess, r, "dispatch_circuit_reset", "scope="+scope+" target_id="+app.Itoa(id))
	apiOK(w, map[string]any{"scope": scope, "target_id": id, "state": s.App.CircuitStateOf(scope, id)})
}

// adminDispatchHealthStatus 主动健康检查状态（只读：不触发探测，避免请求阻塞）。
func (s *Server) adminDispatchHealthStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	id := app.AtoiSafe(q.Get("id"))
	if scope != "channel" && scope != "account" {
		apiErr(w, "scope 仅支持 channel 或 account", 400)
		return
	}
	if id <= 0 {
		apiErr(w, "请指定目标 id", 400)
		return
	}
	st := s.App.HealthCheckStatus(scope, id)
	if st == nil {
		apiErr(w, "参数非法", 400)
		return
	}
	st["enabled"] = s.App.HealthCheckEnabled()
	st["interval"] = s.App.HealthCheckInterval()
	st["fail_threshold"] = s.App.HealthFailThreshold()
	apiOK(w, st)
}

// ---- 调度审计、会话绑定与请求日志 ----

// adminDispatchAuditList 调度决策查询（过滤字段与 app.ListDispatchDecisions 白名单一致）。
func (s *Server) adminDispatchAuditList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := map[string]any{}
	for _, k := range []string{"request_id", "strategy", "session_id", "public_model",
		"channel_id", "account_id", "client_key_id"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			filter[k] = v
		}
	}
	if v, ok := logTimeLiteral(q.Get("from")); ok {
		filter["from"] = v
	}
	if v, ok := logTimeLiteral(q.Get("to")); ok {
		filter["to"] = v
	}
	if n := app.AtoiSafe(q.Get("limit")); n > 0 {
		if n > adminDispatchMaxLimit {
			n = adminDispatchMaxLimit
		}
		filter["limit"] = n
	}
	list := s.App.ListDispatchDecisions(filter)
	apiOK(w, map[string]any{"items": sanitizeAdminDispatchRows(list), "total": len(list)})
}

// adminDispatchSessionBindings 会话绑定查询：session_id 给定时返回该会话完整历史，否则按条件列表。
func (s *Server) adminDispatchSessionBindings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if sid := strings.TrimSpace(q.Get("session_id")); sid != "" {
		list := s.App.SessionBindingHistory(sid)
		apiOK(w, map[string]any{"mode": "history", "session_id": sid,
			"items": sanitizeAdminDispatchRows(list), "total": len(list)})
		return
	}
	filter := map[string]any{}
	if v := app.AtoiSafe(q.Get("client_key_id")); v > 0 {
		filter["client_key_id"] = v
	}
	if v := app.AtoiSafe(q.Get("channel_id")); v > 0 {
		filter["channel_id"] = v
	}
	if v := strings.TrimSpace(q.Get("is_active")); v == "0" || v == "1" {
		filter["is_active"] = v
	}
	if n := app.AtoiSafe(q.Get("limit")); n > 0 {
		if n > adminDispatchMaxLimit {
			n = adminDispatchMaxLimit
		}
		filter["limit"] = n
	}
	list := s.App.ListSessionBindings(filter)
	apiOK(w, map[string]any{"mode": "list", "items": sanitizeAdminDispatchRows(list), "total": len(list)})
}

// adminDispatchLogs 按 session_id / dispatch_decision_id 查询请求日志（白名单列，DB 不可用回空）。
func (s *Server) adminDispatchLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sid := strings.TrimSpace(q.Get("session_id"))
	did := app.AtoiSafe(q.Get("dispatch_decision_id"))
	if sid == "" && did <= 0 {
		apiErr(w, "请提供 session_id 或 dispatch_decision_id", 400)
		return
	}
	if len(sid) > 191 {
		apiErr(w, "session_id 过长", 400)
		return
	}
	if s.App == nil || s.App.DB == nil {
		apiOK(w, map[string]any{"items": []map[string]any{}, "total": 0})
		return
	}
	limit := app.AtoiSafe(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	if limit > adminDispatchMaxLimit {
		limit = adminDispatchMaxLimit
	}
	where := []string{"1=1"}
	args := []any{}
	if sid != "" {
		where = append(where, "session_id = ?")
		args = append(args, sid)
	}
	if did > 0 {
		where = append(where, "dispatch_decision_id = ?")
		args = append(args, did)
	}
	rows, err := s.App.DB.Query(
		"SELECT id, client_key_id, source_id, model, status, status_code, response_ms, ttft_ms, "+
			"prompt_tokens, completion_tokens, cost, upstream_model, attempt_count, "+
			"dispatch_decision_id, session_id, dispatch_strategy, requested_at, created_at "+
			"FROM request_logs WHERE "+strings.Join(where, " AND ")+
			" ORDER BY id DESC LIMIT "+app.Itoa(limit), args...)
	if err != nil {
		apiOK(w, map[string]any{"items": []map[string]any{}, "total": 0})
		return
	}
	items := sanitizeAdminDispatchRows(rows)
	apiOK(w, map[string]any{"items": items, "total": len(items)})
}

// ---- 脱敏与审计日志 ----

// sanitizeAdminDispatchRows 输出前统一脱敏：剔除任何凭据/密钥字段，保留 token 计数列。
func sanitizeAdminDispatchRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		m := make(map[string]any, len(row))
		for k, v := range row {
			if isSensitiveAdminField(k) {
				continue
			}
			m[k] = v
		}
		out = append(out, m)
	}
	return out
}

// isSensitiveAdminField 判断字段名是否属于凭据/密钥（精确后缀，避免误伤 prompt_tokens）。
func isSensitiveAdminField(key string) bool {
	lk := strings.ToLower(strings.TrimSpace(key))
	if lk == "" {
		return false
	}
	for _, bad := range []string{"api_key", "key_value", "authorization", "secret", "password", "credential"} {
		if strings.Contains(lk, bad) {
			return true
		}
	}
	return lk == "token" || strings.HasSuffix(lk, "_token")
}

// logAdminDispatchAudit 管理端调度写操作审计日志（沿用 admin_audit 日志口径）。
func (s *Server) logAdminDispatchAudit(sess *session, r *http.Request, action, detail string) {
	adminID := 0
	username := ""
	if sess != nil {
		adminID = sess.UID
		username = sess.Name
	}
	log.Printf("admin_audit action=%s admin_id=%d username=%s ip=%s %s",
		action, adminID, username, clientIP(r), detail)
}
