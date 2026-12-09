// 内容安全检测的同步闸门（2026-12-08；2026-12-09 两次重写）。
//
// ## 位置：选源之后、发上游之前
//
// 必须放在 handleChat 的「选源 → 预处理 → 转发」之间：选源之前不知道这次
// 会用哪个源/档位；转发之后再检测就晚了——内容已经发到上游，需求方要求
// 「只有检查通过了才发送给上游」。
//
// ## 2026-12-09 第二次重写：全量扫描 + 分层判定
//
//	① 扫描改为全量、不截断。旧实现只扫「最后 6 条 × 每条 2000 字」，
//	   真正原因不是设计取舍，是 429 个词逐个 Contains 要 1.29 秒
//	   （31 万字符实测）。换成自动机后同一份文本 13 毫秒，全量可承受。
//	   见 moderation_ac.go。
//	② 判定拆两层：可疑（留证、审计）与拦截（真拦）。全量扫描下一份正常
//	   技术对话会命中几十次（引用规则表、讨论安全），把命中直接当拦截依据
//	   等于每个请求都拦。见 moderation_scan.go 的 BlockDecision。
//	③ 拦截不跨类别累加：旧实现「人机恋 3 分 + 越狱 3 分 = 6 分 = 拦」，
//	   两句不相干的话题名词凑在一起就够封号。
//
// ## 成本
//
// 一次判定 = 读 3~5 个 settings（5s 缓存）+ 全量扫描约 13 毫秒（31 万字符）。
// 不在同步路径上做任何 IO 或网络调用。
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
	// 全量扫描：整份对话都看，不截断、不挑消息。
	//
	// 两次扫描共用同一份文本，但用途不同：
	//   scan    全文 → 可疑判定（留证用，宁可多记）
	//   stripped 剥壳后 → 拦截判定（引用别人的话不算执行）
	text := app.ModerationAllText(body)
	scan := app.ScanModerationFull(text)
	// 两路合流（2026-12-09）：关键词 + 破甲骨架。
	verdict := app.ModerationJudge(scan, text)
	// 2026-12-09 改：只记「确凿拦截」，不再记「可疑」。
	//
	// 需求原话：「我想要的是直接判定，而不是啊疑似什么疑似什么这种真的很烦」。
	//
	// 旧行为是「命中一条 3 分规则就记一条可疑」——一天落下 500 多条，
	// 全是同一账号读自己源码造成的（工具返回的内容被当成了用户说的话）。
	// 那些记录不拦人、用户毫无感觉，唯一的作用是让管理员翻一屏废纸。
	//
	// 现在：只有真正拦下的才记。判不了的不记，也不出现在后台。
	// 代价（明确接受）：会漏掉「看起来像但说不准」的，那些请求照常放行。
	if !verdict.Block {
		return false
	}
	block, why := true, verdict.Why
	ref := s.moderationRecord(r, body, src, c, tier, scan, verdict, block, cfg.AutoBan, why)

	uid := clientUserID(c)
	if cfg.AutoBan && uid > 0 {
		// 只暂停 API 权限，**不封账号、不删会话**：用户要能登录用户中心，
		// 看到原因并提交工单申诉（2026-12-09 需求）。
		s.App.APIBanApply(uid,
			"疑似违反平台规定：内容安全检测命中",
			"命中规则："+joinLabels(scan.Labels), ref)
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
	c *app.Client, tier int, scan app.ModerationScan, v app.ModerationVerdictOf,
	blocked, autoBan bool, why string) string {
	rec := app.ModerationRecord{
		UserID:     clientUserID(c),
		Username:   strOf(c.User, "username"),
		ClientKey:  c.KeyID,
		SourceID:   appInt(src, "id"),
		SourceName: strOf(src, "name"),
		Model:      strOf(body, "model"),
		Tier:       tier,
		Score:      scan.Score,
		Labels:     scan.Labels,
		Categories: scan.Categories,
		Matched:    scan.Terms,
		Skeleton:   v.Skeleton,
		Blocked:    blocked,
		// 拦截理由写清「因为哪条判据」，管理员一眼能看懂是误伤还是真命中
		Reason: app.ModerationReasonFor(blocked, autoBan, why),
		IP:     clientIP(r),
	}
	// 请求体原样落盘（不脱敏）：它是证据本身。凭据在请求头里，不在 body，
	// 所以不会把 client key 写进证据文件。
	_, payload := s.App.ModerationSave(rec, jsonBodyString(body))
	return payload
}

// tierOfSrc 源的档位（归一历史值：tier=4 折成 3）
func tierOfSrc(src map[string]any) int {
	if src == nil {
		return -1
	}
	return app.TierEffective(appInt(src, "tier"))
}

// sourceKeyIDs 从启用中的上游密钥行里取出 id 列表
//
// 只取 id：判定「这次可能用到哪些账号」只需要 id，不需要解密后的凭据。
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
// 用 json.Marshal 而不是 fmt.Sprint：后者输出 Go map 语法，既不是 JSON
// 也不好读。编码失败时退回空串——留证失败不该让拦截流程抛错。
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
