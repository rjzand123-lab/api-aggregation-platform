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

// 请求体上限。改前是 decodeJSONBody 里一处未命名的 io.LimitReader(64<<20)：
// 上限没有名字、没有按入口分档，而且**超限是静默截断**——截断后的 JSON 必然
// 解析失败，调用方只看到「请求体必须是合法的 JSON」，既看不出真实原因，
// 也没有可观测性。
//
// 两档按「谁在发」划分：
//   - maxBodyDefault：已鉴权接口（聊天 / 管理端 / 用户端），8MB（审查 07 🟡17
//     要求从 64MB 收敛；管理端有批量导入 JSON 的场景，1MB 会误伤，取 8MB）。
//   - maxBodyAnonymous：匿名入口（登录 / 注册 / CSRF / 安装向导 / 公开接口），
//     body 只有几十字节的账号密码，64KB 足够。匿名请求不该能拿大 body 占内存
//     ——nginx 的 client_max_body_size 50m 只是外部兜底，直连端口或换反代时不存在。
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
	if strings.HasPrefix(p, "/api/v1/auth/") || p == "/api/v1/apps/self.php" {
		return maxBodyAnonymous
	}
	if p == "/api/user" || p == "/api/admin" {
		switch r.URL.Query().Get("route") {
		// 登录/注册/CSRF：匿名入口，是爆破与内存耗尽的主要面
		case "login", "register", "register_status", "csrf":
			return maxBodyAnonymous
		// Trae 上传解析：复用 readUploadOrRaw 自己的两个上限（adminextra.go 的
		// maxCredUpload / maxModelsUpload）。这里必须显式放行，否则中间件会先把
		// 8MB 默认上限套上，让「64MB 的 state.vscdb / models.json 导入」被 413 拒绝
		// ——那是本次收口唯一会误伤既有功能的地方，上限只认一处来源。
		case "trae_cred_parse":
			return maxCredUpload
		case "trae_models_import":
			return maxModelsUpload
		}
	}
	return maxBodyDefault
}

// bodyLimit 请求体上限中间件（挂在根 handler 上，覆盖所有入口）
//
// 为什么放在中间件而不是只改各个 handler：全仓有 100+ 处 decodeJSONBody 调用，
// 逐个改既放大 diff 又必然漏。这里用 http.MaxBytesReader 统一给 Body 套上限
// （超限时它还会告诉 ResponseWriter 关连接），并在 Content-Length 已知且超限时
// **直接回 413**——正常客户端（浏览器 fetch / SDK）都会带长度，这一条就覆盖了
// 全部入口。长度未知（chunked）的情况由解码阶段返回 errBodyTooLarge 兜底。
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

// decodeAnonymousBody 匿名入口（登录 / 注册 / CSRF）的请求体解码：小上限 + 413。
//
// 返回 (body, true) 表示解析成功；false 表示**已写好响应**，调用方直接 return。
// 超限回 413 而不是 400：HTTP 语义上「请求体太大」是 413，网关/监控据此区分
// 「客户端在灌 body」与「参数写错了」。文案都是固定文案，不含驱动错误。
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

// serverErr 内部失败的统一出口：对外固定文案，原文只进日志（2026-12-07 审查修复）。
//
// 改前的普遍写法是 apiErr(w, "保存失败："+err.Error(), 500)：数据库驱动错误
// （"Error 1054 (42S22): Unknown column …"、库名/账号/SQL 片段）会原样送到
// 调用方。用户/管理员看到的是内部结构，攻击者看到的是可用的侦察信息。
//
// 口径：msg 必须是**我们能对用户说的话**（"保存失败，请稍后重试"这类），
// 绝不包含变量；err 只给 logErr。5xx 是否附调试详情由 apiErr 决定
// （仅管理端 + 调试开关，详情落在 debug.log）。
func serverErr(w http.ResponseWriter, r *http.Request, scope, msg string, err error) {
	logErr(scope, r, msg, err)
	apiErr(w, msg, http.StatusInternalServerError)
}