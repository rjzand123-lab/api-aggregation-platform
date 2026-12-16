// 管理端请求日志 · 筛选条件构造器集合
//
// 每个 logCond* 只负责一个维度：命中返回 WHERE 片段 + 参数，未命中返回空串。
// 安全口径（全部维度共用）：一律参数绑定；枚举走白名单；格式校验不过就忽略。
package httpsrv

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// logCondModel 模型名模糊匹配（q）
//
// q 同时匹配模型名与请求来源：用户搜「trae」时，期望看到的是「经过 trae 源
// 的那些请求」，而 trae 往往出现在源名/协议里、不一定出现在模型名里。
// 只匹配模型名会让「搜 trae 一条都没有」，与页面上的「关键词」字样不符。
func logCondModel(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("q"))
	if v == "" {
		return "", nil
	}
	// 转义用既有的 escapeLike（adminpayorders.go）：它按反斜杠转义，
	// MySQL 的 LIKE 默认转义符就是反斜杠，所以这里不再声明 ESCAPE。
	//
	// 源名匹配走子查询而不是 JOIN：JOIN 会让外层查询放弃会话索引，
	// 3 万行实测 16ms → 173ms（2026-12-15）。
	like := "%" + escapeLike(v) + "%"
	return "(r.model LIKE ? OR r.source_id IN (SELECT id FROM api_sources WHERE name LIKE ?)" +
		" OR r.protocol_in LIKE ? OR r.protocol_out LIKE ?)",
		[]any{like, like, like, like}
}

// logCondStatus 成功/失败/进行中（status=0/1/2）
//
// 2 = 进行中（见 app/logging_pending.go）：请求已接收、上游还没回。
// 不加这个值就无法只看「正在跑」的请求，而它恰恰是本次改造要暴露的东西。
func logCondStatus(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("status"))
	if v != "0" && v != "1" && v != "2" {
		return "", nil
	}
	return "r.status = ?", []any{app.AtoiSafe(v)}
}

// logCondSourceKey API源与密钥（source / key，均为正整数 ID）
func logCondSourceKey(r *http.Request) (string, []any) {
	var where []string
	var args []any
	if v := app.AtoiSafe(r.URL.Query().Get("source")); v > 0 {
		where = append(where, "r.source_id = ?")
		args = append(args, v)
	}
	if v := app.AtoiSafe(r.URL.Query().Get("key")); v > 0 {
		where = append(where, "r.client_key_id = ?")
		args = append(args, v)
	}
	return strings.Join(where, " AND "), args
}

// logCondSession 会话筛选（session）
//
// 精确匹配会话指纹：页面上点某个会话的「只看这个会话」时用，
// 比按时间范围近似可靠——跨小时的长对话不会被切断。
func logCondSession(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("session"))
	if v == "" || len(v) > 32 {
		return "", nil
	}
	return "r.session_fp = ?", []any{v}
}

// logCondTime 接收时间范围（from / to）
//
// 前端 datetime-local 提交 `2026-11-26T09:00`，这里归一成 MySQL 字面量；
// 只认这一种形状，其余忽略——宁可少一个条件，也不把未校验字符串交给数据库。
func logCondTime(r *http.Request) (string, []any) {
	q := r.URL.Query()
	from, okFrom := logTimeLiteral(q.Get("from"))
	to, okTo := logTimeLiteral(q.Get("to"))
	var where []string
	var args []any
	if okFrom {
		where = append(where, "r.requested_at >= ?")
		args = append(args, from)
	}
	if okTo {
		where = append(where, "r.requested_at <= ?")
		args = append(args, to)
	}
	return strings.Join(where, " AND "), args
}

// logTimeLiteral 宽松解析前端时间输入，返回 MySQL 时间字面量
func logTimeLiteral(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	s = strings.Replace(s, "T", " ", 1)
	layouts := []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t.Format("2006-01-02 15:04:05"), true
		}
	}
	return "", false
}

// logCondStatusCode 状态码筛选（code）
//
//	429       精确匹配
//	500-599   闭区间
//	5xx       整段
func logCondStatusCode(r *http.Request) (string, []any) {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("code")))
	if raw == "" {
		return "", nil
	}
	if len(raw) == 3 && raw[1:] == "xx" && raw[0] >= '1' && raw[0] <= '5' {
		base := int(raw[0]-'0') * 100
		return "r.status_code BETWEEN ? AND ?", []any{base, base + 99}
	}
	if i := strings.Index(raw, "-"); i > 0 {
		lo, err1 := strconv.Atoi(strings.TrimSpace(raw[:i]))
		hi, err2 := strconv.Atoi(strings.TrimSpace(raw[i+1:]))
		if err1 == nil && err2 == nil && lo >= 100 && hi <= 599 && lo <= hi {
			return "r.status_code BETWEEN ? AND ?", []any{lo, hi}
		}
		return "", nil
	}
	if n, err := strconv.Atoi(raw); err == nil && n >= 100 && n <= 599 {
		return "r.status_code = ?", []any{n}
	}
	return "", nil
}

// logCondErrorSource 错误来源（error_source），白名单
func logCondErrorSource(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("error_source"))
	switch v {
	case app.ErrSourceUpstream, app.ErrSourcePlatform, app.ErrSourceNetwork:
		return "r.error_source = ?", []any{v}
	}
	return "", nil
}

// logCondProtocol 协议筛选（proto）：一个值同时匹配入站与出站
func logCondProtocol(r *http.Request) (string, []any) {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("proto")))
	if v == "" || len(v) > 16 {
		return "", nil
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
			return "", nil
		}
	}
	return "(r.protocol_in = ? OR r.protocol_out = ?)", []any{v, v}
}

// logCondStream 是否流式（stream=0/1）
func logCondStream(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("stream"))
	if v != "0" && v != "1" {
		return "", nil
	}
	return "r.stream = ?", []any{app.AtoiSafe(v)}
}

// logCondAttempt 尝试次数下限（attempt_min）：查看发生过换号/重试的记录
func logCondAttempt(r *http.Request) (string, []any) {
	n := app.AtoiSafe(r.URL.Query().Get("attempt_min"))
	if n < 1 {
		return "", nil
	}
	return "r.attempt_count >= ?", []any{n}
}

// logCondDiag 质量诊断筛选（diag）
//
//	trim      发生过上下文裁剪（trim_applied=1）
//	identity  发生过模型身份改写（model_identity_changed=1）
//	any       任一诊断字段异常，便于一次捞出所有「值得看一眼」的记录
func logCondDiag(r *http.Request) (string, []any) {
	switch strings.TrimSpace(r.URL.Query().Get("diag")) {
	case "trim":
		return "r.trim_applied = 1", nil
	case "identity":
		return "r.model_identity_changed = 1", nil
	case "any":
		return "(r.trim_applied = 1 OR r.model_identity_changed = 1 OR r.attempt_count >= 2)", nil
	}
	return "", nil
}
