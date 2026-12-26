// 阶段 7 T7.12：管理写操作审计钩子。
//
// 挂在哪：handleAdminAPI 在 CSRF 校验通过、准备调 entry.h 时，对**写路由**
// （ro=false）套一层响应记录器：执行后记一条 admin_audit_logs。读路由不记
// （只读操作不改变任何东西，落表只会淹没真正的写操作）。

//
// 为什么不记「被 RBAC/CSRF 拒掉」的请求：它们没到 handler，不算一次操作；
// 且 401/403/405 的请求量在越权尝试下会很大。T7.12 验收的「写路由成功/失败
// 均落一条」指 handler 执行后的结果（成功 → result=1，handler 内部报错 →
// result=0，见 adminaudit_result.go 的实现）。安全拒绝的留痕走登录尝试与

// 风控事件（app/riskevent.go）。
//
// 目标对象怎么来：从 query 与 body 白名单字段里找第一个命中的 id 键
// （id/user_id/key_id/...），填 target_id；target_type 按 route 前缀归类
// （app.AdminAuditTargetType）。找不到就留空——审计行仍写（谁、什么时候、

// 调了什么路由、结果如何），只是「对哪个对象」为空。

package httpsrv

import (
	"bytes"
	"encoding/json"
	"net/http"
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

// auditAdminWrite 执行写路由并落一条管理操作审计（handleAdminAPI 调用）
//
// 位置：所有前置校验（方法收口、CSRF）通过之后、handler 之前。
// 审计写失败不影响响应（app 层队列丢弃），也绝不让 handler panic 被吞。
func (s *Server) auditAdminWrite(w http.ResponseWriter, r *http.Request, entry adminRoute, route string, sess *session) {
	// 读路由不记（只读操作不改变任何东西）
	if entry.ro {
		entry.h(s, w, r, route, sess)
		return
	}
	rec := &adminAuditResp{ResponseWriter: w}
	// 取「目标对象」要在 handler 之前：handler 可能改写 query 或消费 body。
	targetType, targetID := adminAuditTargetOf(r, route)
	// 变更摘要：body 白名单字段（app.WriteAdminAudit 里再过一遍脱敏）
	detail := adminAuditDetailOf(r)
	// 调 handler（不 recover：panic 由外层 recoverPanic 处理，审计仍应在
	// 「已发请求」的事实上留痕——所以简单起见先记「已执行」再判结果）
	entry.h(s, rec, r, route, sess)
	result, errMsg := adminAuditResultOf(rec)
	s.recordAdminAudit(r, sess, route, targetType, targetID, result, errMsg, detail)
}

// recordAdminAudit 组装并投递一条管理操作审计（异步，不阻塞响应已发完的路径）
func (s *Server) recordAdminAudit(r *http.Request, sess *session, route, targetType, targetID string, result int, errMsg, detail string) {
	if s == nil || s.App == nil {
		return
	}
	adminID, adminName := 0, ""
	if sess != nil {
		adminID, adminName = sess.UID, sess.Name
	}
	s.App.WriteAdminAudit(app.AdminAuditEntry{
		AdminID:       adminID,
		AdminUsername: adminName,
		Route:         route,
		Method:        r.Method,
		TargetType:    targetType,
		TargetID:      targetID,
		Result:        result,
		ErrorMessage:  errMsg,
		ClientIP:      clientIP(r),
		UserAgent:     r.Header.Get("User-Agent"),
		RequestID:     observability.RequestIDFrom(r.Context()),
		Detail:        detail,
	})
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
