// 本文件由 server.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
)

func floatOfAny(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		f := 0.0
		dec := 0.1
		seenDot := false
		for _, c := range x {
			if c == '.' {
				seenDot = true
				continue
			}
			if c < '0' || c > '9' {
				continue
			}
			if seenDot {
				f += float64(c-'0') * dec
				dec /= 10
			} else {
				f = f*10 + float64(c-'0')
			}
		}
		return f
	}
	return 0
}

// securityHeaders 统一安全响应头（对齐 PHP common/bootstrap.php）
//
// 为什么必须显式设置：Go 不会自动加这些头，而浏览器对缺失 nosniff 的响应
// 会做 MIME 嗅探（可把上传的文本当脚本执行）；缺 X-Frame-Options 则可被
// 任意站点 iframe 嵌套做点击劫持。PHP 侧一直有这三项，Go 复刻时漏了。
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// 允许同源页面被 iframe 嵌套（与 X-Frame-Options: SAMEORIGIN 同义）。
		//
		// 2026-12-08：各页面 head 里原本有一条
		//   <meta http-equiv="Content-Security-Policy" content="frame-ancestors 'self'">
		// 而浏览器**忽略 <meta> 里传递的 frame-ancestors**，控制台因此一直刷
		// 「Content Security Policy 指令 'frame-ancestors' 通过 <meta> 元素
		// 传递时被忽略」。那条 meta 从来就没有生效过，只是噪音；真正生效的
		// 是上面这行 X-Frame-Options。现在把 meta 全部删掉，改由响应头给出
		// 同一条策略——语义不变，控制台干净。
		//
		// 只用 frame-ancestors 而不是整条 CSP：本项目的页面大量使用内联
		// <script>（主题回放、页面初始化），一刀切 default-src 会把它们
		// 全禁掉，那是另一个事故。
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")
		next.ServeHTTP(w, r)
	})
}
