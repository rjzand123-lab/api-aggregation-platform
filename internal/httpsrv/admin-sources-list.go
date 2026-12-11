// 管理端 API 源列表与单条操作：列表、启停、删除、克隆。
//
// 从 adminsources.go 拆出（原文件 701 行、原 adminSources 函数 268 行，均超硬上限）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminSourcesList 源列表（管理端全量，含反代状态与密钥数）
func (s *Server) adminSourcesList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT s.id, s.user_id, s.name, s.base_url, s.protocol, s.tier, s.status,
		        s.priority, s.models, s.vision_models, s.model_map, s.model_aliases, s.extra_headers,
		        s.use_proxy, s.rate_limit_codes, s.thinking_mode, s.context_budget_chars,
		        s.quota_exhausted_codes, s.quota_reset_keywords, s.quota_reset_hour,
		        s.quota_exhausted_until, s.session_affinity, s.key_exclusive,
		        s.credits_pkg_show, s.credits_pkg_hide_used,
		        s.request_count, s.success_count, s.fail_count, s.cooldown_until,
		        s.cooldown_reason, s.last_used, s.created_at, u.username owner_name,
		        s.token_chars_ratio, s.context_mode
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
		item := map[string]any{
			"id":                   sid,
			"user_id":              app.IntPtrOf(row, "user_id"),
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
			// 上下文预算的两个「量尺」参数（2026-12-09）：
			//   token_chars_ratio 字符/token 换算系数（NULL=按字符构成估算）
			//   context_mode      0透明 / 1平衡 / 2保护（NULL=跟随全局）
			// 这两个值此前前端完全看不到，配错了也无人察觉——源 66 曾长期
			// 用 1.35 而实测 3.00，等于把 token 数放大 2.2 倍，10 万字符就被
			// 判定超预算并裁掉上百条历史。现在随列表下发，前端按「实测 vs 配置」
			// 给出偏差提示。
			"token_chars_ratio":     nullableFloatValue(row, "token_chars_ratio"),
			"context_mode":          app.IntPtrOf(row, "context_mode"),
			"ratio_measured":        s.App.MeasuredCharsPerToken(sid),
			"quota_exhausted_codes": strOf(row, "quota_exhausted_codes"),
			"quota_reset_keywords":  strOf(row, "quota_reset_keywords"),
			"quota_reset_hour":      appInt(row, "quota_reset_hour"),
			"quota_exhausted_until": nullableStrValue(row, "quota_exhausted_until"),
			// 会话粘性 / 密钥独占（第14条）：三态 -1跟随全局 / 0关 / 1开
			"session_affinity": appInt(row, "session_affinity"),
			"key_exclusive":    appInt(row, "key_exclusive"),
			// 额度包显示开关（2026-11-26）：渠道级查看偏好，弹窗账号行据此过滤
			"credits_pkg_show":      appInt(row, "credits_pkg_show"),
			"credits_pkg_hide_used": appInt(row, "credits_pkg_hide_used"),
			"request_count":         appInt(row, "request_count"),
			"success_count":         appInt(row, "success_count"),
			"fail_count":            appInt(row, "fail_count"),
			"cooldown_until":        nullableStrValue(row, "cooldown_until"),
			"cooldown_reason":       strOf(row, "cooldown_reason"),
			"last_used":             nullableStrValue(row, "last_used"),
			"created_at":            strOf(row, "created_at"),
			"key_count":             keyCount,
			// 凭据明细：编辑弹窗要靠它回填「账号凭据」区。
			// 缺这一项时弹窗只剩一行空白输入框，管理员会以为密钥丢了。
			"keys": s.sourceKeys(sid, protocol, isRelay, row, states),
			// 模型标签：倍率/思考档位/能力，编辑时回填勾选与徽标
			"model_meta": s.sourceModelMeta(sid),
			// 反代判定由后端单一来源给出（app.RelayProtocols），前端不再镜像协议表
			"is_relay":   isRelay,
			"relay_name": relayName,
		}
		// 反代源额外带上「账号 / 积分 / 签到 / 模型行」投影（2026-12-07 渠道合并）。
		//
		// 反代渠道页已并入本页，明细行（展开后）沿用原来的账号块渲染，
		// 因此这里必须提供与 relay_sources 同形状的字段。普通源不带这些键，
		// 前端按 is_relay 分支，不会读到 undefined。
		//
		// 复用 relaySourceItem 而不是在 SQL 里再拼一遍：那段投影含凭据解密与
		// 按账号聚合，是唯一的实现点（改口径只改一处）。
		if isRelay {
			// **凭据明文必须保住**（2026-12-08 修复「编辑反代源保存时提示
			// 至少填写一个账号凭据」）。
			//
			// 根因：relaySourceItem 也返回一个 "keys"，但那是给**列表渲染**
			// 用的投影（id/note/account/enabled/credits/checkin），按安全约定
			// 刻意**不含 key_value**。下面这个 for 循环把它整份盖到
			// item["keys"] 上，于是上面 sourceKeys 刚填好的明文被抹掉：
			//
			//   弹窗 → src.keys[].key_value 全是 undefined → 每行输入框空白
			//   → 提交时 keys.length === 0 → 「至少填写一个账号凭据」
			//
			// 而管理员什么都没改，只是点开再保存。保存链路本身没问题，
			// 坏的是「回填数据在合并投影时丢了字段」。
			//
			// 修法：合并前先把完整凭据取出来，合并后原样放回。不改成
			// 「让 relaySourceItem 也返回明文」——那份投影还被 relay_sources
			// 用，而它的注释明确承诺不含完整凭据，不该为一个调用点破例。
			fullKeys := item["keys"]
			// **models 也必须保住「JSON 字符串」形态**（2026-12-09 修复「给模型
			// 勾选后点保存，重新打开模型列表还是空的」）。
			//
			// 根因：relaySourceItem 也返回一个 "models"，但那是**已解析的数组**
			// （[]string）。下面这个 for 循环把它整份盖到 item["models"] 上，
			// 于是本路由原本的 strOf 字符串被替换成数组。而前端（编辑弹窗
			// source-modal-relayentry-models.js、行渲染 admin-sources-row.js）
			// 读到的 models 都是**JSON 字符串**，会做 JSON.parse：
			//
			//   JSON.parse(["DeepSeek-V4-Flash"]) → 先把数组转成 "DeepSeek-V4-Flash"
			//   → 不是合法 JSON → 抛错 → 被 try/catch 吞掉 → 模型列表渲染成空。
			//
			// 库里其实一直存得好好的（保存完全成功），坏的是「读回来解析不了」。
			// 所以现象是「勾了保存，重开还是空的」。
			//
			// 修法与 keys 同理：合并前取出字符串版，合并后放回。relay_sources
			// 那个路由仍单独返回数组给旧反代页，不受影响。
			fullModels := item["models"]
			for k, v := range s.relaySourceItem(row, states) {
				item[k] = v
			}
			item["keys"] = fullKeys
			item["models"] = fullModels
			// relaySourceItem 的 enabled 是布尔，本页其它列统一用 status(0/1)；
			// 两者并存会让前端两种判定口径打架，这里显式对齐。
			item["enabled"] = appInt(row, "status") == 1
		}
		list = append(list, item)
	}
	apiOK(w, map[string]any{"sources": list})
}

// adminSourcesToggle 源启停
func (s *Server) adminSourcesToggle(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	status := app.BoolToIntVal(body["status"])
	affected, _, err := s.App.DB.Exec("UPDATE api_sources SET status = ? WHERE id = ?", status, sid)
	if err != nil || affected == 0 {
		apiErr(w, "源不存在", 400)
		return
	}
	// 启停必须立即生效：清 sources + source_keys + auth 缓存
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{"status": status})
}

// adminSourcesDelete 删除源
func (s *Server) adminSourcesDelete(w http.ResponseWriter, r *http.Request) {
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
}

// adminSourcesClone 克隆源
func (s *Server) adminSourcesClone(w http.ResponseWriter, r *http.Request) {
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
		`INSERT INTO source_keys (source_id, note, key_value, enabled, shared)
			 SELECT ?, note, key_value, enabled, shared FROM source_keys WHERE source_id = ?`, lastID, sid)
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{"id": int(lastID)})
}
