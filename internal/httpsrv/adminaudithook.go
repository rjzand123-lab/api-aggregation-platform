// 管理端审计。只保留操作类别、受控目标标识和执行状态。
package httpsrv

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/observability"
)

// adminAuditResp 包装写路由的响应，记状态码与 body 片段（拿错误原因用）
//
// 只缓冲前 adminAuditBodyCap 字节：错误响应的 message 就在开头，足够；
// 不缓冲 2KB 以上是为了响应体里可能有大块数据（如导出类接口）。
type adminAuditResp struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

// adminAuditBodyCap 响应体缓冲上限（字节）
const adminAuditBodyCap = 1024

// WriteHeader 记下状态码
func (a *adminAuditResp) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
	a.ResponseWriter.WriteHeader(code)
}

// Write 记下状态码（隐式 200）与前 1KB body
func (a *adminAuditResp) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	if a.body.Len() < adminAuditBodyCap {
		remain := adminAuditBodyCap - a.body.Len()
		if len(b) <= remain {
			a.body.Write(b)
		} else {
			a.body.Write(b[:remain])
		}
	}
	return a.ResponseWriter.Write(b)
}

// Unwrap 让 http.ResponseController（Flush/Hijack 等）能穿透包装
func (a *adminAuditResp) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// IsAdminResponse 保持「这是管理端响应」的标记（apiErr 据此附调试信息）
//
// markAdminResponse 包在更外层，但一旦被本包装器替换，isAdminWriter
// 会沿包装链查不到。显式透传这个标记，行为与未包装时一致。
func (a *adminAuditResp) IsAdminResponse() bool { return true }

var auditIdentifier = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,64}$")

// Only retain identifiers from bounded worker/config requests. Never copy a secret value.
func auditEntry(r *http.Request, sess *session, meta adminRoute, route string) app.AdminAuditEntry {
	typ, id := adminAuditTargetOf(r, route)
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		id = ""
	}
	if (meta.module == "plugins" || meta.module == "worker" || meta.module == "config") && r.Body != nil && r.ContentLength > 0 && r.ContentLength <= 65536 {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 65537))
		r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var b map[string]any
		if err == nil && json.Unmarshal(raw, &b) == nil {
			typ = meta.module
			if key, ok := b["key"].(string); ok && meta.module == "config" && auditIdentifier.MatchString(key) {
				id = key
			}
			if code, ok := b["code"].(string); ok && meta.module == "worker" && auditIdentifier.MatchString(code) {
				id = code
			}
			if n, ok := b["id"].(float64); ok && n > 0 && (meta.module == "worker" || meta.module == "plugins") {
				id = strconv.FormatInt(int64(n), 10)
			}
		}
	}
	e := app.AdminAuditEntry{Route: route, Method: r.Method, TargetType: typ, TargetID: id, ClientIP: clientIP(r), UserAgent: r.UserAgent(), RequestID: observability.RequestIDFrom(r.Context())}
	if sess != nil {
		e.AdminID = sess.UID
		e.AdminUsername = sess.Name
	}
	return e
}

func (s *Server) auditDenied(r *http.Request, sess *session, m adminRoute, name string) {
	if m.audit == "" {
		return
	}
	e := auditEntry(r, sess, m, name)
	e.ErrorMessage = "denied"
	s.App.WriteAdminAudit(e)
}

