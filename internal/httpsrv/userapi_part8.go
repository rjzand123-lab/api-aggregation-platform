// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// errBody 错误响应体（用户端形状，PHP api_err 输出 ok,error）
type errBody struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	// Debug 仅调试开启时出现，与 PHP api_err 保持兼容（PHP 不输出该字段）
	Debug map[string]any `json:"debug,omitempty"`
}

// apiOK 成功响应
func apiOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, okBody{OK: true, Data: data})
}

// apiErr 错误响应
//
// **状态码按调用方给的原样输出**（2026-12-07 审查修复）。
//
// 改前这里会把 404 一律改写成 400。当年 PHP 侧的动机是 nginx 的 error_page 404
// 会把响应体换成 HTML，前端拿不到 JSON 文案；Go 侧由本服务自己写 JSON，
// 这个前提根本不存在，剩下的效果只有坏处：「资源不存在」在 HTTP 语义上变成
// 「参数不对」，网关/监控/缓存无法区分，前端日志里也看不到真实原因。
// 前端不按 400/404 分支（static/js/api.js 只在 401 时跳登录页），所以没有
// 行为回归；需要真 404 的新路由也不必再绕开 apiErr 去手写 writeJSON。
//
// 调试开关打开时额外带 debug 字段（调用点 + 堆栈），生产默认不带。
//
// 身份收口：只有「来自管理端」的响应才附调试详情。普通用户触发 5xx
// 只看到友好文案——否则任何登录用户都能拿到内部函数名与行号。
func apiErr(w http.ResponseWriter, msg string, code int) {
	// 5xx 才附调试信息：4xx 是客户端问题，堆栈对排查没有价值还泄露内部结构
	var dbg map[string]any
	if code >= 500 {
		// debugAdminOnly 为关时（单机自排查）保持旧行为；为开时仅管理端可见
		if !DebugAdminOnly() || isAdminWriter(w) {
			dbg = errDebug(msg)
		}
	}
	writeJSON(w, code, errBody{OK: false, Error: msg, Debug: dbg})
}

func appInt(m map[string]any, k string) int {
	return intOfAny(m, k)
}

