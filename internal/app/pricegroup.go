// 费率「价格组」的数据层：同价模型成组、批量改价、套用已有价格。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strconv"
	"strings"
)

// ValidatePriceInput 管理端录入校验：单价 0~100000（元/百万 token）
func ValidatePriceInput(body map[string]any) string {
	for _, k := range []string{
		"input_price", "output_price", "cached_price",
		"input_price_offpeak", "output_price_offpeak", "cached_price_offpeak",
	} {
		v, ok := body[k]
		if !ok || v == nil || v == "" {
			continue // 峰谷价允许为空（= 不分峰谷）
		}
		f, isNum := priceNum(v)
		if !isNum {
			return "单价必须是数字"
		}
		if f < 0 || f > 100000 {
			return "单价必须在 0 ~ 100000 之间（元/百万 token）"
		}
	}
	return ""
}

// PriceGroupScopeSQL 本组范围的 WHERE 片段与参数
//
// 返回 (条件 SQL, 占位参数)。sourceID 为 nil 表示全站组。
func priceGroupScopeSQL(sourceID any) (string, []any) {
	if sourceID == nil {
		return "source_id IS NULL", nil
	}
	return "source_id = ?", []any{sourceID}
}

// PriceGroupSave 保存一组同价规则（改价 + 同步模型集合）
// 详细决策记录已移入知识库与提交说明。
func (a *App) PriceGroupSave(
	sourceID any, models []string,
	input, output, cached float64,
	inputOff, outputOff, cachedOff any,
	enabled int, remark string,
) string {
	if a.DB == nil {
		return "数据库不可用"
	}
	models = normalizePriceModels(models)
	if len(models) == 0 {
		return "至少要勾选一个模型"
	}

	scopeSQL, scopeArgs := priceGroupScopeSQL(sourceID)

	// 1) 现有本范围内、且模型在本组里的行 id（用于计算「被移除」）
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(models)), ",")
	args := append([]any{}, scopeArgs...)
	for _, m := range models {
		args = append(args, m)
	}
	existing := map[string]int{}
	rows, err := a.DB.Query(
		"SELECT id, model FROM price_rules WHERE "+scopeSQL+
			" AND model IN ("+placeholders+")", args...)
	if err != nil {
		return "读取现有费率失败"
	}
	for _, r := range rows {
		existing[strOf(r, "model")] = intOf(r, "id")
	}

	// 2) 被移除的模型：**只删原本就属于本组价位**、且本次不再勾选的行
// 详细决策记录已移入知识库与提交说明。
	keep := make(map[string]bool, len(models))
	for _, m := range models {
		keep[m] = true
	}
	// 价位匹配：用 <=> 做 NULL 安全比较（谷价常为 NULL，用 = 会比不出来）
	priceCond := "input_price = ? AND output_price = ? AND cached_price = ?" +
		" AND input_price_offpeak <=> ? AND output_price_offpeak <=> ? AND cached_price_offpeak <=> ?"
	priceArgs := []any{input, output, cached, inputOff, outputOff, cachedOff}
	sameRows, err := a.DB.Query(
		"SELECT id, model FROM price_rules WHERE "+scopeSQL+" AND "+priceCond,
		append(append([]any{}, scopeArgs...), priceArgs...)...)
	if err != nil {
		return "读取本组现有费率失败"
	}
	for _, r := range sameRows {
		m := strOf(r, "model")
		if m == "*" {
			continue // 通配规则不参与「勾模型」语义，保持原样
		}
		if keep[m] {
			continue
		}
		// 原本是本组成员、本次取消勾选 → 移出本组（回到默认价或其它组）
		a.DB.Exec("DELETE FROM price_rules WHERE id = ?", intOf(r, "id"))
	}

	// 3) 本组模型：UPSERT 价格
	for _, m := range models {
		if id, ok := existing[m]; ok {
			if _, _, err := a.DB.Exec(
				`UPDATE price_rules SET source_id=?, input_price=?, output_price=?, cached_price=?,
				        input_price_offpeak=?, output_price_offpeak=?, cached_price_offpeak=?,
				        enabled=?, remark=?
				 WHERE id=?`,
				sourceID, input, output, cached, inputOff, outputOff, cachedOff,
				enabled, remark, id); err != nil {
				return "更新费率失败"
			}
			continue
		}
		if _, _, err := a.DB.Exec(
			`INSERT INTO price_rules
				(source_id, model, input_price, output_price, cached_price,
				 input_price_offpeak, output_price_offpeak, cached_price_offpeak, enabled, remark)
			 VALUES (?,?,?,?,?,?,?,?,?,?)`,
			sourceID, m, input, output, cached, inputOff, outputOff, cachedOff,
			enabled, remark); err != nil {
			return "新增费率失败"
		}
	}

	// 不调 CacheClear：BillingPrice 每次直查 price_rules（无缓存层），
	// 改价立刻生效；而 CacheClear 未定义 "prices" 分支会走 default → FlushDB，
	// 把源/密钥/限流缓存全部清空，属于无谓的性能抖动。
	return ""
}

