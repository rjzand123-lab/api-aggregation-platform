// 逻辑错误探针的判定规则与启用条件。
//
// 与 debugprobe.go 配套：那边负责「包装 ResponseWriter 并嗅探响应体」，
// 这边负责「什么样的响应算可疑」与「什么时候启用探针」。
// 拆开是因为合起来超 200 行硬上限，且两者职责本来就不同（采集 vs 判定）。
package httpsrv

import (
	"net/http"
	"strings"
)

// logicSuspicion 判定响应是否「成功但有嫌疑」，返回原因与细节
func logicSuspicion(route string, doc map[string]any) (string, string) {
	// 1) ok=false 但状态码 200：业务失败伪装成成功
	if okv, has := doc["ok"]; has {
		if b, isBool := okv.(bool); isBool && !b {
			msg := "接口返回 ok=false 但状态码为 200（业务失败被当作成功）"
			if e, _ := doc["error"].(string); e != "" {
				return msg, "error=" + e
			}
			return msg, ""
		}
	}
	// 2) error / err 字段非空但状态码 200
	for _, k := range []string{"error", "err"} {
		if v, has := doc[k]; has && v != nil {
			if sv, isStr := v.(string); isStr && sv != "" {
				return "接口返回 200 但带 error 字段（前端可能读不到数据）", k + "=" + sv
			}
		}
	}

	// 3) 主数据字段为空（空结果）
	fields, known := emptyDataFields[route]
	if !known || len(fields) == 0 {
		return "", ""
	}
	// 数据可能平铺在根上，也可能包在 data 里（okBody 结构）
	scopes := []map[string]any{doc}
	if d, isMap := doc["data"].(map[string]any); isMap {
		scopes = append(scopes, d)
	}
	for _, f := range fields {
		for _, sc := range scopes {
			v, has := sc[f]
			if !has {
				continue
			}
			if isEmptyCollection(v) {
				return "接口返回 200 但「" + f + "」为空（功能可能没生效）",
					"route=" + route + " field=" + f
			}
			break
		}
	}
	return "", ""
}

// isEmptyCollection 判断是否空集合（空数组/空对象/nil）
//
// 注意 nil 也算：JSON 里 null 常意味着后端某步失败了但没报错。
func isEmptyCollection(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// debugProbeWrap 按需把 w 包成「逻辑错误探针」
//
// 启用条件（三者同时满足才包，避免正常流量有额外开销）：
//  1. 调试开关开启
//  2. 请求来自管理端（与 apiErr 的调试信息同口径：不给普通用户看内部结构）
//  3. 是接口请求（/api/ 前缀），静态资源不需要嗅探
func (s *Server) debugProbeWrap(w http.ResponseWriter, r *http.Request, route string) (http.ResponseWriter, func()) {
	if !DebugEnabled() {
		return w, func() {}
	}
	if !isAdminWriter(w) {
		return w, func() {}
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		return w, func() {}
	}
	l := &logicProbeBody{
		ResponseWriter: w,
		route:          route,
		screen:         screenFromPath(r),
		probeOn:        true,
		captureMax:     256 * 1024,
	}
	return l, func() { l.finish(s, r) }
}
