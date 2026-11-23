// 管理端：API 源管理、模型目录管理、源连通性测试。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"aiapigo/internal/app"
)

// adminSources 源列表 / 保存 / 删除 / 启停 / 克隆
func (s *Server) adminSources(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "sources":
		rows, err := s.App.DB.Query(
			`SELECT s.id, s.user_id, s.name, s.base_url, s.protocol, s.tier, s.status,
			        s.priority, s.models, s.vision_models, s.model_map, s.model_aliases, s.extra_headers,
			        s.use_proxy, s.rate_limit_codes, s.thinking_mode, s.context_budget_chars,
			        s.quota_exhausted_codes, s.quota_reset_keywords, s.quota_reset_hour,
			        s.quota_exhausted_until, s.session_affinity, s.key_exclusive,
			        s.request_count, s.success_count, s.fail_count, s.cooldown_until,
			        s.cooldown_reason, s.last_used, s.created_at, u.username owner_name
			 FROM api_sources s LEFT JOIN users u ON u.id = s.user_id
			 ORDER BY s.priority ASC, s.id ASC`)
		if err != nil {
			apiErr(w, "查询失败", 500)
			return
		}
		list := make([]map[string]any, 0, len(rows))
		// 反代账号状态（积分缓存）只查一次，按 [source_id][account_key] 取
		states := s.App.RelayStateAll()
		for _, row := range rows {
			sid := appInt(row, "id")
			// 密钥数量（不返回密钥明文）
			keyCount := 0
			if kr, err := s.App.DB.QueryRow(
				"SELECT COUNT(*) c FROM source_keys WHERE source_id = ?", sid); err == nil {
				keyCount = intOfAny(kr, "c")
			}
			protocol := strOf(row, "protocol")
			isRelay := app.RelayProtocols()[protocol]
			relayName := ""
			if isRelay {
				for _, m := range relayProtocols {
					if m.ID == protocol {
						relayName = m.Name
						break
					}
				}
				if relayName == "" {
					relayName = protocol
				}
			}
			list = append(list, map[string]any{
				"id":                   sid,
				"user_id":              nullableIntValue(row, "user_id"),
				"owner_name":           strOf(row, "owner_name"),
				"name":                 strOf(row, "name"),
				"base_url":             strOf(row, "base_url"),
				"protocol":             strOf(row, "protocol"),
				"tier":                 appInt(row, "tier"),
				"status":               appInt(row, "status"),
				"priority":             appInt(row, "priority"),
				"models":               strOf(row, "models"),
				"vision_models":        strOf(row, "vision_models"),
				"model_map":            strOf(row, "model_map"),
				"model_aliases":        strOf(row, "model_aliases"),
				"extra_headers":        strOf(row, "extra_headers"),
				"use_proxy":            appInt(row, "use_proxy"),
				"rate_limit_codes":     strOf(row, "rate_limit_codes"),
				"thinking_mode":        appInt(row, "thinking_mode"),
				"context_budget_chars": appInt(row, "context_budget_chars"),
				"quota_exhausted_codes": strOf(row, "quota_exhausted_codes"),
				"quota_reset_keywords":  strOf(row, "quota_reset_keywords"),
				"quota_reset_hour":      appInt(row, "quota_reset_hour"),
				"quota_exhausted_until": nullableStrValue(row, "quota_exhausted_until"),
				// 会话粘性 / 密钥独占（第14条）：三态 -1跟随全局 / 0关 / 1开
				"session_affinity": appInt(row, "session_affinity"),
				"key_exclusive":    appInt(row, "key_exclusive"),
				"request_count":        appInt(row, "request_count"),
				"success_count":        appInt(row, "success_count"),
				"fail_count":           appInt(row, "fail_count"),
				"cooldown_until":       nullableStrValue(row, "cooldown_until"),
				"cooldown_reason":      strOf(row, "cooldown_reason"),
				"last_used":            nullableStrValue(row, "last_used"),
				"created_at":           strOf(row, "created_at"),
				"key_count":            keyCount,
				// 凭据明细：编辑弹窗要靠它回填「账号凭据」区。
				// 缺这一项时弹窗只剩一行空白输入框，管理员会以为密钥丢了。
				"keys": s.sourceKeys(sid, protocol, isRelay, states),
				// 模型标签：倍率/思考档位/能力，编辑时回填勾选与徽标
				"model_meta": s.sourceModelMeta(sid),
				// 反代判定由后端单一来源给出（app.RelayProtocols），前端不再镜像协议表
				"is_relay":   isRelay,
				"relay_name": relayName,
			})
		}
		apiOK(w, map[string]any{"sources": list})

	case "source_save":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		keysIn, _ := body["keys"].([]any)
		keys := make([]app.SourceKeyInput, 0, len(keysIn))
		for _, k := range keysIn {
			km, ok := k.(map[string]any)
			if !ok {
				continue
			}
			keys = append(keys, app.SourceKeyInput{
				ID:      appInt(km, "id"),
				Note:    strOf(km, "note"),
				Value:   strOf(km, "key_value"),
				Enabled: boolToIntVal(km["enabled"]),
			})
		}
		var userID int
		if uid := appInt(body, "user_id"); uid > 0 {
			userID = uid
		}
		res := s.App.SaveUserSource(app.SaveSourceInput{
			ID:           appInt(body, "id"),
			UserID:       userID,
			Name:         strOf(body, "name"),
			BaseURL:      strOf(body, "base_url"),
			Protocol:     strOf(body, "protocol"),
			BalanceURL:   strOf(body, "balance_url"),
			Priority:     defaultInt(appInt(body, "priority"), 100),
			Status:       boolToIntVal(body["status"]),
			UseProxy:     boolToIntVal(body["use_proxy"]),
			Models:       toStringList(body["models"]),
			VisionModels: toStringList(body["vision_models"]),
			ModelMap:     toStringMap(body["model_map"]),
			ModelAliases: toStringMap(body["model_aliases"]),
			ExtraHeaders: toStringMap(body["extra_headers"]),
			RateLimit:    strOf(body, "rate_limit_codes"),
			Keys:         keys,
			// 防风控三态（-1 跟随全局 / 0 关 / 1 开）。
			// 字段缺省时必须回 -1（跟随全局）而不是 0（强制关闭）：
			// 普通源表单没有这两个控件，若按 0 写入，保存一次普通源就会
			// 把它的行为从「跟随全局」改成「强制关」，与全局开关对不上。
			SessionAffinity: triState(body, "session_affinity"),
			KeyExclusive:    triState(body, "key_exclusive"),
		})
		if res.Err != "" {
			apiErr(w, res.Err, 400)
			return
		}
		// 管理端可设置 tier、thinking_mode 等高级字段
		if res.ID > 0 {
			if v, ok := body["tier"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET tier = ? WHERE id = ?", intOfAny(map[string]any{"v": v}, "v"), res.ID)
			}
			if v, ok := body["thinking_mode"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET thinking_mode = ? WHERE id = ?", intOfAny(map[string]any{"v": v}, "v"), res.ID)
			}
			if v, ok := body["context_budget_chars"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET context_budget_chars = ? WHERE id = ?", intOfAny(map[string]any{"v": v}, "v"), res.ID)
			}
			// 额度耗尽识别与刷新时刻（第2条）：
			// 空串表示「用内置默认」，必须原样写入空串而不是跳过——
			// 跳过会让管理员「清空该字段」这个动作永远不生效（旧值残留）。
			if v, ok := body["quota_exhausted_codes"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET quota_exhausted_codes = ? WHERE id = ?", strOf(map[string]any{"v": v}, "v"), res.ID)
			}
			if v, ok := body["quota_reset_keywords"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET quota_reset_keywords = ? WHERE id = ?", strOf(map[string]any{"v": v}, "v"), res.ID)
			}
			if v, ok := body["session_affinity"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET session_affinity = ? WHERE id = ?",
					clampTriState(intOfAny(map[string]any{"v": v}, "v")), res.ID)
			}
			if v, ok := body["key_exclusive"]; ok {
				s.App.DB.Exec("UPDATE api_sources SET key_exclusive = ? WHERE id = ?",
					clampTriState(intOfAny(map[string]any{"v": v}, "v")), res.ID)
			}
			if v, ok := body["quota_reset_hour"]; ok {
				h := intOfAny(map[string]any{"v": v}, "v")
				if h < 0 || h > 23 {
					h = 0
				}
				s.App.DB.Exec("UPDATE api_sources SET quota_reset_hour = ? WHERE id = ?", h, res.ID)
			}
			s.App.CacheClear("sources")
		}
		// 新源/改过的源：异步探测其字段能力（思考形态等），不阻塞保存响应。
		//
		// 为什么必须自动做：通用字段适配依赖「该源认哪种形态」，
		// 内置基线只覆盖常见情形；新源若没探测就全靠猜，猜错的表现是
		// 「客户端要关思考 → 上游 400」或更糟的「静默按默认思考」。
		// 模型级能力字段（上下文窗口 / 最大输出 / 工具支持 / 上下文模式 /
		// 倍率 / 思考档位 / 速测分…）：2026-11-24 修复。
		//
		// 此前这里**完全没写 model_meta**：管理员在弹窗里填的上下文窗口等
		// 存完就丢，再打开弹窗全部回退成空。实测库里 82 条记录的能力字段
		// 几乎全是 NULL，正是因为这条链路从来没接过。
		//
		// 必须放在 res.ID 确定之后（新建时 ID 才存在）。
		if res.ID > 0 {
			if mm, ok := body["model_meta"].(map[string]any); ok && len(mm) > 0 {
				s.App.ModelMetaSaveMap(res.ID, mm)
			}
		}
		// 探测有成本（数条真实请求），所以放 goroutine 里做。
		if res.ID > 0 {
			s.App.ScheduleProbeNewSource(res.ID)
		}
		// warnings：别名与真名撞车这类「保存成功但不会生效」的提醒，
		// 前端展示为提示而非错误（不阻断保存）。
		out := map[string]any{"id": res.ID}
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		apiOK(w, out)

	case "source_toggle":
		body, _ := decodeJSONBody(r)
		sid := appInt(body, "id")
		status := boolToIntVal(body["status"])
		affected, _, err := s.App.DB.Exec("UPDATE api_sources SET status = ? WHERE id = ?", status, sid)
		if err != nil || affected == 0 {
			apiErr(w, "源不存在", 400)
			return
		}
		// 启停必须立即生效：清 sources + source_keys + auth 缓存
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"status": status})

	case "source_delete":
		body, _ := decodeJSONBody(r)
		sid := appInt(body, "id")
		s.App.DB.Exec("DELETE FROM source_keys WHERE source_id = ?", sid)
		affected, _, err := s.App.DB.Exec("DELETE FROM api_sources WHERE id = ?", sid)
		if err != nil || affected == 0 {
			apiErr(w, "源不存在", 400)
			return
		}
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{})

	case "source_clone":
		// 克隆：同平台多 Key 主备的刚需。副本默认停用，避免与主源抢流量。
		body, _ := decodeJSONBody(r)
		sid := appInt(body, "id")
		row, err := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
		if err != nil || row == nil {
			apiErr(w, "源不存在", 400)
			return
		}
		_, lastID, err := s.App.DB.Exec(
			`INSERT INTO api_sources
				(user_id, name, base_url, protocol, api_key, balance_url, tier, models, vision_models,
				 model_map, model_aliases, extra_headers, use_proxy, rate_limit_codes, context_budget_chars,
				 thinking_mode, priority, status)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0)`,
			nullableIntAny(row["user_id"]),
			strOf(row, "name")+" 副本",
			strOf(row, "base_url"), strOf(row, "protocol"), strOf(row, "api_key"),
			strOf(row, "balance_url"), appInt(row, "tier"), strOf(row, "models"),
			strOf(row, "vision_models"), strOf(row, "model_map"), strOf(row, "model_aliases"),
			strOf(row, "extra_headers"),
			appInt(row, "use_proxy"), strOf(row, "rate_limit_codes"),
			appInt(row, "context_budget_chars"), appInt(row, "thinking_mode"),
			appInt(row, "priority"))
		if err != nil {
			apiErr(w, "克隆失败", 500)
			return
		}
		// 密钥一并复制（加密值原样搬运，无需解密）
		s.App.DB.Exec(
			`INSERT INTO source_keys (source_id, note, key_value, enabled)
			 SELECT ?, note, key_value, enabled FROM source_keys WHERE source_id = ?`, lastID, sid)
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"id": int(lastID)})
	}
}

