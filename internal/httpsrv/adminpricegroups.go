// 管理端：费率「价格组」——同价模型折叠成一组后批量改价/勾选模型。
//
// 设计取舍（为什么不新增 price_groups 表）：计费函数 BillingPrice 只按
// price_rules.model 单列查价，一个价位写成 N 条同价记录，计费结果与
// 「模型→定价表」完全等价。因此这里只在**管理界面层**做分组，
// 不动表结构、不动计费，风险最低；以后要真正拆表也有迁移基础。
//
// 分组口径必须与前端 admin-prices-groups.js 的 keyOf 完全一致：
// 范围(全站/某源) + 输入/输出/缓存价 + 峰谷三项 + 启用状态。
// 少算任何一项都会把不同价位的规则并进同一组，改价时静默改掉别的模型的钱。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// PriceGroupScope 分组的范围标识：全站 or 某个源
func priceGroupScope(sourceID any) string {
	if sourceID == nil {
		return "global"
	}
	return "src"
}

// adminPriceGroups 价格组相关接口
func (s *Server) adminPriceGroups(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "price_models":
		// 可勾选的模型清单。三种来源必须分开返回，不能混成一个扁平数组
		// （2026-11-22 用户反馈：搜 deeps 出现一大堆"没见过的模型 ID"，
		//  其中很多来自已停用的源、甚至是目录里的垃圾条目）：
		//
		//   sources  每个**上游源**的模型（真名 + 别名 + 源启用状态）
		//            ← 这是配价的主视角：模型归属哪个源一目了然
		//   catalog  目录里但**没有任何启用源支持**的模型
		//            ← 单独给前端标注"无可用源"，默认不显示
		//
		// 关键：sources 里保留**停用源**（标 status=0）。
		// 用户明确要求"能自己选择启用和未启用"——停用源上的模型可能即将启用，
		// 或者只是想先把价配好。但前端必须能区分，否则就成了
		// "源都关了还列一堆模型"的困惑。
		type srcModel struct {
			Model string `json:"model"`
			Alias string `json:"alias"`
		}
		type srcEntry struct {
			ID     int        `json:"id"`
			Name   string     `json:"name"`
			Status int        `json:"status"` // 1=启用 0=停用
			Models []srcModel `json:"models"`
		}

		// 1) 逐个源展开（含停用源，启用源排前面）
		sources := make([]srcEntry, 0, 32)
		byName := map[string]bool{} // 被任何源声明过的模型名
		if rows, err := s.App.DB.Query(
			`SELECT id, name, status, models, model_aliases FROM api_sources
			 ORDER BY status DESC, priority ASC, id ASC`); err == nil {
			for _, row := range rows {
				list := jsonStrings(strOf(row, "models"))
				if len(list) == 0 {
					continue
				}
				ent := srcEntry{
					ID:     intOfAny(row, "id"),
					Name:   strOf(row, "name"),
					Status: intOfAny(row, "status"),
					Models: make([]srcModel, 0, len(list)),
				}
				for _, m := range list {
					if m == "*" || m == "" {
						continue
					}
					byName[m] = true
					ent.Models = append(ent.Models, srcModel{
						Model: m,
						Alias: app.SourceModelAliasOf(row, m),
					})
				}
				if len(ent.Models) > 0 {
					sources = append(sources, ent)
				}
			}
		}

		// 2) 目录：只取"没有任何源支持"的部分，供前端按需展示。
		//    这些模型配了价也不会被路由到（没有源能跑），所以默认折叠。
		orphan := make([]string, 0, 256)
		if rows, err := s.App.DB.Query(
			"SELECT model_name FROM model_catalog ORDER BY model_name ASC"); err == nil {
			for _, row := range rows {
				n := strOf(row, "model_name")
				if n == "" || byName[n] {
					continue
				}
				orphan = append(orphan, n)
			}
		}

		// 3) 扁平名集合（向后兼容：老调用方 / 已配价但源已下线的模型）
		names := make([]string, 0, len(byName)+len(orphan))
		seen := map[string]bool{}
		for _, src := range sources {
			for _, m := range src.Models {
				if !seen[m.Model] {
					seen[m.Model] = true
					names = append(names, m.Model)
				}
			}
		}
		for _, n := range orphan {
			if !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}

		apiOK(w, map[string]any{
			"models":  names,  // 全量（含孤儿），兼容旧逻辑
			"catalog": orphan, // 仅有目录、无源支持的
			"sources": sources,
		})

	case "price_group_save":
		// 一组同价规则：改价 + 可选「整组勾选的模型集合」
		//
		// 语义（关键）：group 里传进来的 modelIds 是**该组当前应包含的全部模型**。
		// 与旧 group 的模型集合做差集：
		//   新加入的模型 → 若它原本挂在别的价位上，改到本价位（UPSERT）
		//   被去掉的模型 → 删除它在**本组范围**内的规则（回到「无规则/默认价」）
		// 只动本组范围（全站组只动全站规则、源组只动该源规则），
		// 绝不跨范围删规则，避免「改一下全站价把某源的专属价删了」。
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		var sourceID any
		if sid := appInt(body, "source_id"); sid > 0 {
			sourceID = sid
		}
		if err := app.ValidatePriceInput(body); err != "" {
			apiErr(w, err, 400)
			return
		}
		models := toStringList(body["models"])
		// 整组删除：显式 delete_all=1 才走清空语义（且只清本组范围的这些模型），
		// 避免「误把 models 传空」被当成「删光整组」这种破坏性默认行为。
		if boolToIntVal(body["delete_all"]) == 1 {
			if err := s.App.PriceGroupDelete(sourceID, models); err != "" {
				apiErr(w, err, 400)
				return
			}
			apiOK(w, map[string]any{"deleted": len(models)})
			return
		}
		if len(models) == 0 {
			apiErr(w, "至少要勾选一个模型（不需要这组价格就删掉整组）", 400)
			return
		}
		if err := s.App.PriceGroupSave(sourceID, models,
			floatOfAny(body["input_price"]), floatOfAny(body["output_price"]),
			floatOfAny(body["cached_price"]),
			nullableFloatAny(body["input_price_offpeak"]),
			nullableFloatAny(body["output_price_offpeak"]),
			nullableFloatAny(body["cached_price_offpeak"]),
			boolToIntVal(body["enabled"]), strOf(body, "remark")); err != "" {
			apiErr(w, err, 400)
			return
		}
		apiOK(w, map[string]any{"count": len(models)})

	case "price_group_assign":
		// 把一批模型挂到另一组的价格上（「套用已有定价」）
		//
		// 这是「同价模型太多，不想一个一个填」的主入口：用户在一组里勾完模型，
		// 选「套用到另一组」，就整体复制那一组的价格。
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		models := toStringList(body["models"])
		if len(models) == 0 {
			apiErr(w, "至少选择一个模型", 400)
			return
		}
		var sourceID any
		if sid := appInt(body, "source_id"); sid > 0 {
			sourceID = sid
		}
		if err := s.App.PriceGroupAssign(sourceID, models, appInt(body, "from_rule_id")); err != "" {
			apiErr(w, err, 400)
			return
		}
		apiOK(w, map[string]any{"count": len(models)})
	}
}
