// 管理端：从 docs/ 下的历史探测记录导入实测输入预算。
//
// 为什么要做成接口而不是让运维手跑 SQL：数据库账号只允许本机 socket，
// 外部命令行连不进来；而服务进程自己连着库，由它执行才落得进去。
package httpsrv

import (
	"encoding/json"
	"net/http"
)

// adminImportMeasuredBudget 扫描 docs/ 并写入 model_meta.input_budget_tokens
//
// 请求体 {"overwrite":true} 表示用实测值覆盖已有配置；缺省/ false 只填空值。
func (s *Server) adminImportMeasuredBudget(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	if s.App == nil || s.App.Cfg == nil {
		apiErr(w, "服务未初始化", 500)
		return
	}
	overwrite := false
	var body map[string]any
	if json.NewDecoder(r.Body).Decode(&body) == nil {
		if v, ok := body["overwrite"].(bool); ok {
			overwrite = v
		}
	}
	res := s.App.ImportMeasuredBudgets(s.App.Cfg.Root, overwrite)
	apiOK(w, res)
}
