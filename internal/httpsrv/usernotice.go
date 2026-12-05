// 用户端通知已读标记（2026-12-06）。
//
// ## 为什么需要后端记已读而不是只用 localStorage
//
// localStorage 是**设备级**的：用户换浏览器、清缓存、换电脑都会重弹。
// 定价变更这类「说过一次就够」的通知，反复弹只会让人烦。
// 记在服务端才能做到「这个账号看过一次，到哪都不再弹」。
//
// ## 为什么还要 localStorage 兜底
//
// Redis 可能没配或临时不可用（项目里 Redis 是可选组件）。此时若直接
// 报错，弹窗会在每次刷新时重弹——比不弹更糟。降级到 localStorage
// 至少同设备内不重复，且页面永不因通知失败而报错。
//
// ## 为什么读写都做成「失败也算成功」
//
// 通知是**非关键路径**。它失败的正确行为是「安静地不弹」，
// 而不是让用户看到一个红色错误——那比不通知更让人困惑。
package httpsrv

import (
	"net/http"
	"strconv"
	"time"
)

// noticeSeenTTL 已读标记保留时长
//
// 一年足够：定价变更这类通知不会每年重发，而无限期保留会让 Redis
// 里堆积永不过期的 key。
const noticeSeenTTL = 365 * 24 * time.Hour

// noticeKey Redis 键（Pool 会自动加项目前缀）
//
// 含日期而非自增 id：每期通知一个独立 key，新通知不需要清理旧 key，
// 旧的到期自动消失。
func noticeKey(noticeID string, uid int) string {
	return "notice:seen:" + noticeID + ":" + strconv.Itoa(uid)
}

// userNoticeGetHandler 查询某条通知是否已读
//
// 路由：user_notice_get（GET，ro: true）
// 参数：?notice=pricing-20261206
func userNoticeGetHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	noticeID := sanitizeNoticeID(r.URL.Query().Get("notice"))
	if uid <= 0 || noticeID == "" {
		// 参数不全时回「已读」让前端不弹——通知是可选功能，
		// 参数错了不该变成骚扰
		apiOK(w, map[string]any{"seen": true})
		return
	}
	apiOK(w, map[string]any{"seen": s.noticeSeen(noticeID, uid)})
}

// userNoticeSeenHandler 标记某条通知已读
//
// 路由：user_notice_seen（POST，不标 ro）
// body：{"notice": "pricing-20261206"}
func userNoticeSeenHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	noticeID := sanitizeNoticeID(strOf(body, "notice"))
	if uid <= 0 || noticeID == "" {
		// 不报错：前端据此认为「标记失败」会重试，而重试永远失败。
		// 直接回成功，前端不再重试，最多下次再弹一次。
		apiOK(w, map[string]any{"ok": true})
		return
	}
	s.markNoticeSeen(noticeID, uid)
	apiOK(w, map[string]any{"ok": true})
}

// noticeSeen 该用户是否已读过这条通知
func (s *Server) noticeSeen(noticeID string, uid int) bool {
	if s.App == nil || s.App.Redis == nil {
		return false // 无 Redis：交给前端 localStorage 兜底
	}
	v, err := s.App.Redis.Get(noticeKey(noticeID, uid))
	if err != nil {
		return false
	}
	return v == "1"
}

// markNoticeSeen 写入已读标记
//
// 失败静默：Redis 挂了不该让「点我知道了」这个动作报错。
// 前端会把 localStorage 一起写上，所以即使这里失败，
// 同设备内仍然不会再弹。
func (s *Server) markNoticeSeen(noticeID string, uid int) {
	if s.App == nil || s.App.Redis == nil {
		return
	}
	_ = s.App.Redis.SetEX(noticeKey(noticeID, uid), int(noticeSeenTTL/time.Second), "1")
}

// sanitizeNoticeID 清洗通知标识
//
// 只允许小写字母、数字、短横线，长度 1~48。
// 为什么必须白名单：这个值会被拼进 Redis key。若允许任意字符，
// 用户能构造出其他业务的 key（如带冒号跳转前缀），甚至覆盖别的数据。
func sanitizeNoticeID(v string) string {
	if v == "" || len(v) > 48 {
		return ""
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		ok := (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c == 45
		if !ok {
			return ""
		}
	}
	return v
}