func (s *Server) auditAdminWrite(w http.ResponseWriter, r *http.Request, entry adminRoute, route string, sess *session) {
	if entry.ro && !entry.sensitive {
		entry.h(s, w, r, route, sess)
		return
	}
	e := auditEntry(r, sess, entry, route)
	// Append intent before critical side effects. Never mutate historical audit rows.
	if entry.critical {
		detail, _ := json.Marshal(map[string]string{"action": entry.audit, "status": "requested"})
		e.Detail = string(detail)
		e.Result = 2
		if err := s.App.WriteAdminAuditSync(e); err != nil {
			apiErr(w, "审计服务不可用，操作未执行", 503)
			return
		}
	}
	rec := &adminAuditResp{ResponseWriter: w}
	completed := false
	defer func() {
		status := "error"
		e.Result = 0
		if completed {
			e.Result, _ = adminAuditResultOf(rec)
			if e.Result == 1 {
				status = "ok"
			}
		}
		detail, _ := json.Marshal(map[string]string{"action": entry.audit, "status": status})
		e.Detail = string(detail)
		if err := s.App.WriteAdminAuditSync(e); err != nil && s != nil && s.App != nil && s.App.DB != nil {
			s.App.WriteAdminAudit(e)
		}
	}()
	entry.h(s, rec, r, route, sess)
	completed = true
}

// adminAuditResultOf 从响应记录器判「成功/失败」与错误文案
//
// 管理端接口的成功形状是 {"ok":true,...}，失败是 {"ok":false,"error":"..."}。
// 判 HTTP 状态码 + ok 字段：状态码 >= 400 或 ok=false 即失败。
func adminAuditResultOf(rec *adminAuditResp) (result int, errMsg string) {
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	if status >= 400 {
		return 0, trimErrText(rec.body.String())
	}
	// 200 也可能是业务失败（ok=false）：解出 error 字段
	var m map[string]any
	if err := json.Unmarshal(rec.body.Bytes(), &m); err == nil {
		if ok, _ := m["ok"].(bool); !ok {
			// m 没有 ok 字段时按成功处理（部分接口直接返回数据对象）
			if _, hasOK := m["ok"]; hasOK {
				return 0, trimErrText(strOf(m, "error"))
			}
		}
	}
	return 1, ""
}

// trimErrText 错误文案收敛到 255 字符内（admin_audit_logs.error_message 是 varchar(255)）
func trimErrText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// 统一脱敏：错误文案里可能带 Key/Token 形态的长串
	s = app.AuditMaskSecrets(s)
	if len(s) > 255 {
		s = s[:255]
	}
	return s
}

// adminAuditTargetOf 从 query 里找目标对象（id 类参数）
//
// 管理端写路由的入参两种形态：
//   - query：?route=user_toggle&id=12（老风格）
//   - body JSON：{"id":12}（新风格，但 query 仍然在 URL 上带 route）

//
// 先看 query（无需读 body，避免与 handler 抢读）；再在 detail 里找同名字段。

func adminAuditTargetOf(r *http.Request, route string) (targetType, targetID string) {
	targetType = app.AdminAuditTargetType(route)
	q := r.URL.Query()
	for _, k := range []string{"id", "uid", "user_id", "key_id", "source_id", "model_id",
		"order_id", "product_id", "ticket_id", "role_id", "admin_id", "batch_id", "grant_id"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			return targetType, clampTargetID(v)
		}
	}
	return targetType, ""
}

// clampTargetID 目标 id 截到 64 字符（admin_audit_logs.target_id 是 varchar(64)）
func clampTargetID(v string) string {
	if len(v) > 64 {
		return v[:64]
	}
	return v
}

// adminAuditDetailOf 从 query 构造「变更摘要」JSON：
//
// 只收几个可诊断的字段（route、id 类、以及少量开关），不落请求体原文——
// 写路由的 body 里可能有密码/密钥（如 user_reset_pass、settings 保存）。
// 真正的脱敏在白名单 + app.auditDetailClean 里再做一层。

//
// 这里读 body 要**恢复** r.Body：handler 还要读同一份 body。用 io 读满
// 再塞回（管理端 body 上限 64KB~MB，读一次的开销可接受）。

func adminAuditDetailOf(r *http.Request) string {
	m := map[string]any{}
	q := r.URL.Query()
	for _, k := range []string{"id", "uid", "user_id", "key_id", "source_id", "batch_id", "role_id"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			m[k] = clampTargetID(v)
		}
	}
	if route := strings.TrimSpace(q.Get("route")); route != "" {
		m["route"] = route
	}
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}
