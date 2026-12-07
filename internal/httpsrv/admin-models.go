// 管理端模型目录（model_catalog）路由：列表 / 显隐 / 能力字段保存。
//
// 从 adminsources.go 拆出（原 adminModels 单函数 253 行、文件 701 行，均超硬上限）。
// 列表主体又按职责再拆：渠道统计、价格统计、行构建各成一个函数，
// 主函数只负责分页与筛选编排。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"sort"
	"strings"
)

// adminModels 模型目录路由分发
func (s *Server) adminModels(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "models":
		s.adminModelsList(w, r)
	case "model_toggle":
		s.adminModelToggle(w, r)
	case "model_save":
		s.adminModelSave(w, r)
	}
}

// adminModelsList 模型目录列表（分页 + 搜索 + 状态/提示筛选 + 渠道与价格统计）
func (s *Server) adminModelsList(w http.ResponseWriter, r *http.Request) {
	// 契约对齐 PHP api/admin-routes/models.php：返回 items/total/page/size/summary。
	// 前端 admin-models.js 读 data.items 渲染表格、data.total/size 算页数、
	// data.summary 显示统计；早期返回 catalog/sources 且忽略分页参数，
	// 导致模型页分页与搜索失效、一次吐出全部 255 条。
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	size := app.AtoiSafe(r.URL.Query().Get("size"))
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status")) // all/1/0
	hint := strings.TrimSpace(r.URL.Query().Get("hint"))           // all/no_channel/no_price/unused
	if hint == "never_used" {
		hint = "unused"
	}

	rows, _ := s.App.DB.Query(
		`SELECT model_name, upstream_name, vendor, tags, status, is_free,
		        coding_ref, coding_manual, capabilities, context_len
		 FROM model_catalog ORDER BY model_name ASC`)

	channels, chEnabled := s.modelChannels()
	prices, srcPriceCnt := s.modelPriceStats()

	all := make([]map[string]any, 0, len(rows))
	summary := map[string]any{
		"total": 0, "visible": 0, "hidden": 0, "no_channel": 0, "no_price": 0,
	}
	sumTotal, sumVisible, sumHidden, sumNoCh, sumNoPrice := 0, 0, 0, 0, 0
	ql := strings.ToLower(q)
	for _, row := range rows {
		name := strOf(row, "model_name")
		ch := channels[name]
		if ch == nil {
			ch = []map[string]any{}
		}
		chCnt := len(ch)
		price, hasPrice := prices[name]
		spc := srcPriceCnt[name]

		sumTotal++
		if appInt(row, "status") == 1 {
			sumVisible++
		} else {
			sumHidden++
		}
		if chCnt == 0 {
			sumNoCh++
		}
		if !hasPrice && spc == 0 {
			sumNoPrice++
		}

		// 过滤（模型名按字面子串，等价 LIKE '%q%' 但 % _ 不当通配符）
		if ql != "" && !strings.Contains(strings.ToLower(name), ql) {
			continue
		}
		if statusFilter == "1" || statusFilter == "0" {
			if app.Itoa(appInt(row, "status")) != statusFilter {
				continue
			}
		}
		if hint == "no_channel" && chCnt != 0 {
			continue
		}
		if hint == "no_price" && (hasPrice || spc > 0) {
			continue
		}

		all = append(all, map[string]any{
			"model_name":            name,
			"vendor":                strOf(row, "vendor"),
			"upstream_name":         strOf(row, "upstream_name"),
			"status":                appInt(row, "status"),
			"is_free":               appInt(row, "is_free"),
			"coding_ref":            appInt(row, "coding_ref"),
			"tags":                  strOf(row, "tags"),
			"channel_count":         chCnt,
			"enabled_channel_count": chEnabled[name],
			"channels":              ch,
			"price":                 price,
			"source_price_count":    spc,
			"req30":                 0,
		})
	}

	// 排序：可见优先 → 渠道多优先 → 模型名升序（与 PHP usort 一致）
	sort.SliceStable(all, func(i, j int) bool {
		ai, aj := all[i], all[j]
		if ai["status"] != aj["status"] {
			return ai["status"].(int) > aj["status"].(int)
		}
		if ai["channel_count"] != aj["channel_count"] {
			return ai["channel_count"].(int) > aj["channel_count"].(int)
		}
		return ai["model_name"].(string) < aj["model_name"].(string)
	})

	total := len(all)
	pages := (total + size - 1) / size
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * size
	end := start + size
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	pageItems := all[start:end]

	apiOK(w, map[string]any{
		"items":   pageItems,
		"total":   total,
		"page":    page,
		"size":    size,
		"pages":   pages,
		"summary": summary,
	})
}
