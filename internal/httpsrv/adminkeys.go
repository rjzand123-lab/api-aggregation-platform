// 管理端密钥路由：按 route 分发到各分支实现。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）；2026-12-07 再次拆分：
// 原 adminKeys 一个函数 211 行，同时是「HTTP 路由分发」与「五套独立写库逻辑」。
// 现在本文件只保留路由分发，实现分别在 adminkeys_list.go（列表读）
// 与 adminkeys_actions.go（建/删/改/开关，全部写库 + 清 keys 缓存）。
package httpsrv

import (
	"net/http"
)

// adminKeys 密钥管理
func (s *Server) adminKeys(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "keys":
		s.adminKeysList(w, r)
	case "key_create":
		s.adminKeysCreate(w, r)
	case "key_toggle", "key_ds_toggle", "key_rep_toggle", "key_prefer_toggle":
		s.adminKeysToggle(w, r, route)
	case "key_delete":
		s.adminKeysDelete(w, r)
	case "key_type_update":
		s.adminKeysTypeUpdate(w, r)
	case "key_limit_update":
		s.adminKeyLimitUpdate(w, r)
	case "key_batch":
		s.adminKeyBatch(w, r)
	}
}
