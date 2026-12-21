// 请求体上限与「内部错误对外收敛」的统一出口（2026-12-07 审查修复）。
//
// 从 httpjson.go 拆出（按职责：那里是「JSON 报文怎么成型」，这里是
// 「一次请求体最多能有多大」「内部错误对外说什么」两条安全口径）。
package httpsrv

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// 请求体上限分两档：已鉴权接口 8MB（兼容管理端批量导入），匿名入口 64KB。
// 超限必须显式回 413，不再静默截断；细节见知识库《请求体上限与会话空闲超时》。
const (
	maxBodyDefault   = 8 << 20
	maxBodyAnonymous = 64 << 10
)

// errBodyTooLarge 请求体超过上限（哨兵错误，调用方据此回 413 而不是 400）
var errBodyTooLarge = errors.New("请求体超过上限")

// bodyLimitFor 按路径/路由给出本次请求的请求体上限
func bodyLimitFor(r *http.Request) int64 {
	p := r.URL.Path
	// 安装向导：匿名可访问，参数只有一两百字节
	if p == "/install" || strings.HasPrefix(p, "/install/") {
		return maxBodyAnonymous
	}
	// 公开接口（首页源/模型清单、延迟令牌）：匿名，body 最多几百字节
	if p == "/api/public" {
		return maxBodyAnonymous
	}
	if strings.HasPrefix(p, "/api/v1/auth/") || strings.HasPrefix(p, "/api/v1/apps/") {
		return maxBodyAnonymous
	}
	if p == "/api/user" || p == "/api/admin" {
		switch r.URL.Query().Get("route") {
		// 登录/注册/CSRF：匿名入口，是爆破与内存耗尽的主要面
		case "login", "register", "register_status", "register_send", "csrf", "email_bind_send", "email_bind_verify",
			"password_reset_send", "password_reset_confirm":
			return maxBodyAnonymous
			// Trae 上传解析：显式放行到 maxCredUpload / maxModelsUpload，上限只认一处来源。
		case "trae_cred_parse":
			return maxCredUpload
		case "trae_models_import":
			return maxModelsUpload
		}
	}
	return maxBodyDefault
}

// bodyLimit 请求体上限中间件：统一套 MaxBytesReader，已知长度超限直接回 413。
// 未知长度由解码阶段返回 errBodyTooLarge 兜底。
func bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := bodyLimitFor(r)
		if r.ContentLength > limit {
			// /v1 是 OpenAI 兼容面：错误体必须是 {"error":{message,type,code}}
			// 形状（SDK 按它解析），不能套管理端/用户端的 {ok:false,error}。
			if strings.HasPrefix(r.URL.Path, "/v1") {
				clientAPIError(w, "请求体过大", http.StatusRequestEntityTooLarge, "request_too_large")
				return
			}
			apiErr(w, "请求体过大", http.StatusRequestEntityTooLarge)
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

// decodeAnonymousBody 匿名入口请求体解码：小上限 + 413；false 表示已写好响应。
func decodeAnonymousBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	body, err := decodeJSONBodyMax(r, maxBodyAnonymous)
	if err == nil {
		return body, true
	}
	apiErr(w, bodyDecodeMsg(err), bodyDecodeCode(err))
	return nil, false
}

// bodyDecodeCode 把请求体解码错误映射成对外状态码
//
// 只区分「过大（413）」与「不合法（400）」，其余底层错误（连接被断开、
// 临时 IO 错误）一并按 400 处理，绝不把 err.Error() 原样抛给调用方。
func bodyDecodeCode(err error) int {
	if errors.Is(err, errBodyTooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// bodyDecodeMsg 请求体解码错误的对外文案（固定两句，不含变量）
func bodyDecodeMsg(err error) string {
	if errors.Is(err, errBodyTooLarge) {
		return "请求体过大"
	}
	return "请求体必须是合法的 JSON"
}

// decodeJSONBody 解 JSON 请求体（默认上限 maxBodyDefault）
func decodeJSONBody(r *http.Request) (map[string]any, error) {
	return decodeJSONBodyMax(r, maxBodyDefault)
}

// decodeJSONBodyMax 解 JSON 请求体并在读取阶段强制上限
//
// 再套一层 MaxBytesReader 是纵深防御：中间件已按入口套过，但直接调用本函数的
// 单元测试/内部路径没有中间件。传 nil 作 ResponseWriter 只用它的硬上限与
// *http.MaxBytesError，不依赖「标记连接」这条副作用（对 nil 做类型断言不会 panic）。
func decodeJSONBodyMax(r *http.Request, limit int64) (map[string]any, error) {
	if r.Body == nil {
		return nil, errors.New("请求体为空")
	}
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, errBodyTooLarge
		}
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// serverErr 内部失败统一出口：对外固定文案、不含变量，原文只给 logErr 进日志。
func serverErr(w http.ResponseWriter, r *http.Request, scope, msg string, err error) {
	logErr(scope, r, msg, err)
	apiErr(w, msg, http.StatusInternalServerError)
}
