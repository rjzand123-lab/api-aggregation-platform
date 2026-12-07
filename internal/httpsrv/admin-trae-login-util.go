// Trae 扫码登录 HTTP 层的纯工具函数：HTML 输出。
//
// 从 admin-trae-login.go 拆出（原文件 257 行，超过 240 行死线）。
// 拆分的依据是职责而不是行数：本文件里的函数都**不碰请求处理流程**，
// 只做「给定输入算出输出」的拼装，改动风险与影响面和 HTTP 处理器完全不同。
//
// 2026-12-07 审查修复：这里原有 publicBaseURL（按 X-Forwarded-Host 推导
// 「本站地址」）与 isPrivateHost（内网判定）。代码里回应的事实是——Trae 的
// 回调地址**固定为 127.0.0.1**（app.traeLoginCallbackURL），推导出来的
// 地址从未进入授权链接，是一个「看起来在决定跳转目标、实际没人用」的函数。
// 留着它的唯一效果是：以后任何人想「用上它」时，会把请求头带进跳转目标。
// 因此整条推导链被删除（app.TraeLoginStart 的 publicBase 参数一并去掉），
// 授权链接里不再存在任何取自请求头的地址。

package httpsrv

import (
	"html"
	"net/http"
)

// writeHTML 输出一段 HTML（回调页专用）
func writeHTML(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(body))
}

// traeLoginCallbackHTML 回调结果页（极简内联样式，不依赖任何静态资源）
//
// 为什么不用 JSON：这是浏览器直接打开的页面，用户需要一个能看懂的提示。
// 样式内联且不含外部请求——回调页不该再引入任何加载失败的可能。
func traeLoginCallbackHTML(ok bool, msg string) string {
	title := "授权失败"
	icon := "✕"
	color := "#e0685f"
	if ok {
		title = "授权成功"
		icon = "✓"
		color = "#4fd69a"
	}
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + title + ` - Trae 登录</title>
<style>
  body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;
    background:#0f1115;color:#e6e8eb;font:15px/1.6 -apple-system,"Segoe UI",sans-serif}
  .box{max-width:420px;padding:32px 28px;text-align:center;border-radius:14px;
    background:rgba(255,255,255,.05);border:1px solid rgba(255,255,255,.10);
    backdrop-filter:blur(12px);box-shadow:0 8px 32px rgba(0,0,0,.4)}
  .icon{font-size:42px;line-height:1;color:` + color + `;margin-bottom:14px}
  h1{font-size:18px;margin:0 0 10px;font-weight:600}
  p{margin:0;color:#9aa3ad;font-size:13.5px;word-break:break-all}
</style></head><body>
<div class="box">
  <div class="icon">` + icon + `</div>
  <h1>` + title + `</h1>
  <p>` + html.EscapeString(msg) + `</p>
  <p style="margin-top:16px">可以关闭本页，回到管理后台查看结果。</p>
</div></body></html>`
}
