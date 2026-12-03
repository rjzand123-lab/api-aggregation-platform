// 支付平台回调接口（免登录、公网可达）。
//
// 挂在 /api/public.php?route=pay_notify 而不是用户端：
//
//	用户端路由全部经过会话 + CSRF 校验，而回调是平台服务器直接 POST 过来的，
//	既没有 cookie 也没有 CSRF token。放进用户端只能靠 pub 例外，
//	而 pub 例外是给「登录/注册」这类真正的匿名入口用的，混进来会让人
//	误以为支付回调与登录同属一个信任级别。
//
// 安全要点（这是唯一一条不需要登录就能触发「加钱」的路径）：
//   - 不信任报文里的任何金额与状态，全部以服务端主动查单为准（见 app.HandlePayNotify）
//   - 验签失败/订单不存在/金额不符一律回非 success，平台会按 1/5/15/30 分… 重试
//   - 响应体必须是**纯文本 success**（文档明确：其他任何内容，包括 HTML/空/fail，
//     都会被判失败并重试）。因此这里不能用 apiOK/apiErr，它们会回 JSON
//   - 不回任何内部信息：失败只回 fail，原因只进服务端日志
package httpsrv

import (
	"io"
	"net/http"
	"strings"
)

// 回调响应体（平台按纯文本比对）
const (
	payNotifyOKBody   = "success"
	payNotifyFailBody = "fail"
)

// payNotify 处理平台支付成功回调
func (s *Server) payNotify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePayNotifyText(w, http.StatusMethodNotAllowed, payNotifyFailBody)
		return
	}
	// 平台请求体上限 64 KiB；这里同样限住，避免被超大 body 拖住
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writePayNotifyText(w, http.StatusBadRequest, payNotifyFailBody)
		return
	}
	if err := s.App.HandlePayNotify(body); err != nil {
		// 原因不写进响应：回调方是外部系统，多给一个字都是信息泄露
		writePayNotifyText(w, http.StatusBadRequest, payNotifyFailBody)
		return
	}
	writePayNotifyText(w, http.StatusOK, payNotifyOKBody)
}

// writePayNotifyText 纯文本响应（不能用 writeJSON：平台只认 "success"）
func writePayNotifyText(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	w.Write([]byte(body))
}

// payNotifyURL 拼出本单的回调地址
//
// 为什么从配置读站点地址而不是取 r.Host：
//
//	r.Host 来自请求头，是可伪造的。用它拼 notify_url 等于让攻击者决定
//	「支付平台把回调推到哪个域名」——若他能让平台推到自己的服务器，
//	就能拿到平台的回调报文（含签名），再原样转给我们重放。
//	因此只认 settings 里管理员配的 pay_notify_base，配了才传 notify_url，
//	没配就不传（此时依赖前端轮询 pay_status 兜底，功能不受影响）。
func (s *Server) payNotifyURL() string {
	base := strings.TrimRight(strings.TrimSpace(s.App.SettingGet("pay_notify_base", "")), "/")
	if base == "" {
		return ""
	}
	return base + "/api/public.php?route=pay_notify"
}
