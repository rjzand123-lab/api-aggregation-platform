// 管理端 API 源路由分发。
//
// 从 adminsources.go 拆出（原文件 701 行、原 adminSources 函数 268 行，均超硬上限）。
// 逻辑本体按职责拆在：
//   - admin-sources-list.go：列表 + 启停 + 删除 + 克隆
//   - admin-sources-save.go：保存（含高级字段与模型能力元数据）
//   - admin-models.go：模型目录管理
//   - admin-source-test.go：连通性/余额/模型列表/思考/测速
//   - admin-source-util.go：通用小工具
package httpsrv

import "net/http"

// adminSources 源管理路由分发
func (s *Server) adminSources(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "sources":
		s.adminSourcesList(w, r)
	case "source_save":
		s.adminSourcesSave(w, r)
	case "source_toggle":
		s.adminSourcesToggle(w, r)
	case "source_delete":
		s.adminSourcesDelete(w, r)
	case "source_clone":
		s.adminSourcesClone(w, r)
	}
}
