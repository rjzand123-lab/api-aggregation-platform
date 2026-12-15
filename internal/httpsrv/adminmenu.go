// 管理端菜单自定义：GET 读配置、POST 存配置（均落 settings 表，键 admin_menu_layout）。
//
// 配置只影响「侧栏怎么排列」，不改变任何路由与权限：
// 菜单项来自 sidebar-data.js 的固定清单，这里只记录顺序与分组归属。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"
)

// menuLayoutKey settings 表里的配置键
const menuLayoutKey = "admin_menu_layout"

// 菜单配置的大小上限：18 个入口 + 若干组标题，留足余量仍远小于此值。
// 上限的作用是挡住「把整张表当 KV 塞进来」的误用与超大请求。
const menuLayoutMaxBytes = 8 * 1024

// menuItem 一个菜单项的分组与排序
type menuItem struct {
	Href   string `json:"href"`   // 例如 dashboard.html，与 sidebar-data.js 一致
	Group  string `json:"group"`  // 原分组标题，例如 内容与安全
	Folded bool   `json:"folded"` // 该组默认是否收起（组内任一项标记即生效）
	// Rare 是否收进「不常用」收纳区。只影响渲染位置：取消后按 Group 原样回到原分组，
	// 因此勾选/取消都不需要重新选分组（2026-12-15）。
	Rare bool `json:"rare"`
}

// menuLayout GET 返回当前配置：配置、可用菜单项清单、默认分组。
// 清单由前端固定文案给出，这里只回配置，缺失时回空对象（前端按默认渲染）。
func (s *Server) adminMenuLayoutGet(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	raw := s.App.SettingGet(menuLayoutKey, "")
	out := map[string]any{"layout": []menuItem{}, "raw": raw}
	if raw != "" {
		var items []menuItem
		if err := json.Unmarshal([]byte(raw), &items); err == nil {
			out["layout"] = items
		}
		// 解析失败不报错：配置坏了就按默认渲染，别把后台菜单整块弄没
	}
	apiOK(w, out)
}

// menuLayoutPOST 保存配置。整体替换，不做增量合并——前端每次提交完整列表。
func (s *Server) adminMenuLayoutSet(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	body, err := decodeJSONBodyMax(r, menuLayoutMaxBytes)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	rawItems, ok := body["layout"]
	if !ok {
		apiErr(w, "缺少 layout", 400)
		return
	}
	list, ok := rawItems.([]any)
	if !ok {
		apiErr(w, "layout 必须是数组", 400)
		return
	}
	if len(list) > 200 {
		apiErr(w, "菜单项过多", 400)
		return
	}

	items := make([]menuItem, 0, len(list))
	seen := map[string]bool{}
	for _, v := range list {
		m, ok := v.(map[string]any)
		if !ok {
			apiErr(w, "layout 的每一项必须是对象", 400)
			return
		}
		href := strings.TrimSpace(strOfAny(m, "href"))
		group := strings.TrimSpace(strOfAny(m, "group"))
		// href 只允许「文件名.html」这种形态：不接受斜杠、协议、..
		// 它最终只用于和固定清单比对，但先挡掉畸形值，免得脏数据写进库。
		if href == "" || len(href) > 64 || strings.ContainsAny(href, "/\\:<>\"' ") {
			apiErr(w, "菜单项地址不合法："+href, 400)
			return
		}
		if group == "" || len([]rune(group)) > 12 {
			apiErr(w, "分组名不合法："+group, 400)
			return
		}
		if seen[href] {
			apiErr(w, "菜单项重复："+href, 400)
			return
		}
		seen[href] = true
		items = append(items, menuItem{
			Href:   href,
			Group:  group,
			Folded: boolOfAny(m, "folded"),
			Rare:   boolOfAny(m, "rare"),
		})
	}

	buf, err := json.Marshal(items)
	if err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	if err := s.App.SettingPut(menuLayoutKey, string(buf)); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"saved": len(items)})
}

// strOfAny 取字符串字段，缺失或类型不符时回空串
func strOfAny(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// boolOfAny 取布尔字段，缺失时回 false
func boolOfAny(m map[string]any, key string) bool {
	if v, ok := m[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

func init() {
	registerAdminRoutes(map[string]adminRoute{
		"menu_layout":     {h: (*Server).adminMenuLayoutGet, ro: true},
		"menu_layout_set": {h: (*Server).adminMenuLayoutSet},
	})
}
