// 内容安全检测的同步闸门（2026-12-08；2026-12-09 重写判定链路）。
//
// ## 位置：选源之后、发上游之前
//
// 必须放在 handleChat 的「选源 → 预处理 → 转发」之间：
//
//   - 选源之前不知道这次会用哪个源/档位，而检测范围可以细化到「某个源」
//     的「某个档位」的「某个账号」（见 app.ModerationInScope）；
//   - 转发之后再检测就晚了——内容已经发到上游，需求方要求「只有检查通过了
//     才发送给上游」。
//
// ## 2026-12-09 修的三处
//
//	① 基线判定改成「这次确实由日额度买单」才查（见 app/moderation_baseline.go）。
//	   旧判据只看「手上有没有日额度」，于是检测范围设成 0 也照样查所有人。
//	② 扫哪些文本改由 app.ModerationInputs 决定：系统提示词 + 用户消息 +
//	   工具返回 + 助手复述，各给预算；不再只取最后 6 条。工具/助手内容
//	   只认明确的破甲句式（见 app/moderation_text.go）。
//	③ 一次命中只落一条证据。旧实现先在可疑档写一条、到拦截线再写一条，
//	   同一次请求在后台显示成两条一模一样的记录。
//
// ## 成本
//
// 一次判定 = 读 3~5 个 settings（进程内 5s 缓存，几乎零成本）+ 扫约 2 万字符
// （纯 strings.Contains）。不在同步路径上做任何 IO 或网络调用。
//
// ## 命中之后
//
//  1. 先把完整请求体落盘（runtime/logs/moderation/），保证证据在处置之前
//  2. 按配置暂停该账号的 API 权限（默认开）
//  3. 回 451 + 统一文案，**不发上游**（451 而非 403：403 会被客户端当成
//     「密钥无效 / 无权限」丢掉文案，见 server_part2.go 的 v1Auth 注释）
//
// 顺序不能反：先处置再落盘的话，落盘失败就变成「处置了人但没证据」。
package httpsrv

import (
	"encoding/json"
	"net/http"

	"aiapigo/internal/app"
)

// moderationCheck 本次请求是否命中内容安全检测
//
// 返回 true 表示已拦下（响应已写完，调用方必须立即 return）。
// 返回 false 表示放行（可能同时留了一条「可疑」证据，但不影响请求）。
func (s *Server) moderationCheck(w http.ResponseWriter, r *http.Request,
	body, src map[string]any, c *app.Client, tier int) bool {
	// 自用模式（本站自用）不做内容检测：那等于给自己加一道闸，
	// 而且违规处置（暂停 API 权限）在自用模式下没有意义。
	if s.App.SelfUseModeOn() {
		return false
	}
	cfg := s.App.ModerationConfigOf()
	sourceID := appInt(src, "id")
	keyIDs := sourceKeyIDs(s.App.SourceKeysEnabled(sourceID))
	if !app.ModerationInScope(cfg, sourceID, tier, keyIDs,
		s.App.FreeDailyPaysFor(c, tier), strOf(src, "name")) {
		return false
	}
	v := app.ScanModerationInputs(app.ModerationInputs(body))
	if !v.Suspect {
		return false
	}
	// 一条证据只写一次：这次是拦还是放行，在写之前就已经确定。
	ref := s.moderationRecord(r, body, src, c, tier, v, v.Block, cfg.AutoBan)
	if !v.Block {
		return false
	}

	uid := clientUserID(c)
	if cfg.AutoBan && uid > 0 {
		// 只暂停 API 权限，**不封账号、不删会话**：用户要能登录用户中心，
		// 看到原因并提交工单申诉（2026-12-09 需求）。
		s.App.APIBanApply(uid,
			"疑似违反平台规定：内容安全检测命中",
			"命中规则："+joinLabels(v.Labels), ref)
	}
	clientAPIError(w, app.ModerationBlockMessageFor(cfg.AutoBan),
		http.StatusUnavailableForLegalReasons, "content_blocked")
	return true
}

// clientUserID 本次调用的用户 id（超级密钥没有绑定用户，返回 0）
func clientUserID(c *app.Client) int {
	if c == nil || c.UserID == nil {
		return 0
	}
	return *c.UserID
}

// moderationRecord 落一条违规证据（请求体原文 + 结构化记录）
func (s *Server) moderationRecord(r *http.Request, body, src map[string]any,
	c *app.Client, tier int, v app.ModerationVerdict, blocked, autoBan bool) string {
	rec := app.ModerationRecord{
		UserID:     clientUserID(c),
		Username:   strOf(c.User, "username"),
		ClientKey:  c.KeyID,
		SourceID:   appInt(src, "id"),
		SourceName: strOf(src, "name"),
		Model:      strOf(body, "model"),
		Tier:       tier,
		Score:      v.Score,
		Labels:     v.Labels,
		Categories: v.Categories,
		Matched:    v.Hits,
		Blocked:    blocked,
		// 文案按**实际处置**写：自动暂停关着的时候，记录里不能还写「已暂停」。
		Reason: app.ModerationReasonFor(blocked, autoBan),
		IP:     clientIP(r),
	}
	// 请求体原样落盘（不脱敏）：它是证据本身。凭据在请求头里，不在 body，
	// 所以不会把 client key 写进证据文件。
	// 第二个返回值是请求体相对路径（工单/后台查看用）；落盘失败时为空。
	_, payload := s.App.ModerationSave(rec, jsonBodyString(body))
	return payload
}

// tierOfSrc 源的档位（归一历史值：tier=4 折成 3）
//
// 与计费链路用同一个 TierEffective：检测作用域里的「档位」必须与
// 「这个源实际属于哪一档」同源，否则管理员配了「最高档要查」却查不到。
func tierOfSrc(src map[string]any) int {
	if src == nil {
		return -1
	}
	return app.TierEffective(appInt(src, "tier"))
}

// sourceKeyIDs 从启用中的上游密钥行里取出 id 列表
//
// 只取 id：判定「这次可能用到哪些账号」只需要 id，不需要解密后的凭据
// （凭据解密是每条都一次 AES，白花成本）。
func sourceKeyIDs(rows []map[string]any) []int {
	out := make([]int, 0, len(rows))
	for _, r := range rows {
		if id := appInt(r, "id"); id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// jsonBodyString 请求体 → JSON 字符串（违规留证用）
//
// 用 json.Marshal 而不是 fmt.Sprint：后者输出的是 Go map 语法
// （map[string]interface {}{...}），既不是 JSON 也不好读。
// 编码失败时退回空串——留证失败不该让拦截流程抛错。
func jsonBodyString(body map[string]any) string {
	b, err := json.Marshal(body)
	if err != nil {
		return ""
	}
	return string(b)
}

// joinLabels 把命中的规则名拼成一句（落库/日志用）
func joinLabels(labels []string) string {
	out := ""
	for i, l := range labels {
		if i > 0 {
			out += "、"
		}
		out += l
	}
	return out
}