// adminModels 模型目录（model_catalog）管理
func (s *Server) adminModels(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "models":
		// 契约对齐 PHP api/admin-routes/models.php：返回 items/total/page/size/summary。
		// 前端 admin-models.js 读 data.items 渲染表格、data.total/size 算页数、
		// data.summary 显示统计；早期返回 catalog/sources 且忽略分页参数，
		// 导致模型页分页与搜索失效、一次吐出全部 255 条。
		page := maxI(1, app.AtoiSafe(r.URL.Query().Get("page")))
		size := app.AtoiSafe(r.URL.Query().Get("size"))
		if size < 1 {
			size = 50
		}
		if size > 200 {
			size = 200
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		statusFilter := strings.TrimSpace(r.URL.Query().Get("status")) // all/1/0
		hint := strings.TrimSpace(r.URL.Query().Get("hint"))           // all/no_channel/no_price/unused
		if hint == "never_used" {
			hint = "unused"
		}

		rows, _ := s.App.DB.Query(
			`SELECT model_name, upstream_name, vendor, tags, status, is_free,
			        coding_ref, coding_manual, capabilities, context_len
			 FROM model_catalog ORDER BY model_name ASC`)

		// 渠道统计：每个模型被哪些启用/停用的源收录
		channels := map[string][]map[string]any{}
		chEnabled := map[string]int{}
		// 排序对齐 PHP model-catalog-stats.php:100（priority ASC, id ASC）：
		// 早期这里是 status DESC 优先，模型管理页的「渠道」列会按启用状态两段排，
		// 与源列表、与 PHP 原版都不一致，看起来像乱序。
		if srcRows, err := s.App.DB.Query(
			`SELECT id, name, tier, models, status FROM api_sources ORDER BY priority ASC, id ASC`); err == nil {
			for _, sr := range srcRows {
				var ms []string
				if json.Unmarshal([]byte(strOf(sr, "models")), &ms) != nil {
					continue
				}
				st := appInt(sr, "status")
				for _, m := range ms {
					if m == "*" || m == "" {
						continue
					}
					channels[m] = append(channels[m], map[string]any{
						"id": appInt(sr, "id"), "name": strOf(sr, "name"),
						"tier": appInt(sr, "tier"), "status": st,
					})
					if st == 1 {
						chEnabled[m]++
					}
				}
			}
		}

		// 价格：全站精确模型价（source_id IS NULL）
		prices := map[string]any{}
		if prRows, err := s.App.DB.Query(
			`SELECT model, input_price, output_price, cached_price
			 FROM price_rules WHERE source_id IS NULL`); err == nil {
			for _, pr := range prRows {
				prices[strOf(pr, "model")] = map[string]any{
					"input_price":  floatOfAny(pr["input_price"]),
					"output_price": floatOfAny(pr["output_price"]),
					"cached_price": floatOfAny(pr["cached_price"]),
				}
			}
		}
		// 源级专属价数量
		srcPriceCnt := map[string]int{}
		if spRows, err := s.App.DB.Query(
			`SELECT model, COUNT(*) c FROM price_rules WHERE source_id IS NOT NULL GROUP BY model`); err == nil {
			for _, sp := range spRows {
				srcPriceCnt[strOf(sp, "model")] = intOfAny(sp, "c")
			}
		}

		all := make([]map[string]any, 0, len(rows))
		summary := map[string]any{
			"total": 0, "visible": 0, "hidden": 0, "no_channel": 0, "no_price": 0,
		}
		sumTotal, sumVisible, sumHidden, sumNoCh, sumNoPrice := 0, 0, 0, 0, 0
		ql := strings.ToLower(q)
		for _, row := range rows {
			name := strOf(row, "model_name")
			ch := channels[name]
			if ch == nil {
				ch = []map[string]any{}
			}
			chCnt := len(ch)
			price, hasPrice := prices[name]
			spc := srcPriceCnt[name]

			sumTotal++
			if appInt(row, "status") == 1 {
				sumVisible++
			} else {
				sumHidden++
			}
			if chCnt == 0 {
				sumNoCh++
			}
			if !hasPrice && spc == 0 {
				sumNoPrice++
			}

			// 过滤（模型名按字面子串，等价 LIKE '%q%' 但 % _ 不当通配符）
			if ql != "" && !strings.Contains(strings.ToLower(name), ql) {
				continue
			}
			if statusFilter == "1" || statusFilter == "0" {
				if itoa(appInt(row, "status")) != statusFilter {
					continue
				}
			}
			if hint == "no_channel" && chCnt != 0 {
				continue
			}
			if hint == "no_price" && (hasPrice || spc > 0) {
				continue
			}

			all = append(all, map[string]any{
				"model_name":            name,
				"vendor":                strOf(row, "vendor"),
				"upstream_name":         strOf(row, "upstream_name"),
				"status":                appInt(row, "status"),
				"is_free":               appInt(row, "is_free"),
				"coding_ref":            appInt(row, "coding_ref"),
				"tags":                  strOf(row, "tags"),
				"channel_count":         chCnt,
				"enabled_channel_count": chEnabled[name],
				"channels":              ch,
				"price":                 price,
				"source_price_count":    spc,
				"req30":                 0,
			})
		}
		summary["total"] = sumTotal
		summary["visible"] = sumVisible
		summary["hidden"] = sumHidden
		summary["no_channel"] = sumNoCh
		summary["no_price"] = sumNoPrice

		// 排序：可见优先 → 渠道多优先 → 模型名升序（与 PHP usort 一致）
		sort.SliceStable(all, func(i, j int) bool {
			ai, aj := all[i], all[j]
			if ai["status"] != aj["status"] {
				return ai["status"].(int) > aj["status"].(int)
			}
			if ai["channel_count"] != aj["channel_count"] {
				return ai["channel_count"].(int) > aj["channel_count"].(int)
			}
			return ai["model_name"].(string) < aj["model_name"].(string)
		})

		total := len(all)
		pages := (total + size - 1) / size
		if pages < 1 {
			pages = 1
		}
		if page > pages {
			page = pages
		}
		start := (page - 1) * size
		end := start + size
		if start > total {
			start = total
		}
		if end > total {
			end = total
		}
		pageItems := all[start:end]

		apiOK(w, map[string]any{
			"items":   pageItems,
			"total":   total,
			"page":    page,
			"size":    size,
			"pages":   pages,
			"summary": summary,
		})

	case "model_toggle":
		body, _ := decodeJSONBody(r)
		name := strings.TrimSpace(strOf(body, "model_name"))
		status := boolToIntVal(body["status"])
		if name == "" {
			apiErr(w, "模型名不能为空", 400)
			return
		}
		affected, _, err := s.App.DB.Exec(
			"UPDATE model_catalog SET status = ? WHERE model_name = ?", status, name)
		if err != nil {
			apiErr(w, "更新失败", 500)
			return
		}
		if affected == 0 {
			// 目录里没有该模型时补一行（首次显隐操作）
			s.App.DB.Exec(
				"INSERT INTO model_catalog (model_name, status) VALUES (?,?)", name, status)
		}
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"status": status})

	case "model_save":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		name := strings.TrimSpace(strOf(body, "model_name"))
		if name == "" {
			apiErr(w, "模型名不能为空", 400)
			return
		}
		isFree := boolToIntVal(body["is_free"])
		codingRef := appInt(body, "coding_ref")
		if codingRef < 0 {
			codingRef = 0
		}
		if codingRef > 100 {
			codingRef = 100
		}
		manual := boolToIntVal(body["coding_manual"])
		// capabilities JSON：vision/coding
		caps := map[string]any{}
		if v, ok := body["capabilities"]; ok {
			if m, ok := v.(map[string]any); ok {
				caps = m
			} else if s2, ok := v.(string); ok && s2 != "" {
				json.Unmarshal([]byte(s2), &caps)
			}
		}
		capsJSON, _ := json.Marshal(caps)
		affected, _, err := s.App.DB.Exec(
			`UPDATE model_catalog SET is_free=?, coding_ref=?, coding_manual=?, capabilities=?
			 WHERE model_name=?`,
			isFree, codingRef, manual, string(capsJSON), name)
		if err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		if affected == 0 {
			s.App.DB.Exec(
				`INSERT INTO model_catalog (model_name, is_free, coding_ref, coding_manual, capabilities, status)
				 VALUES (?,?,?,?,?,1)`, name, isFree, codingRef, manual, string(capsJSON))
		}
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{})
	}
}

