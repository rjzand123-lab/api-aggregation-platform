// 上游密钥/反代账号启停的后台接口。
//
// 路由：source_key_list / source_key_toggle / source_keys_toggle_all
//
// 与 adminkeys.go 的 key_toggle 区分：那个是客户端密钥（client_keys），
// 本文件是上游密钥（source_keys）。两者的 id 空间也不同，混用会禁错对象。
package httpsrv

import (
	"net/http"
)

// adminSourceKeyManage 三个密钥管理路由的统一入口
//
// 合并成一个函数是为了让路由表只多一个 case——
// 分发 switch 已经很长，每个新功能各占一个 case 会持续膨胀。
func (s *Server) adminSourceKeyManage(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "source_key_list":
		s.adminSourceKeyList(w, r)
	case "source_key_toggle":
		s.adminSourceKeyToggle(w, r)
	case "source_keys_toggle_all":
		s.adminSourceKeysToggleAll(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminSourceKeyList 列出某源全部密钥（含已禁用的）
//
// 管理端必须能看到被禁用的密钥才能重新启用，所以不能用
// SourceKeysEnabled（那个只回启用中的）。
//
// **不返回密钥明文**：只回状态与统计，凭据不出库。
func (s *Server) adminSourceKeyList(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "请指定源", 400)
		return
	}
	keys := s.App.SourceKeyRows(sourceID)
	onN := 0
	for _, k := range keys {
		if intOfAny(k, "enabled") == 1 {
			onN++
		}
	}
	apiOK(w, map[string]any{
		"keys":    keys,
		"total":   len(keys),
		"enabled": onN,
		"off":     len(keys) - onN,
	})
}

// adminSourceKeyToggle 启用/禁用单把上游密钥
//
// body: { id, enabled }
//
// enabled 必须是显式布尔：不接受「缺省即取反」——并发点击或重放时
// 「取反」会得到不可预期的结果（点两次等于没点，看起来像 bug）。
func (s *Server) adminSourceKeyToggle(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "id")
	if id <= 0 {
		apiErr(w, "请指定密钥", 400)
		return
	}
	v, ok := body["enabled"].(bool)
	if !ok {
		apiErr(w, "enabled 必须显式传 true/false", 400)
		return
	}
	n, err := s.App.SetSourceKeyEnabled(id, v)
	if err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"id": id, "enabled": v, "changed": n})
}

// adminSourceKeysToggleAll 一键启停某源下全部密钥
//
// body: { source_id, enabled }
//
// 用途：整个反代渠道临时下线（比如账号集体被限流），
// 或恢复。比逐个点快，也避免漏掉几把。
func (s *Server) adminSourceKeysToggleAll(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "请指定源", 400)
		return
	}
	v, ok := body["enabled"].(bool)
	if !ok {
		apiErr(w, "enabled 必须显式传 true/false", 400)
		return
	}
	n, err := s.App.SetSourceKeysEnabledBySource(sourceID, v)
	if err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"source_id": sourceID, "enabled": v, "changed": n})
}
