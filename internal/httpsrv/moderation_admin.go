// 内容安全检测的后台接口（2026-12-08）。
//
// 三个路由：
//
//	moderation_settings  读配置 + 概览（只读）
//	moderation_set       保存配置
//	moderation_records   读最近的违规记录（只读）
//
// ## 为什么配置是「作用域 + 开关」而不是一张大表单
//
// 需求方要求「检测范围可覆盖全站，也可细化到某个级别的某个源的某个
// 账号/密钥」。这正好是三个正交维度：
//
//	level      全站 / 指定源 / 指定源的指定档位
//	source_ids 源白名单
//	key_ids    上游账号白名单（进一步收窄）
//
// 再加两个独立开关：命中后是否自动封禁、基线（免费日额度 + 麦块）是否
// 常开。所以配置是 6 个 settings 键，不是一个嵌套结构——settings 表就是
// 键值表，嵌套结构要序列化进去，改一个字段就得整体重写，且人工排查时
// 看不出一行一个配置。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminModeration adminSettingsExt 的 moderation_* 分支
func (s *Server) adminModeration(w http.ResponseWriter, r *http.Request, route string) {
	if route == "moderation_record" {
		// 单条留证请求体（2026-12-09）：让管理员在后台直接看「到底发了什么」，
		// 不用 SSH 去翻 runtime/logs/moderation/ 下的文件。
		// 读盘前由 app.ModerationPayloadRead 做路径白名单，前端传的是不可信输入。
		file := r.URL.Query().Get("file")
		raw, ok := s.App.ModerationPayloadRead(file)
		alias := ""
		if !ok {
			// 同会话合并后旧文件已被删（只留最长的一份），但证据还在，
			// 只是换了文件名。按 JSONL 里的 session 找回同一会话现存的那份，
			// 否则「查看」会对着一条有效记录报 404，看起来像数据丢了。
			if alt := s.App.ModerationPayloadAlias(file); alt != "" {
				raw, ok = s.App.ModerationPayloadRead(alt)
				alias = alt
			}
		}
		if !ok {
			apiErr(w, "记录不存在或已被清理", 404)
			return
		}
		out := map[string]any{"request_body": raw, "source": "moderation"}
		if alias != "" {
			// 让前端能说清「打开的是同一会话更完整的那一份」，而不是让人
			// 以为这条记录自己就有这么长。
			out["merged_from"] = file
			out["merged_to"] = alias
		}
		apiOK(w, out)
		return
	}
	if route == "moderation_records" {
		// 合并视图（2026-12-09）：一天 499 条记录、去重后只剩 16 种组合，
		// 管理员翻到的是一屏长得一样的字。这里按「用户 + 是否拦截 + 规则组合」
		// 合并成一组，带出现次数与首末时间——一眼能看出「哪类问题最常出现」。
		// 原始逐条记录仍然给（records），「查看请求体」还要用它。
		recs := s.App.ModerationLogTail(200)
		// 只呈现确凿拦截（2026-12-09）：可疑档已不再新记录，历史可疑记录
		// 也不再翻出来。后台从此只有「拦了什么」，没有「疑似什么」。
		groups := app.ModerationBlockedOnly(app.ModerationGroupRecords(recs))
		apiOK(w, map[string]any{
			"records": recs,
			"groups":  groups,
			"stats":   s.App.ModerationStats(),
			"grouped": app.ModerationGroupStats(groups),
		})
		return
	}
	if route == "moderation_rules" {
		// 规则清单（只读）：需求方要能看见「到底在查什么」。
		// 一并给出阈值，否则光看权重无法判断「多少分才拦」。
		apiOK(w, map[string]any{
			"rules":      app.ModerationRulesForAdmin(),
			"thresholds": app.ModerationThresholds(),
			"categories": app.ModerationCategoryNames(),
			"rule_count": app.ModerationRuleCount(),
		})
		return
	}
	if route == "moderation_selftest" {
		s.moderationSelfTest(w, r)
		return
	}
	if route == "moderation_set" {
		s.moderationSet(w, r)
		return
	}
	if route == "moderation_retention_set" {
		s.moderationRetentionSet(w, r)
		return
	}
	if route == "moderation_purge" {
		s.moderationPurge(w, r)
		return
	}
	s.moderationSettings(w)
}

// moderationSettings 读配置（moderation_settings 路由）
func (s *Server) moderationSettings(w http.ResponseWriter) {
	cfg := s.App.ModerationConfigOf()
	apiOK(w, map[string]any{
		"level":                cfg.Level,
		"source_ids":           idList(cfg.SourceIDs),
		"tier_mask":            cfg.TierMask,
		"key_ids":              idList(cfg.KeyIDs),
		"auto_ban":             app.BoolInt(cfg.AutoBan),
		"baseline":             app.BoolInt(cfg.Baseline),
		"strict_uncovered":     app.BoolInt(cfg.StrictUncovered),
		"session_accumulation": app.BoolInt(cfg.SessionAccumulation),
		"detectors":            app.DetectorList(cfg.Detectors),
		"pack_source_ids":      idList(cfg.PackSourceIDs),
		"pack_baseline":        app.BoolInt(cfg.PackBaseline),
		// 规则条数：管理员据此判断「到底在查什么」，不用去翻代码
		"rule_count": app.ModerationRuleCount(),
		// 违规封禁的退款违约金比例（政策 A：未用余额扣 20% 后退回）
		"refund_violation_pct": s.App.RefundViolationPct(),
		"categories":           app.ModerationCategoryNames(),
		"stats":                s.App.ModerationStats(),
		"block_message":        app.ModerationBlockMessage,
		// 磁盘占用与保留期（2026-12-09）：管理员要先看见占了多少，
		// 才可能做出「要不要调保留期」的决定。
		"disk": s.App.ModerationDiskUsage(),
	})
}