// adminSourceTest 源连通性测试 / 获取模型列表 / 查余额 / 测速
func (s *Server) adminSourceTest(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	if sid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	src, err := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
	if err != nil || src == nil {
		apiErr(w, "源不存在", 400)
		return
	}

	switch route {
	case "source_test":
		res := s.App.ProbeSource(src)
		if !res.OK {
			apiErr(w, "测试失败："+res.Message, 400)
			return
		}
		apiOK(w, map[string]any{
			"status":  "ok",
			"message": res.Message,
			"model":   res.Model,
			"ms":      res.MS,
		})

	case "balance":
		res := s.App.ProbeBalance(src)
		if !res.OK {
			apiErr(w, "查询失败："+res.Message, 400)
			return
		}
		apiOK(w, map[string]any{
			"status":  "ok",
			"message": res.Message,
			"balance": res.Balance,
		})

	case "source_fetch_models":
		// 反代源在这里按协议分派到各自的目录接口（见 app/probe_relay.go），
		// 普通源仍走标准 /models
		res := s.App.ProbeModels(src)
		if !res.OK {
			apiErr(w, "获取失败："+res.Message, 400)
			return
		}
		// items 是结构化目录（含倍率/显示名/能力），前端优先用它渲染；
		// models 保留纯 ID 数组以兼容只认字符串的旧调用方。
		apiOK(w, map[string]any{
			"models": res.Models,
			"items":  res.Items,
			"caps":   res.Caps,
			"url":    res.URL,
		})

	case "source_probe_thinking":
		// 探测该源/模型的思考能力（认哪种字段形态、能否关闭、支持哪些档位）
		//
		// 为什么要这个接口：语义翻译必须知道上游认什么（见 app/thinking_intent.go）。
		// 探测有成本（若干条最小请求），所以只在管理员显式点击时跑，
		// 结果缓存 24h，请求路径上只读缓存。
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "请指定模型", 400)
			return
		}
		cap, note := s.App.ProbeThinkCapability(src, model)
		apiOK(w, map[string]any{
			"form":        string(cap.Form),
			"can_disable": cap.CanDisable,
			"efforts":     cap.Efforts,
			"default_on":  cap.DefaultOn,
			"known":       cap.Known(),
			"note":        note,
		})

	case "source_speed_test":
		// 单模型测速：写 model_meta.speed_ms
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "请指定模型", 400)
			return
		}
		res := s.App.ProbeSpeed(src, model)
		if !res.OK {
			apiErr(w, "测速失败："+res.Message, 400)
			return
		}
		s.App.DB.Exec(
			`INSERT INTO model_meta (source_id, model_id, speed_ms, speed_at)
			 VALUES (?,?,?,NOW())
			 ON DUPLICATE KEY UPDATE speed_ms = VALUES(speed_ms), speed_at = VALUES(speed_at)`,
			sid, model, res.MS)
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"model": model, "ms": res.MS})
	}
}

