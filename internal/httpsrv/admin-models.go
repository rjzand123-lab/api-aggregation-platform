// 管理端模型目录（model_catalog）路由：列表 / 显隐 / 能力字段保存。
//
// 从 adminsources.go 拆出（原 adminModels 单函数 253 行、文件 701 行，均超硬上限）。
// 列表主体又按职责再拆：渠道统计、价格统计、行构建各成一个函数，
// 主函数只负责分页与筛选编排。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

// adminModels 模型目录路由分发
//
// 兼容期说明：model_catalog 仍是公共模型主表（可见性/标签/价格来源），本文件行为不变；
// 阶段 3 新增的 model_definitions/model_versions/upstream_models/model_price_versions 由
// admin-modelcenter.go 路由管理，通过 model_catalog.model_name ↔ 公共模型名的约定对应。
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

// ---- 合并自 admin-models_part2.go ----

// 本文件由 admin-models.go 按职责拆分而来（原文件超 200 行硬上限）。

// modelChannels 渠道统计：每个模型被哪些启用/停用的源收录
//
// 排序对齐 PHP model-catalog-stats.php:100（priority ASC, id ASC）：
// 早期这里是 status DESC 优先，模型管理页的「渠道」列会按启用状态两段排，
// 与源列表、与 PHP 原版都不一致，看起来像乱序。
func (s *Server) modelChannels() (map[string][]map[string]any, map[string]int) {
	channels := map[string][]map[string]any{}
	chEnabled := map[string]int{}
	if srcRows, err := s.App.DB.Query(
		`SELECT id, name, tier, models, status FROM api_sources ORDER BY priority ASC, id ASC`); err == nil {
		for _, sr := range srcRows {
			var ms []string
			if json.Unmarshal([]byte(strOf(sr, "models")), &ms) != nil {
				continue
			}
			st := appInt(sr, "status")
			for _, m := range ms {
				if m == "*" || m == "" {
					continue
				}
				channels[m] = append(channels[m], map[string]any{
					"id": appInt(sr, "id"), "name": strOf(sr, "name"),
					"tier": appInt(sr, "tier"), "status": st,
				})
				if st == 1 {
					chEnabled[m]++
				}
			}
		}
	}
	return channels, chEnabled
}

// modelPriceStats 价格统计：全站精确模型价 + 各模型的源级专属价数量
func (s *Server) modelPriceStats() (map[string]any, map[string]int) {
	// 价格：全站精确模型价（source_id IS NULL）
	prices := map[string]any{}
	if prRows, err := s.App.DB.Query(
		`SELECT model, input_price, output_price, cached_price
	 FROM price_rules WHERE source_id IS NULL`); err == nil {
		for _, pr := range prRows {
			prices[strOf(pr, "model")] = map[string]any{
				"input_price":  floatOfAny(pr["input_price"]),
				"output_price": floatOfAny(pr["output_price"]),
				"cached_price": floatOfAny(pr["cached_price"]),
			}
		}
	}
	// 源级专属价数量
	srcPriceCnt := map[string]int{}
	if spRows, err := s.App.DB.Query(
		`SELECT model, COUNT(*) c FROM price_rules WHERE source_id IS NOT NULL GROUP BY model`); err == nil {
		for _, sp := range spRows {
			srcPriceCnt[strOf(sp, "model")] = intOfAny(sp, "c")
		}
	}
	return prices, srcPriceCnt
}

// adminModelToggle 模型显隐开关（目录无该行时补一行）
func (s *Server) adminModelToggle(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	name := strings.TrimSpace(strOf(body, "model_name"))
	status := app.BoolToIntVal(body["status"])
	if name == "" {
		apiErr(w, "模型名不能为空", 400)
		return
	}
	affected, _, err := s.App.DB.Exec(
		"UPDATE model_catalog SET status = ? WHERE model_name = ?", status, name)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		// 目录里没有该模型时补一行（首次显隐操作）
		s.App.DB.Exec(
			"INSERT INTO model_catalog (model_name, status) VALUES (?,?)", name, status)
	}
	// 新增的目录行会让 ModelCatalogLabels 多出一条（capabilities 为空，
	// 于是 is_free/coding_ref 等按 0 覆盖 model_meta 的原值），
	// 进而改变 ModelMetaAll 的结果 → 必须一并失效
	s.App.ModelMetaInvalidate()
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{"status": status})

}

// adminModelSave 保存模型能力字段（免费标记/编码倍率/能力 JSON）
func (s *Server) adminModelSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	name := strings.TrimSpace(strOf(body, "model_name"))
	if name == "" {
		apiErr(w, "模型名不能为空", 400)
		return
	}
	isFree := app.BoolToIntVal(body["is_free"])
	codingRef := appInt(body, "coding_ref")
	if codingRef < 0 {
		codingRef = 0
	}
	if codingRef > 100 {
		codingRef = 100
	}
	manual := app.BoolToIntVal(body["coding_manual"])
	// capabilities JSON：vision/coding
	caps := map[string]any{}
	if v, ok := body["capabilities"]; ok {
		if m, ok := v.(map[string]any); ok {
			caps = m
		} else if s2, ok := v.(string); ok && s2 != "" {
			json.Unmarshal([]byte(s2), &caps)
		}
	}
	capsJSON, _ := json.Marshal(caps)
	affected, _, err := s.App.DB.Exec(
		`UPDATE model_catalog SET is_free=?, coding_ref=?, coding_manual=?, capabilities=?
		 WHERE model_name=?`,
		isFree, codingRef, manual, string(capsJSON), name)
	if err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	if affected == 0 {
		s.App.DB.Exec(
			`INSERT INTO model_catalog (model_name, is_free, coding_ref, coding_manual, capabilities, status)
			 VALUES (?,?,?,?,?,1)`, name, isFree, codingRef, manual, string(capsJSON))
	}
	// is_free / coding_ref / coding_manual / capabilities 会覆盖 model_meta 的同名列
	// （见 modelmeta.go 的 loadModelMetaAll），Redis 层又是永久的 → 必须失效
	s.App.ModelMetaInvalidate()
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{})
}
