// 管理端：从 docs/ 下的历史探测记录导入实测输入预算。
//
// 为什么要做成接口而不是让运维手跑 SQL：数据库账号只允许本机 socket，
// 外部命令行连不进来；而服务进程自己连着库，由它执行才落得进去。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminImportMeasuredBudget 扫描 docs/ 并写入 model_meta.input_budget_tokens
//
// 请求体 {"overwrite":true} 表示用实测值覆盖已有配置；缺省/ false 只填空值。
func (s *Server) adminImportMeasuredBudget(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	if s.App == nil || s.App.Cfg == nil {
		apiErr(w, "服务未初始化", 500)
		return
	}
	// 走全站统一的 decodeJSONBody（2026-12-09 审计修复 #22）：
	// 改前用 json.NewDecoder(r.Body) 直接解，绕过 MaxBytesReader 收口，
	// 请求体大小只受 nginx 的 client_max_body_size 约束（直连端口时没有）。
	// 解不出来不当致命错误：本接口的参数只有一个可选的 overwrite 布尔，
	// 前端偶尔发空 body（fetch 不带 body）时按「只填空值」执行是既定行为，
	// 这里保持，但超限的 413 语义与其它写路由一致。
	overwrite := false
	body, derr := decodeJSONBody(r)
	if derr != nil {
		// 只把「过大」当错误返回；JSON 不合法按无参处理（与改前一致，
		// 避免一个多余的尾逗号把整次导入挡掉，导入本身有幂等与覆盖开关）。
		if bodyDecodeCode(derr) == http.StatusRequestEntityTooLarge {
			apiErr(w, bodyDecodeMsg(derr), http.StatusRequestEntityTooLarge)
			return
		}
		body = nil
	}
	// 前端实际发的是 {overwrite: 1}（static/js/admin-settings-quality.js:95），
	// 不是布尔——用 BoolToIntVal 归一，否则「覆盖导入」按钮永远走成只填空值。
	if v, ok := body["overwrite"]; ok && v != nil {
		overwrite = app.BoolToIntVal(v) == 1
	}
	res := s.App.ImportMeasuredBudgets(s.App.Cfg.Root, overwrite)
	apiOK(w, res)
}