func sessionID(r *http.Request, kind string) string {
	name := userCookieName
	if kind == "admin" {
		name = adminCookieName
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

// ---------------------------------------------------------------- 限速

// throttleWindowSec 默认限速窗口（15 分钟，与各处「请 15 分钟后再试」文案一致）
const throttleWindowSec int64 = 900

func (s *Server) throttleKey(action, subject string) string {
	return s.throttleKeyWin(action, subject, throttleWindowSec)
}

// throttleKeyWin 按指定窗口长度分桶的限速键（秒）
//
// 窗口必须进 key 本身而不是只进 period：rate_counters 以 (ckey, period) 为主键，
// period 固定为 "win"，靠 key 里的桶号区分窗口——两处都改会让旧计数残留。
//
// 旧实现用 time.Truncate(15*time.Minute).Format("2006010215")——格式化串只到
// **小时**，实际是整点分桶，与「15 分钟后再试」的文案不符（审查指出，
// 管理员登录链路已改用 Unix/900，这里跟上，两条链路同一口径）。
func (s *Server) throttleKeyWin(action, subject string, winSec int64) string {
	if winSec <= 0 {
		winSec = throttleWindowSec
	}
	w := strconv.FormatInt(time.Now().Unix()/winSec, 10)
	key := "thr:" + action + ":" + subject + ":" + w
	// rate_counters.ckey 是 varchar(50)：IPv6（45 字符）+ 长动作名会超长，
	// MySQL 静默截断后不同主体共用计数器（误锁/绕过）。超长时把主体压成
	// 定长摘要，键结构与其余调用方保持一致。
	if len(key) > 50 {
		key = "thr:" + action + ":" + shortHash(subject) + ":" + w
	}
	return key
}

// throttleMaxFails 单窗口内允许的失败次数上限（登录/签到/兑换/下单共用）
const throttleMaxFails = 5

// throttleLockedN 该主体（IP 或 uid）在当前窗口的计数是否已达阈值
//
// 三态判定见 throttleDeny；本函数只负责拼键。
func (s *Server) throttleLockedN(action, subject string, threshold int) bool {
	return s.throttleLockedWinN(action, subject, threshold, throttleWindowSec)
}

// throttleLockedWinN 同 throttleLockedN，但可指定窗口长度（秒）
//
// 用于「1 小时 N 条」这类窗口与默认 15 分钟不同的场景（工单创建）。
func (s *Server) throttleLockedWinN(action, subject string, threshold int, winSec int64) bool {
	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		s.throttleKeyWin(action, subject, winSec), "win")
	return throttleDeny(row, err, threshold, "action="+action)
}

// throttleDeny 限速计数的三态判定（用户端与管理员登录共用这一份，禁止各写一套）
//
//   - 查到行：count >= threshold 才算锁定
//   - mydb.ErrNoRows：本窗口该主体**一次都没失败过** → 未锁定。这是正常路径，
//     不是故障（mydb.QueryRow 无行时也返回 error）
//   - 其它 error：DB 不可用/超时 → fail-closed 按已锁定处理并留日志。
//     理由：DB 抖动时登录爆破、兑换试码、下单探测会全部无限放行，而这恰好是
//     限速最该生效的时刻；代价是这段时间用户先看到 429 而不是真实错误，
//     但那时业务本来也做不了任何事。日志必须留，否则运维只看到一片 429。
//
// 2026-12-07 线上事故（本函数就是那次修复）：改前只判 err != nil 就锁定，把
// 「无行」当成「查询失败」——于是任何窗口内没有失败记录的主体，第一次输入
// 账号密码就被回「尝试过于频繁，请 15 分钟后再试」，登录完全不可用。日志里
// 成片的「查询限速计数失败，按已锁定处理: mydb: no rows」即是证据。
func throttleDeny(row map[string]any, err error, threshold int, tag string) bool {
	if errors.Is(err, mydb.ErrNoRows) {
		return false
	}
	if err != nil {
		log.Printf("[throttle] 查询限速计数失败，按已锁定处理 %s: %v", tag, err)
		return true
	}
	return intOfAny(row, "count") >= threshold
}

func (s *Server) throttleLocked(action, ip string) bool {
	return s.throttleLockedN(action, ip, throttleMaxFails)
}

func (s *Server) throttleFail(action, ip string) {
	s.App.ThrottleFail(s.throttleKey(action, ip))
}

// throttleHitWin 在指定窗口上记一次计数（不限失败，用于「每窗口最多 N 次」的动作）
func (s *Server) throttleHitWin(action, subject string, winSec int64) {
	s.App.ThrottleFail(s.throttleKeyWin(action, subject, winSec))
}

func (s *Server) throttleClear(action, ip string) {
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", s.throttleKey(action, ip))
}

// clientIP 限速/注册/签到/兑换用的客户端 IP —— **必须不可伪造**
//
// 2026-11-29 修复（P0 实测复现）：本函数原先无条件采信 CF-Connecting-IP /
// X-Forwarded-For。而 nginx 的 set_real_ip_from 并未被任何 vhost include，
// 应用收到的就是客户端原始伪造值 → 攻击者每次换一个伪造头就能让
// rate_counters 的 key 每次不同，登录限速完全失效（实测 7 次全部 401，
// 伪造固定值时才在第 6 次 429）。
//
// 现在统一走 app.ResolveClientIP：只有来源地址落在受信 CDN/代理网段
// （cdn_mode=cloudflare/proxy + cdn_trusted_cidrs）时才采信透传头，
// 否则一律用 RemoteAddr。这与自用模式守卫（selfuseguard.go）同一口径，
// 全项目只有这一套「真实 IP」判定。
//
// 为什么保留包级函数名而不改成 (s *Server) 方法：调用点有 11 处，改成
// 方法要给每处加 s. 前缀，纯机械改动但会把 diff 放大；薄封装即可。
// 当前 Server 通过 RegisterErrLogger（New 时注册）拿到，它同时是包级
// 函数访问 *App 的唯一入口。取不到时降级为只认 RemoteAddr —— 宁严勿宽，
// 绝不回退到「采信任意转发头」。
func clientIP(r *http.Request) string {
	s := errLoggerInstance.get()
	if s == nil || s.App == nil {
		return app.IPNormalize(r.RemoteAddr)
	}
	return app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)
}

var _ = json.Marshal
