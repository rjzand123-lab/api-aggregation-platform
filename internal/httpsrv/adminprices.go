// 管理端费率路由：价格列表、保存、删除、计费开关、价格组。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminPrices 费率列表 / 保存 / 删除 / 计费开关
//
// 价格组相关接口（price_models / price_group_save / price_group_assign）
// 拆在 adminpricegroups.go，这里统一转发，保持「一个 route 一个入口」。
func (s *Server) adminPrices(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "price_models", "price_group_save", "price_group_assign":
		s.adminPriceGroups(w, r, route, sess)
		return
	}
	switch route {
	case "billing_switch":
		body, _ := decodeJSONBody(r)
		// 字段名必须是 enforce：前端 admin-prices.js 提交的是 { enforce: 0|1 }，
		// 早期读 billing_enforce 导致切换永远写回 0（后台点「开启拦截」实际没生效）。
		enforced := app.BoolToIntVal(body["enforce"])
		if _, ok := body["enforce"]; !ok {
			// 兼容旧客户端仍传 billing_enforce
			enforced = app.BoolToIntVal(body["billing_enforce"])
		}
		if err := s.App.SettingPut("billing_enforce", app.Itoa(enforced)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		apiOK(w, map[string]any{"billing_enforce": enforced})

	case "price_list":
		rows, _ := s.App.DB.Query(
			`SELECT id, source_id, model, input_price, output_price, cached_price,
			        input_price_offpeak, output_price_offpeak, cached_price_offpeak,
			        enabled, remark
			 FROM price_rules ORDER BY id ASC`)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":                   appInt(row, "id"),
				"source_id":            app.IntPtrOf(row, "source_id"),
				"model":                strOf(row, "model"),
				"input_price":          floatOfAny(row["input_price"]),
				"output_price":         floatOfAny(row["output_price"]),
				"cached_price":         floatOfAny(row["cached_price"]),
				"input_price_offpeak":  nullableFloatValue(row, "input_price_offpeak"),
				"output_price_offpeak": nullableFloatValue(row, "output_price_offpeak"),
				"cached_price_offpeak": nullableFloatValue(row, "cached_price_offpeak"),
				"enabled":              appInt(row, "enabled"),
				"remark":               strOf(row, "remark"),
			})
		}
		apiOK(w, map[string]any{
			"rules": list,
			"unit":  app.BillingTokensPerUnit,
			// 字段名必须是 enforce：前端 admin-prices.js 读 d.enforce 决定
			// 「拦截已开启/已关闭」按钮文案，用 billing_enforce 会让它永远显示已关闭。
			"enforce": s.App.SettingInt("billing_enforce", 0),
		})

	case "price_save":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "模型名不能为空", 400)
			return
		}
		input := floatOfAny(body["input_price"])
		output := floatOfAny(body["output_price"])
		cached := floatOfAny(body["cached_price"])
		// 录入校验：六项全部走 app.ValidatePriceInput（与 price_group_save 同一份）。
		// 早期这里只校验三项主价，谷价三项经 nullableFloatAny 原样入库，
		// 负单价会被 billing_part2 直接用于空闲时段计费 → 计费金额为负。
		if msg := app.ValidatePriceInput(body); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		var sourceID any
		if sid := appInt(body, "source_id"); sid > 0 {
			sourceID = sid
		}
		// WHERE 必须带 source 范围：price_rules 的主键是 id，source_id+model
		// 只是普通索引，同一 model 在全站组（source_id IS NULL）与各源组里
		// 可以各存一条。原来只按 model 匹配，会把「源专属价」和「全站价」
		// 一起改掉，并把 source_id 覆盖成当前值——那等于抹掉源专属价（资损）。
		// 口径与价格组接口一致（app.priceGroupScopeSQL）：全站组只动
		// source_id IS NULL 的行，源组只动该源的行。
		//
		// <=> 是 MySQL 的 NULL 安全等于：source_id 为 NULL（全站）时
		// `source_id = NULL` 恒不成立，必须用 <=> 才能匹配到全站那一条。
		affected, _, err := s.App.DB.Exec(
			`UPDATE price_rules SET source_id=?, input_price=?, output_price=?, cached_price=?,
			        input_price_offpeak=?, output_price_offpeak=?, cached_price_offpeak=?,
			        enabled=?, remark=?
			 WHERE model=? AND (source_id <=> ?)`,
			sourceID, input, output, cached,
			nullableFloatAny(body["input_price_offpeak"]),
			nullableFloatAny(body["output_price_offpeak"]),
			nullableFloatAny(body["cached_price_offpeak"]),
			// 最后两个参数：WHERE 的 model 与 source 范围（与 SET 里的 source_id 同值）
			app.BoolToIntVal(body["enabled"]), strOf(body, "remark"), model, sourceID)
		if err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		if affected == 0 {
			_, lastID, err := s.App.DB.Exec(
				`INSERT INTO price_rules
					(source_id, model, input_price, output_price, cached_price,
					 input_price_offpeak, output_price_offpeak, cached_price_offpeak, enabled, remark)
				 VALUES (?,?,?,?,?,?,?,?,?,?)`,
				sourceID, model, input, output, cached,
				nullableFloatAny(body["input_price_offpeak"]),
				nullableFloatAny(body["output_price_offpeak"]),
				nullableFloatAny(body["cached_price_offpeak"]),
				app.BoolToIntVal(body["enabled"]), strOf(body, "remark"))
			if err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
			apiOK(w, map[string]any{"id": lastID})
			return
		}
		apiOK(w, map[string]any{})

	case "price_delete":
		body, _ := decodeJSONBody(r)
		id := appInt(body, "id")
		affected, _, err := s.App.DB.Exec("DELETE FROM price_rules WHERE id = ?", id)
		if err != nil || affected == 0 {
			apiErr(w, "规则不存在", 400)
			return
		}
		apiOK(w, map[string]any{})
	}
}

// ---------------------------------------------------------------- 卡密
