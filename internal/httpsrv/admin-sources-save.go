// 管理端源保存路由：写源主表、高级字段（tier/思考/上下文预算/额度识别）、
// 模型能力元数据，并异步触发字段能力探测。
//
// 从 adminsources.go 拆出（原单函数超 50 行、文件超 200 行硬上限）。
package httpsrv

import (
	"log"
	"net/http"

	"aiapigo/internal/app"
)

// adminSourcesSave 保存源（含高级字段与模型能力元数据）
func (s *Server) adminSourcesSave(w http.ResponseWriter, r *http.Request) {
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
		// 三档冷却时长（秒）：0 = 跟随全局默认，>0 = 该源单独指定。
		// 表单没填时 appInt 返回 0，正好落到「跟随全局」，不需要额外哨兵值。
		KeyCooldownSec:    appInt(body, "key_cooldown_sec"),
		QuotaCooldownSec:  appInt(body, "quota_cooldown_sec"),
		CreditCooldownSec: appInt(body, "credit_cooldown_sec"),
		// 额度冷却是否锁到刷新整点（1=是，0=用固定时长）
		QuotaCooldownFollowReset: appInt(body, "quota_cooldown_follow_reset"),
	})
	if res.Err != "" {
		apiErr(w, res.Err, 400)
		return
	}
	// 管理端可设置 tier、thinking_mode 等高级字段
	if res.ID > 0 {
		if v, ok := body["tier"]; ok {
			// 档位夹紧到合法范围 0..3（初级/中级/高级/最高）。
			//
			// **2026-12-03**：反代不再是第五档，档位只有 0..3。
			// 前端已不再提供 4，但老接口调用方可能仍传 4——**映射成 3 最高**
			// 而不是夹成 0：语义上「反代渠道 = 最高档」，降成初级会把
			// 一个本该最高档的源悄悄变成免费源（用户能白嫖），方向错误。
			// 其它越界值（负数、>4）仍夹成 0。
			t := intOfAny(map[string]any{"v": v}, "v")
			if t == app.TierRelay {
				t = app.TierMax
			} else if t < 0 || t > app.TierMax {
				t = 0
			}
			s.App.DB.Exec("UPDATE api_sources SET tier = ? WHERE id = ?", t, res.ID)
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
		// 额度包显示开关（2026-11-26）：渠道级查看偏好。
		//
		// 只在 body 带该键时才写：普通 API 源弹窗没有这两个控件，
		// 若无条件写 0 会把它们从默认的「开」改成「关」。
		// 值一律夹成 0/1（tinyint 不接受其它数字）。
		if v, ok := body["credits_pkg_show"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET credits_pkg_show = ? WHERE id = ?",
				boolToIntVal(v), res.ID)
		}
		if v, ok := body["credits_pkg_hide_used"]; ok {
			s.App.DB.Exec("UPDATE api_sources SET credits_pkg_hide_used = ? WHERE id = ?",
				boolToIntVal(v), res.ID)
		}
		s.App.CacheClear("sources")
		// 反代渠道：保存后立即为所有账号建签到状态行。
		//
		// 为什么必须在这里做（2026-11-26 用户反馈「新增账号后要手动点一键签到」）：
		// 状态行原本只由每分钟一轮的定时调度在「首次发现账号」时创建，
		// 保存完立刻打开明细，账号块显示「自动签到未勾选」、也没有下次签到时间，
		// 看起来就是「这个账号没被纳入签到」。主动初始化把这段时序差抹掉。
		//
		// 协议以**库里刚写好的值**为准，不信前端传参：编辑普通源时 body 里
		// 也可能是 openai/anthropic，靠前端值判断会误把非反代源当反代处理。
		// RelayInitAccountStates 内部还会再校验一次协议是否在反代清单里。
		proto := ""
		if row, e := s.App.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", res.ID); e == nil && row != nil {
			proto = strOf(row, "protocol")
		}
		if n := s.App.RelayInitAccountStates(res.ID, proto); n > 0 {
			log.Printf("relay: 保存渠道 %d 后初始化 %d 个账号的签到状态", res.ID, n)
		}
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
		// 输入预算探测：新源的模型还没历史请求，反推不出结论，只能主动探。
		// 已有历史数据的老源不会走到这里（保存时不重复探），由调度器兜底。
		s.App.ScheduleInputBudgetProbe(res.ID)
	}
	// warnings：别名与真名撞车这类「保存成功但不会生效」的提醒，
	// 前端展示为提示而非错误（不阻断保存）。
	out := map[string]any{"id": res.ID}
	if len(res.Warnings) > 0 {
		out["warnings"] = res.Warnings
	}
	apiOK(w, out)

}