// ---------------------------------------------------------------- 工具

func nullableStrValue(m map[string]any, k string) any {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	return strOf(m, k)
}

func nullableIntAny(v any) any {
	if v == nil {
		return nil
	}
	n := intOfAny(map[string]any{"v": v}, "v")
	if n <= 0 {
		return nil
	}
	return n
}

func defaultInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// clampTriState 把三态值夹到 -1/0/1（跟随全局/关/开）
//
// 前端下拉只给这三个值，但接口是公开的：非法值直接落库会让开关语义
// 变成「既不是开也不是关」，之后按 -1 处理反而又跟随了全局——
// 结果比报错更难排查。这里统一收敛。
func clampTriState(v int) int {
	switch v {
	case -1, 0, 1:
		return v
	}
	return -1
}

// triState 解析三态开关（-1 跟随全局 / 0 关 / 1 开）。
//
// 字段缺省（普通源表单没有该控件、旧客户端不传）时回 -1 而不是 0：
// 0 的语义是「强制关闭」，若拿缺省当 0，保存一次普通源就会把它从
// 「跟随全局」悄悄改成「强制关」，与全局开关永远对不上。
// 非 -1/0/1 的脏值同样回落到 -1（跟随全局），不猜测调用方意图。
func triState(body map[string]any, key string) int {
	if body == nil {
		return app.FeatureFollowGlobal
	}
	v, ok := body[key]
	if !ok || v == nil {
		return app.FeatureFollowGlobal
	}
	switch intOfAny(map[string]any{"v": v}, "v") {
	case app.FeatureOff:
		return app.FeatureOff
	case app.FeatureOn:
		return app.FeatureOn
	default:
		return app.FeatureFollowGlobal
	}
}
