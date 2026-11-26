// 管理端请求日志 · 筛选条件构造器集合
//
// 从 admin-logs-query.go 拆出（2026-11-26 日志筛选扩展后，logFilter 单函数
// 会突破 50 行硬上限）。每个 logCond* 函数只负责一个筛选维度：
// 命中返回 WHERE 片段 + 参数，未命中返回空串，由 logFilter 统一拼接。
//
// 安全要点（全部维度共用）：
//   - 一律参数绑定，绝不把外部输入拼进 SQL；
//   - 枚举类参数（错误来源/协议/流式/诊断）走白名单，非法值当"未筛选"忽略；
//   - 时间与状态码先按格式校验再落库，格式不对同样忽略，不报错打断列表。
package httpsrv

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// logCondModel 模型名模糊匹配（q）
// 转义 % _ 并按 ESCAPE '!' 声明，避免用户输入被当成通配符。
func logCondModel(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("q"))
	if v == "" {
		return "", nil
	}
	esc := strings.ReplaceAll(v, "!", "!!")
	esc = strings.ReplaceAll(esc, "%", "!%")
	esc = strings.ReplaceAll(esc, "_", "!_")
	return "r.model LIKE ? ESCAPE '!'", []any{"%" + esc + "%"}
}

// logCondStatus 成功/失败（status=0/1）
func logCondStatus(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("status"))
	if v != "0" && v != "1" {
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

// logCondTime 接收时间范围（from / to）
//
// 前端用 datetime-local 提交 `2026-11-26T09:00`，这里统一归一化成
// MySQL 的 `YYYY-MM-DD HH:MM:SS`。只认这一种形状，其余一律忽略——
// 宁可少一个筛选条件，也不把未经校验的字符串交给数据库。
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
//
// 接受 `YYYY-MM-DDTHH:MM`、`YYYY-MM-DD HH:MM`、`YYYY-MM-DD`，
// 以及带秒的写法。解析失败返回 ok=false（调用方据此跳过该条件）。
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
// 支持三种写法，覆盖绝大多数排查场景：
//
//	429       精确匹配
//	500-599   闭区间
//	5xx       整段（等价 500-599，1xx..5xx 均支持）
func logCondStatusCode(r *http.Request) (string, []any) {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("code")))
	if raw == "" {
		return "", nil
	}
	// 5xx 这类整段写法
	if len(raw) == 3 && raw[1:] == "xx" && raw[0] >= '1' && raw[0] <= '5' {
		base := int(raw[0]-'0') * 100
		return "r.status_code BETWEEN ? AND ?", []any{base, base + 99}
	}
	// 区间写法
	if i := strings.Index(raw, "-"); i > 0 {
		lo, err1 := strconv.Atoi(strings.TrimSpace(raw[:i]))
		hi, err2 := strconv.Atoi(strings.TrimSpace(raw[i+1:]))
		if err1 == nil && err2 == nil && lo >= 100 && hi <= 599 && lo <= hi {
			return "r.status_code BETWEEN ? AND ?", []any{lo, hi}
		}
		return "", nil
	}
	// 精确值
	if n, err := strconv.Atoi(raw); err == nil && n >= 100 && n <= 599 {
		return "r.status_code = ?", []any{n}
	}
	return "", nil
}

// logCondErrorSource 错误来源（error_source）
// 白名单：upstream / platform / network（见 app.ErrSource* 常量）。
func logCondErrorSource(r *http.Request) (string, []any) {
	v := strings.TrimSpace(r.URL.Query().Get("error_source"))
	switch v {
	case app.ErrSourceUpstream, app.ErrSourcePlatform, app.ErrSourceNetwork:
		return "r.error_source = ?", []any{v}
	}
	return "", nil
}

// logCondProtocol 协议筛选（proto）
//
// 一个输入框同时匹配入站与出站协议：`proto=workbuddy` 能同时捞出
// 「chat → workbuddy」与「workbuddy → chat」两类记录，排查协议转换最省事。
// 取值限小写字母/数字/连字符，避免拼接以外的注入面（此处本就参数绑定）。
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

// logCondAttempt 尝试次数下限（attempt_min）
//
// 排查「一次请求打了几次上游」时用：attempt_min=2 只看发生过换密钥/切换的记录。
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
