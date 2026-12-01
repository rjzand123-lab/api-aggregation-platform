// 管理端：从 docs/ 下的历史探测记录导入实测输入预算。
//
// 为什么要做成接口而不是让运维手跑 SQL：数据库账号只允许本机 socket，
// 外部命令行连不进来；而服务进程自己连着库，由它执行才落得进去。
package httpsrv

import "net/http"

// adminImportMeasuredBudget 扫描 docs/ 并写入 model_meta.input_budget_tokens
func (s *Server) adminImportMeasuredBudget(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	if s.App == nil || s.App.Cfg == nil {
		apiErr(w, "服务未初始化", 500)
		return
	}
	res := s.App.ImportMeasuredBudgets(s.App.Cfg.Root)
	apiOK(w, res)
}
