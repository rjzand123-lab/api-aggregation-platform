// 本文件由 admin-models.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
	"strings"
)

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
