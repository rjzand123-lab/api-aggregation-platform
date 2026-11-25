// 本文件由 pricegroup.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strconv"
	"strings"
)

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
