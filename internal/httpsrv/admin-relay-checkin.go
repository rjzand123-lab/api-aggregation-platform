// 管理端反代签到路由：单账号签到配置、一键全签、自动签到计划读写。
//
// 从 adminrelayaccount.go 拆出（原文件超 200 行、原 adminRelayAccount 函数超 50 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
	"time"
)

// findRelayAccount 按 account_key 定位某个反代账号的密钥行（找不到返回 nil）
//
// 从原 adminrelayaccount.go 保留：签到/积分刷新都要先校验账号真实存在。
func (s *Server) findRelayAccount(sourceID int, accountKey string) map[string]any {
	src, err := s.App.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", sourceID)
	if err != nil || src == nil {
		return nil
	}
	protocol := strOf(src, "protocol")
	if !app.RelayAccountSupported(protocol) {
		return nil
	}
	for _, k := range s.App.SourceKeysEnabled(sourceID) {
		plain := s.App.KeyDecrypt(strOf(k, "key_value"))
		if plain == "" {
			continue
		}
		if app.RelayAccountKey(protocol, plain) == accountKey {
			return k
		}
	}
	return nil
}

// adminRelayCheckinSave 单账号签到开关保存
//
// ownerUID：调用方身份（0 = 管理端，可操作全局源；>0 = 用户端，只能操作自己的源）。
// 见 relay-owner.go 的越权说明——这个参数就是那道关卡。
func (s *Server) adminRelayCheckinSave(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	sid := appInt(body, "source_id")
	accountKey := strings.TrimSpace(strOf(body, "account_key"))
	if sid <= 0 || accountKey == "" {
		apiErr(w, "缺少 source_id 或 account_key", 400)
		return
	}
	// 归属校验必须在任何读写之前
	if _, ok := s.relaySourceFor(sid, ownerUID); !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	if s.findRelayAccount(sid, accountKey) == nil {
		apiErr(w, "账号不存在或该渠道不支持签到", 400)
		return
	}
	enabled := app.BoolToIntVal(body["enabled"]) == 1
	start := app.RelayScheduleTimeNorm(strOf(body, "start"))
	end := app.RelayScheduleTimeNorm(strOf(body, "end"))
	if start == "" || end == "" || app.RelayScheduleWindow(start, end) == nil {
		apiErr(w, "时间范围不合法：需为 HH:MM，且结束时间晚于开始时间（暂不支持跨零点）", 400)
		return
	}
	var next any
	var nextTs int64
	if enabled {
		nextTs = app.RelayScheduleNext(time.Now().Unix(), start, end, s.App.Loc())
		next = nextTs
	}
	if err := s.App.RelayStateUpsert(sid, accountKey, map[string]any{
		"checkin_enabled": enabled,
		"checkin_start":   start,
		"checkin_end":     end,
		"next_checkin_at": next,
	}); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// message 是前端 App.flash(r.message) 直接显示的文案，
	// 缺了它页面会闪一个空白提示（实测 admin-relay-accounts.js:38）
	msg := "已关闭自动签到"
	if enabled {
		msg = "已开启自动签到：每天在窗口内随机时间签到一次"
	}
	apiOK(w, map[string]any{
		"enabled":         enabled,
		"start":           start,
		"end":             end,
		"next_checkin_at": nextTs,
		"message":         msg,
	})
}

// adminRelayCheckinAll 立即给该渠道所有已保存账号各签一次到（并顺手刷新积分）
//
// 语义必须与 PHP api/admin-routes/relay-account.php 的 relay_checkin_all 一致：
// **立即给该渠道所有已保存账号各签一次到**（并顺手刷新积分），不是「批量改调度计划」。
//
// 早期实现把它做成了「对所有账号应用同一签到时间段」，语义完全不同：
//   - 真正想签到的人点这个按钮，实际什么都没签（只改了配置）
//   - 还会拿 source_keys.note（人类可读名，如「GitHub」「269」）当 account_key，
//     而真实 account_key 是凭据派生标识（如 trae 的 1945470076989146），
//     于是往 relay_account_state 里写入一批永远对不上真实账号的垃圾行
func (s *Server) adminRelayCheckinAll(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	sid := appInt(body, "source_id")
	if sid <= 0 {
		apiErr(w, "缺少 source_id", 400)
		return
	}
	// 归属校验（原来写死 user_id IS NULL 只认全局源，用户自有源永远匹配不到；
	// 开放给用户端后必须按 ownerUID 判定，否则用户 A 可对 B 的源发起签到）
	owner, ok := s.relaySourceFor(sid, ownerUID)
	if !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	protocol := owner.Protocol
	if !app.RelayAccountSupported(protocol) {
		apiErr(w, "该渠道暂不支持签到", 404)
		return
	}

	accounts := s.App.RelayAccountKeys(sid, protocol)
	if len(accounts) == 0 {
		apiErr(w, "该渠道还没有已保存的启用账号", 400)
		return
	}

	now := time.Now().Unix()
	items := make([]map[string]any, 0, len(accounts))
	sum := map[string]int{"claimed": 0, "already": 0, "failed": 0, "unsupported": 0}
	seen := map[string]bool{}
	for _, acc := range accounts {
		key := acc.AccountKey
		// 同一账号可能配了多把密钥（主/备）：只签一次，避免重复请求与重复耗额度
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true

		item := s.relayCheckinOne(sid, protocol, acc, now)
		items = append(items, item)
		if st, ok := item["state"].(string); ok {
			if _, known := sum[st]; known {
				sum[st]++
			}
		}
	}

	apiOK(w, map[string]any{
		"source_id": sid,
		"protocol":  protocol,
		"items":     items,
		"summary":   sum,
	})
}