// ---- 合并自 pricegroup_part2.go ----

// 本文件由 pricegroup.go 按职责拆分而来（原文件超 200 行硬上限）。

// PriceGroupAssign 把一批模型套用到「某条已有规则」的价格上
//
// 用户的真实诉求：同价的模型太多，不想一个个再填一遍金额。
// 这里直接复制 from_rule_id 那条规则的价格与峰谷设置，
// 范围跟随目标组（sourceID），而不是源规则的来源范围。
func (a *App) PriceGroupAssign(sourceID any, models []string, fromRuleID int) string {
	if a.DB == nil {
		return "数据库不可用"
	}
	models = normalizePriceModels(models)
	if len(models) == 0 {
		return "至少要选择一个模型"
	}
	if fromRuleID <= 0 {
		return "请选择要套用的定价"
	}
	src, err := a.DB.QueryRow(
		`SELECT input_price, output_price, cached_price,
		        input_price_offpeak, output_price_offpeak, cached_price_offpeak, remark
		 FROM price_rules WHERE id = ?`, fromRuleID)
	if err != nil || src == nil {
		return "要套用的定价不存在"
	}
	return a.PriceGroupSave(sourceID, models,
		floatOf(src, "input_price"), floatOf(src, "output_price"), floatOf(src, "cached_price"),
		src["input_price_offpeak"], src["output_price_offpeak"], src["cached_price_offpeak"],
		1, strOf(src, "remark"))
}

// normalizePriceModels 模型名清洗：去空白、去通配符、去重
//
// 通配符 "*" 被排除：「*」是一条「该范围全部模型」的兜底规则，
// 与「勾选具体模型」是两种语义，混进勾选集合会让整组变成通配价，
// 静默改变所有未配价模型的收费。
func normalizePriceModels(models []string) []string {
	seen := make(map[string]bool, len(models))
	out := make([]string, 0, len(models))
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" || m == "*" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// priceNum 把请求体里的数值（JSON number / 兼容数字字符串）转成 float64
//
// 只用于单价录入校验：必须严格，不能像展示路径那样「解析失败就返回 0」——
// 那会把 "abc" 静默当成 0 元，等于把模型免费送出去。
func priceNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// PriceGroupDelete 删除本组范围内的这些模型的费率规则
//
// 只删指定模型 + 只删本组范围（全站组不碰源专属价，源组不碰全站价）。
// 通配 "*" 一律跳过：它不属于任何「勾选出来的价格组」，
// 误删会让所有未单独配价的模型变成不计费。
func (a *App) PriceGroupDelete(sourceID any, models []string) string {
	if a.DB == nil {
		return "数据库不可用"
	}
	models = normalizePriceModels(models)
	if len(models) == 0 {
		return "没有可删除的模型"
	}
	scopeSQL, scopeArgs := priceGroupScopeSQL(sourceID)
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(models)), ",")
	args := append([]any{}, scopeArgs...)
	for _, m := range models {
		args = append(args, m)
	}
	if _, _, err := a.DB.Exec(
		"DELETE FROM price_rules WHERE "+scopeSQL+" AND model IN ("+placeholders+")", args...); err != nil {
		return "删除失败"
	}
	return ""
}
