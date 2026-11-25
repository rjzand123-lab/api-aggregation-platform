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
		next.ServeHTTP(w, r)
	})
}