// moderationSet 保存配置（moderation_set 路由）
func (s *Server) moderationSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	// level 必须显式给：缺字段时按 0（关闭全站检测）落库，那是一次
	// 静默的「把检测关掉」，比报错危险得多。
	level, hasLevel := toIntOK(body["level"])
	if !hasLevel {
		apiErr(w, "缺少 level", 400)
		return
	}
	if level < app.ModLevelOff || level > app.ModLevelSourceTier {
		apiErr(w, "level 必须是 0~3", 400)
		return
	}
	// 两轮写入（2026-12-09 审计修复 #23，参照 adminrpmsettings.go:78-107）：
	// 改前是「校验一个写一个」——level 先落库，后面 tier_mask / 违约金比例
	// 校验失败时接口回 400，但前面的键**已经写进库了**，配置处于半生效状态。
	// 现在第一轮只校验并把待写值暂存，全部通过后才统一落库。
	pending := map[string]string{
		app.SettingModerationLevel:     app.Itoa(level),
		app.SettingModerationSourceIDs: normalizeIDCSV(strOf(body, "source_ids")),
		app.SettingModerationKeyIDs:    normalizeIDCSV(strOf(body, "key_ids")),
		app.SettingModerationAutoBan:   app.Itoa(app.BoolInt(app.BoolToIntVal(body["auto_ban"]) == 1)),
		app.SettingModerationBaseline:  app.Itoa(app.BoolInt(app.BoolToIntVal(body["baseline"]) == 1)),
	}
	tierMask, _ := toIntOK(body["tier_mask"])
	if tierMask < 0 || tierMask > 15 {
		apiErr(w, "tier_mask 必须是 0~15", 400)
		return
	}
	pending[app.SettingModerationTierMask] = app.Itoa(tierMask)
	// 两项默认值必须显式落库：否则管理员保存过一次之后，后台读到的仍是默认值，
	// 看不出实际生效的是哪一档。
	pending[app.SettingModerationStrict] = app.Itoa(app.BoolInt(app.BoolToIntVal(body["strict_uncovered"]) == 1))
	pending[app.SettingModerationSessions] = app.Itoa(app.BoolInt(app.BoolToIntVal(body["session_accumulation"]) == 1))
	// 检测模块：structure（取消审查口径）/ rule（关键词规则）/ pack（技术手册类）。
	// 缺省只开前两个；pack 必须显式点名，因为它会误伤正常开发文档。
	if det := strOf(body, "detectors"); det != "" {
		pending[app.SettingModerationDetectors] = det
	}
	pending[app.SettingModerationPackSources] = normalizeIDCSV(strOf(body, "pack_source_ids"))
	pending[app.SettingModerationPackBaseline] = app.Itoa(app.BoolInt(app.BoolToIntVal(body["pack_baseline"]) == 1))
	// 违约金比例：钳在 0~30。上限 30 是硬约束——超过这个量级就落入
	// 《民法典》第 585 条「过分高于损失」的高风险区（见 refund_violation.go）。
	if v, ok := toIntOK(body["refund_violation_pct"]); ok {
		if v < 0 || v > 30 {
			apiErr(w, "违约金比例必须在 0~30 之间", 400)
			return
		}
		pending[app.SettingRefundViolationPct] = app.Itoa(v)
	}
	for key, val := range pending {
		if err := s.App.SettingPut(key, val); err != nil {
			// 收敛错误原文（可能含库名/表名），只回可操作的一句
			serverErr(w, r, "admin_moderation_set", "保存失败，请稍后重试", err)
			return
		}
	}
	apiOK(w, map[string]any{"message": "已保存"})
}

// moderationSelfTest 拿一段文本试检测（moderation_selftest 路由）
//
// ## 为什么要有这个入口
//
// 需求方原话：「我害怕你的规则不够完善啊，真的很害怕」。这份担心只能靠
// **拿真实的话去试**来回答，不能靠读词表猜。管理员把见过的越狱/违法话术
// 粘进来，立刻看到命中哪几条、各多少分、最终是放行还是拦截；
// 没命中就说明词表缺这个说法——直接就知道该补什么。
//
// 只读语义：不落盘、不计分、不影响任何用户，纯粹是把 ScanModeration 的结果
// 摊开。所以它登记为 ro 路由（GET 也可以），但仍然要求管理员会话。
func (s *Server) moderationSelfTest(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		// 也允许把文本放在 query 上（方便直接拼链接分享一个样本）
		body = map[string]any{"text": r.URL.Query().Get("text")}
	}
	text := strOf(body, "text")
	if len(text) > 20000 {
		text = text[:20000]
	}
	apiOK(w, app.ModerationSelfTest(text))
}
