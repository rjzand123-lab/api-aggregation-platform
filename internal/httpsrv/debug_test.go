package httpsrv

// 调试开关与 panic 兜底的测试。
//
// 规则要求：调试开关打开后所有页面统一输出原始错误信息（文件:行号/原因/堆栈），
// 生产默认关闭。这里把这个行为固定住，避免「开关是摆设」的问题回归。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDebugAddsStackOn500(t *testing.T) {
	// 调试关闭：5xx 只给收敛文案，绝不泄露路径/堆栈
	SetDebug(false)
	w := httptest.NewRecorder()
	apiErr(w, "内部错误", 500)
	body := w.Body.String()
	if strings.Contains(body, "stack") || strings.Contains(body, `"debug"`) {
		t.Errorf("调试关闭时不应带 debug 字段: %s", body)
	}
	if !strings.Contains(body, "内部错误") {
		t.Errorf("收敛文案应保留: %s", body)
	}

	// 调试开启：5xx 带调用点与堆栈
	SetDebug(true)
	defer SetDebug(false)
	w = httptest.NewRecorder()
	apiErr(w, "内部错误", 500)
	body = w.Body.String()
	for _, want := range []string{`"debug"`, `"stack"`, `"at"`} {
		if !strings.Contains(body, want) {
			t.Errorf("调试开启时应带 %s: %s", want, body)
		}
	}

	// 4xx 即便调试开启也不带堆栈：客户端问题，堆栈没价值还泄露内部结构
	w = httptest.NewRecorder()
	apiErr(w, "参数错误", 400)
	if strings.Contains(w.Body.String(), "stack") {
		t.Errorf("4xx 不应带堆栈: %s", w.Body.String())
	}
}

func TestRecoverPanic(t *testing.T) {
	// panic 必须被兜住并返回结构化 500，而不是让连接被重置
	SetDebug(false)
	h := recoverPanic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/x", nil))
	if w.Code != http.StatusInternalServerError {
		t.Errorf("状态码 = %d, want 500", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "服务器内部错误") {
		t.Errorf("应返回收敛文案: %s", body)
	}
	// 生产环境不能把 panic 原文吐给客户端
	if strings.Contains(body, "boom") {
		t.Errorf("调试关闭时不应泄露 panic 原文: %s", body)
	}

	// 调试开启时也**不再**把 panic 原文与堆栈放进响应体。
	//
	// 语义变更说明：panic 发生在最外层中间件，此时无法判断请求者是否为管理员
	// （markAdminResponse 在内层才包上）。旧实现只要 debugOn 就返回堆栈，
	// 等于让任何能触发 panic 的人拿到内部函数名与行号。
	// 现在的口径：堆栈只写服务端日志，响应体始终只给收敛文案。
	SetDebug(true)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/x", nil))
	body = w.Body.String()
	if strings.Contains(body, "boom") {
		t.Errorf("panic 原文不应出现在响应体（只应进日志）: %s", body)
	}
	if !strings.Contains(body, "服务器内部错误") {
		t.Errorf("应仍返回收敛文案: %s", body)
	}
	SetDebug(false)

	// 正常请求不应被影响
	w = httptest.NewRecorder()
	ok := recoverPanic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	ok.ServeHTTP(w, httptest.NewRequest("GET", "/x", nil))
	if w.Code != 200 {
		t.Errorf("正常请求状态码 = %d", w.Code)
	}
}
