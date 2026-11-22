// 费率「价格组」的数据层：同价模型成组、批量改价、套用已有价格。
//
// 为什么不做成独立表：BillingPrice 只按 price_rules.model 单列查价，
// 一个价位写成 N 条同价记录与「模型→定价表」的计费结果完全等价。
// 在界面层分组可以零迁移、零计费改动地达到用户要的效果。
//
// 所有写入都严格限定在「本组范围」内（全站组只动 source_id IS NULL 的行，
// 源组只动该源的行）：跨范围删除会造成资损——比如改全站价时
// 把某源特意配的专属价删掉，那些请求就会掉回默认价。
package app

import (
	"strconv"
	"strings"
)

// PriceInputOffpeak 峰谷价三件套（nil = 该规则不分峰谷）
type PriceOffpeak struct {
	Input  any
	Output any
	Cached any
}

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
//
// models 是「该组保存后应包含的全部模型」。与库里现有集合做差：
//   - 新增的模型 → UPSERT 到本价位（会覆盖它原本在别的价位的规则）
//   - 被移除的模型 → 删除它在本组范围内的规则
//
// 返回错误文案（空 = 成功）。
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
	//
	// 这里曾出现严重设计缺陷（2026-11-22，线上删掉了 10 条规则）：
	// 早期实现把「本范围内不在本次勾选里的所有模型」都删了，于是
	// 「保存全站默认价这一组」会把该范围内**其它所有价格组**的规则一起清空。
	// 结果：一次「管理模型」保存，把 deepseek-flash、glm-5.3-flash 等
	// 十来个模型的定价全删了，它们静默掉回默认价——典型的资损事故。
	//
	// 正确语义：一次保存只负责**这一个价格组**的成员。
	// 「本组旧成员」= 价格与本组相同（范围+三项主价+三项谷价一致）的行。
	// 因此先按价位条件取出本组的旧成员，再与本次勾选做差集；
	// 其它价位的行完全不在本函数的处置范围内。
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
