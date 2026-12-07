// 条款确认留痕的接口（2026-12-07）。
//
// 路由 user_notice_ack：
//
//	GET  ?notice=<id>            → 当前用户对该条款已确认的版本（空串=未确认）
//	POST {notice, version, scene, dwell_ms} → 记一条确认
//
// ## 为什么不用已有的 user_notice_seen
//
// 那个接口写的是 Redis（TTL 一年、失败静默），语义是「别重复弹窗」；
// 这里要的是**争议时拿得出手的证据**（谁、何时、哪一版、什么 IP）。
// 两者目的不同：把证据放 Redis，重启就没了；把提示状态放数据库，
// 写库失败会让页面报错——所以分开（见 app/noticeacks.go 文件头）。
//
// ## 为什么写库失败要回错误，而通知接口是静默成功
//
// 通知失败的正确行为是「安静地不弹」；确认留痕失败的正确行为相反：
// 前端必须知道没记上，否则用户以为确认过了、我们以为有证据，两边都错。
// 前端收到错误后仍放行购买（网络抖动不该让人买不成东西），但会留控制台告警。
package httpsrv

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"

	"aiapigo/internal/app"
)

// noticeSceneMax 场景标识长度上限（与表列一致）
const noticeSceneMax = 32

// uaHash User-Agent 的 sha256（存哈希不存原文，够做同一设备比对）
func uaHash(r *http.Request) string {
	sum := sha256.Sum256([]byte(r.UserAgent()))
	return hex.EncodeToString(sum[:])
}

// userNoticeAckGetHandler 查「这个用户确认过哪一版」（只读路由）
//
// 路由：user_notice_ack_get（GET，ro: true）
//
// 为什么要能查服务端：localStorage 是设备级的，用户换浏览器/换电脑会重弹一次。
// 条款没变却反复强制 3 秒，人会养成「闭眼点确定」的习惯，反而削弱提示效果。
func userNoticeAckGetHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	noticeID := sanitizeNoticeID(r.URL.Query().Get("notice"))
	if uid <= 0 || noticeID == "" || s.App == nil {
		// 参数不全回空版本（= 未确认），前端据此决定弹不弹；不报错是因为
		// 这条请求在页面顶部就会发，报错会让控制台常态飘红
		apiOK(w, map[string]any{"version": ""})
		return
	}
	apiOK(w, map[string]any{"version": s.App.NoticeAckVersion(uid, noticeID)})
}

// userNoticeAckHandler 记一条确认（写路由，必须 POST + CSRF）
//
// 路由：user_notice_ack（POST，不标 ro —— 标了就等于允许 GET，而 GET 绕过 CSRF）
func userNoticeAckHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	noticeID := sanitizeNoticeID(strOf(body, "notice"))
	if noticeID == "" {
		// 标识非法就没有可留痕的对象；不报错是因为前端会重试，而重试一样非法
		apiOK(w, map[string]any{"ok": false})
		return
	}
	if uid <= 0 || s.App == nil {
		// 未登录（或尚无会话）：不写库，但让前端继续——确认本身已经发生，
		// 下次登录后再确认一次即可（版本不变时不会重复强迫）
		apiOK(w, map[string]any{"ok": false})
		return
	}
	// dwell_ms 由前端上报，可伪造，只作事后判断依据；这里钳到 10 分钟内，
	// 免得一个异常值把列填成天文数字。
	dwell := intOfAny(body, "dwell_ms")
	if dwell < 0 {
		dwell = 0
	}
	if dwell > 600000 {
		dwell = 600000
	}
	ack := app.NoticeAck{
		UserID:   uid,
		NoticeID: noticeID,
		Version:  strOf(body, "version"),
		Scene:    app.TruncRunesEllipsis(strOf(body, "scene"), noticeSceneMax),
		IP:       clientIP(r),
	}
	if err := s.App.RecordNoticeAck(ack, uaHash(r), dwell); err != nil {
		log.Printf("[notice_ack] 写入失败 uid=%d notice=%s: %v", uid, noticeID, err)
		apiErr(w, "确认记录保存失败，请稍后重试", 500)
		return
	}
	apiOK(w, map[string]any{"ok": true})
}
