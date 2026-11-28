// 管理端反代列表路由：反代源列表、网络状态、命名模式与协议项推导。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
	"strings"
)

// adminRelayList 反代渠道列表（源 + 账号标签）
func (s *Server) adminRelayList(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	relayProtocols := []string{"trae", "kiro", "workbuddy", "gemini-cli", "qoder", "qwen-code", "iflow", "doubao"}
	ph := make([]string, len(relayProtocols))
	args := make([]any, len(relayProtocols))
	for i, p := range relayProtocols {
		ph[i] = "?"
		args[i] = p
	}
	rows, err := s.App.DB.Query(
		`SELECT id, name, protocol, status, tier, base_url, models, priority, user_id
		 FROM api_sources WHERE protocol IN (`+strings.Join(ph, ",")+`) ORDER BY priority ASC, id ASC`, args...)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	// 状态缓存一次性读全：列表要按账号展示积分/签到，逐账号查库会放大成 N×M 次查询
	states := s.App.RelayStateAll()
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		// relay_status 只用来数「每协议启用了几个源」，不需要账号投影（省一次解密）
		if route == "relay_status" {
			list = append(list, map[string]any{
				"id":       appInt(row, "id"),
				"name":     strOf(row, "name"),
				"protocol": strOf(row, "protocol"),
				"status":   appInt(row, "status"),
				"models":   strOf(row, "models"),
			})
			continue
		}
		list = append(list, s.relaySourceItem(row, states))
	}
	if route == "relay_status" {
		// relay_status 的 items 是「协议自检行」，不是源列表！
		//
		// 前端 admin-relay-probe-render.js 每行读的是：
		//   id/name/note/credential/auth_kind/impl_files{total,present,missing}/
		//   sources{enabled,total}/models/probe
		// 早期把源列表直接塞进 items，字段全对不上，协议自检表显示
		// 「0 / 0 缺失」（表现为反代渠道页残缺）。源列表由 relay_sources 提供。
		apiOK(w, map[string]any{
			"items":   s.relayProtocolItems(list),
			"network": s.relayNetworkState(),
		})
		return
	}
	// relay_sources：PHP 侧契约是 items + total
	apiOK(w, map[string]any{"items": list, "total": len(list)})
}

// relayNetworkState 网络状态（对齐 PHP relay_network_state）
//
// 前端用它显示「出口是否在海外」的提示条，缺字段不影响列表渲染，
// 但必须给出一致的形状，避免前端读 undefined 报错。
func (s *Server) relayNetworkState() map[string]any {
	return map[string]any{
		"overseas": false,
		"checked":  0,
		"state":    "unknown",
	}
}

// ---------------------------------------------------------------- 命名模式（naming_settings 支撑）

// namingModeMeta 四种命名模式的文案（与 PHP settings.php 的 modes 字段逐字一致）
//
// 前端直接把这些字符串渲染给管理员看，措辞不同会让两套实现的界面不一致。
func namingModeMeta() map[string]any {
	return map[string]any{
		"english": map[string]any{
			"label": "档位英文（默认）",
			"note":  "调用必须以档位前缀开头（free/mid/high/paid）",
		},
		"english2": map[string]any{
			"label": "英文直白",
			"note":  "调用必须以档位前缀开头（free/standard/premium/paid）",
		},
		"chinese": map[string]any{
			"label": "中文档位",
			"note":  "调用必须以档位前缀开头（免费/中等/高级/付费）",
		},
		"family": map[string]any{
			"label": "模型族",
			"note":  "族名按模型自动生成；档位由密钥类型决定，同名跨档报错",
		},
	}
}

// namingExamples 各模式下前几个模型的实际 ID 示例（对齐 PHP naming_settings 的 examples）
//
// 取启用中的源、按 priority 排序，最多 4 个去重模型；
// 每个示例给出四种模式下的完整调用名，让管理员一眼看出改名后长什么样。
func (s *Server) namingExamples() []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT tier, models FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC`)
	if err != nil {
		return []map[string]any{}
	}
	// 四种模式各自的档位前缀（顺序：free/mid/high/paid 等）
	//
	// ⚠️ 这些是**模型名前缀**（管理员在客户端里填的模型 ID 前缀），
	// 属于对外接口契约。2026-11-27 展示名改成「初级/中级/高级/专享」时
	// 故意不改这里——改了会让存量客户端配好的模型名全部失配。
	// 本函数只是「改名后长什么样」的示例预览，必须与实际解析词表一致。
	prefixByMode := map[string][4]string{
		"english":  {"free", "mid", "high", "paid"},
		"english2": {"free", "standard", "premium", "paid"},
		"chinese":  {"免费", "中等", "高级", "付费"},
	}
	out := make([]map[string]any, 0, 4)
	seen := map[string]bool{}
	for _, row := range rows {
		var models []string
		if err := json.Unmarshal([]byte(strOf(row, "models")), &models); err != nil {
			continue
		}
		tier := appInt(row, "tier")
		if tier < 0 || tier > 3 {
			tier = 0
		}
		for _, m := range models {
			if m == "*" || m == "" || seen[m] {
				continue
			}
			seen[m] = true
			ids := map[string]any{}
			for mode, prefixes := range prefixByMode {
				ids[mode] = prefixes[tier] + "/" + m
			}
			// family 模式：族名/模型名
			ids["family"] = app.FamilyPrefixForModel(m) + "/" + m
			out = append(out, map[string]any{
				"model": m,
				"tier":  tier,
				"ids":   ids,
			})
			if len(out) >= 4 {
				return out
			}
		}
	}
	return out
}
