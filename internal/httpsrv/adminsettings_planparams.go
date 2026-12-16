// 后台「商品 · 额度包参数」设置（2026-12-11）。
//
// ## 需求原话
//
// 「我们现在那些额度包的计算规则里面的数据，可以在管理员后台去进行设置，
// 就是每一个参数变量……我们要去修改那些参数变量。」
//
// ## 为什么单独一条路由，不塞进 quality_settings
//
// quality_settings 那一组是「技术上怎么保护」（上下文/协议/参数校验），
// 本组是**定价口径**——每个数字都直接决定「同样 9.8 元给多少 token」。
// 混进技术开关组，运营会以为它只是个防抖参数，随手就切了。
//
// ## 两个动作
//
//	plan_params_settings（只读）  当前生效值 + 出厂默认值 + 影响面说明
//	plan_params_set（写）         只接受本文件登记过的键，逐项校验范围
//
// ## 保存后什么时候生效
//
// 写入走 SettingPut，它会立即删掉本进程的 planparams 缓存 → **本实例立刻生效**。
// 其它实例最多 5 秒（settings 的进程内缓存）。这里不需要「重启」也不需要
// 「等调度器」——参数是纯计算输入，没有后台同步环节。
//
// 生效范围（需求方已明确）：只影响**之后新建或手动重算**的商品。
// 已卖出的额度批次一分不动（它们存的是发货时的 token_limit 快照）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// planParamField 一个可配参数的元信息
//
// Min/Max 与 app/planparams_read.go 的校验范围**必须一致**：这里是入口拦截，
// 那边是兜底回落。两边不同步时会出现「保存成功但值被静默换回默认」——
// 管理员会以为保存没生效，而日志里什么都没有。
type planParamField struct {
	Key   string
	Label string
	Min   float64
	Max   float64
	// Int 为 true 表示整数参数（分）
	Int bool
	// Note 影响面说明（前端直接展示，不硬编码文案）
	Note string
	// Group 分组：sell = 卖包标定（只影响新商品）；runtime = 运行时扣减/计价
	// （立即影响存量额度与余额报价）。前端按组分栏并给 runtime 加警告。
	Group string
}

// planParamFields 可配参数清单（顺序即页面展示顺序）
//
// **只放「卖包时给多少额度」这一类。** 运行时扣减参数（锚模型峰谷价、
// 峰时占比、缓存除数）刻意不在此列：它们直接乘在用户已买到手的额度上，
// 改一个数全站存量包的消耗速度立刻变化，属于资金行为变更，
// 需求方明确要求「只影响之后新建或手动改价的商品」。
var planParamFields = []planParamField{
	// —— 按量付费的档位百分比（2026-12-16 新增）——
	// 需求方口径：后台只配一份最高档挂牌价，四档各给一个百分比；
	// 按量付费 = 挂牌价 × 本百分比，额度包 = 按量价 × 包倍率。
	{Key: app.SettingKeyPaygTierPct1, Label: "按量付费档位百分比 · 初级",
		Min: 0.0001, Max: 1,
		Note: "相对官方挂牌价。如 0.60 = 官方六折。最高档必须 ≤ 0.80，否则破「比官方便宜」。"},
	{Key: app.SettingKeyPaygTierPct2, Label: "按量付费档位百分比 · 中级",
		Min: 0.0001, Max: 1, Note: "同上。应高于初级、低于高级。"},
	{Key: app.SettingKeyPaygTierPct4, Label: "按量付费档位百分比 · 高级",
		Min: 0.0001, Max: 1, Note: "同上。"},
	{Key: app.SettingKeyPaygTierPct8, Label: "按量付费档位百分比 · 最高",
		Min: 0.0001, Max: 1,
		Note: "同上。这一档是价格上限：0.80 = 官方八折（需求方定的封顶）。"},
	{Key: app.SettingKeyPlanBaseUnit, Label: "标定基准 · 全峰版",
		Min: 0.0001, Max: 100,
		Note: "元/百万原始 token。额度 = 售价 ÷ (本值 × 档位倍率) × 100 万。调大 = 同样售价给更少额度。"},
	{Key: app.SettingKeyPlanBaseUnitBalanced, Label: "标定基准 · 均衡版（高级/最高）",
		Min: 0.0001, Max: 100,
		Note: "备注写「峰谷各半版」且档位是高级/最高时用这个。比全峰版小 = 同价给更多。"},
	{Key: app.SettingKeyPlanBaseUnitBalancedLite, Label: "标定基准 · 均衡版（初级/中级）",
		Min: 0.0001, Max: 100,
		Note: "初级/中级的均衡版单独更保守：这两档上游是免费号池，多给会把并发吃满。"},
	{Key: app.SettingKeyPlanBaseUnitValley, Label: "标定基准 · 谷价版",
		Min: 0.0001, Max: 100,
		Note: "备注写「谷价版」时用这个。谷价 = 峰价一半，所以它正好是全峰版的一半；" +
			"同价给约 2 倍额度，但该包在高峰时段一分额度都不能用。"},
	{Key: app.SettingKeyPlanTierMult1, Label: "档位倍率 · 初级", Min: 0.0001, Max: 100,
		Note: "倍率越小给得越多。四档都该小于 1（买包比按量便宜）。"},
	{Key: app.SettingKeyPlanTierMult2, Label: "档位倍率 · 中级", Min: 0.0001, Max: 100,
		Note: "同上。历史兜底值也是这一档，未知档位按它算。"},
	{Key: app.SettingKeyPlanTierMult4, Label: "档位倍率 · 高级", Min: 0.0001, Max: 100,
		Note: "同上。"},
	{Key: app.SettingKeyPlanTierMult8, Label: "档位倍率 · 最高", Min: 0.0001, Max: 100,
		Note: "同上。这一档让利最少，利润空间最大。"},
	{Key: app.SettingKeyPlanCacheHit, Label: "估算缓存命中率", Min: 0, Max: 0.999,
		Note: "只影响展示换算与对比页，不改已入库额度。与「输出占比」之和必须小于 1。"},
	{Key: app.SettingKeyPlanOutputRatio, Label: "估算输出占比", Min: 0, Max: 0.999,
		Note: "输出单价最高，这个比例对成本影响最大，低估会系统性低估成本。"},
	{Key: app.SettingKeyPlanBillPerRaw, Label: "原始 token 换算倍数", Min: 0.0001, Max: 100,
		Note: "公式末尾的乘数。现为 1（额度单位就是原始 token），改动前先确认前端也认。"},
	{Key: app.SettingKeyPlanCustomMinFen, Label: "自定义包 · 单笔下限（分）",
		Min: 1, Max: 100000000, Int: true,
		Note: "用户自助填金额时的下限。1 元是「不刷无意义订单」的护栏。"},
	{Key: app.SettingKeyPlanCustomMaxFen, Label: "自定义包 · 单笔上限（分）",
		Min: 1, Max: 100000000, Int: true,
		Note: "必须大于下限，否则按金额购买会一直失败。"},

	// —— 运行时参数：改了立刻影响**已经卖出去**的额度，与上面不是一个风险等级 ——
	{Key: app.SettingKeyPlanCacheDivisor, Label: "缓存命中 token 计入额度的除数",
		Min: 1, Max: 1000, Int: true, Group: "runtime",
		Note: "现为 1（缓存与未命中一样全额计入总额度）。改成 10 表示缓存命中只按 1/10 扣——" +
			"所有存量包的消耗速度会立刻变化。除非明确要改扣减口径，否则不要动。"},
	{Key: app.SettingKeyPlanPeakShareOverride, Label: "峰时占比覆盖（-1 = 自动）",
		Min: -1, Max: 1, Group: "runtime",
		Note: "-1 = 按「高峰时段表 × 工作日」自动推算（当前约 20.8%）；0~1 = 强制使用该比例。" +
			"它影响按量报价与跨模型倍率分母，改了会让用户看到的对比价与包额度消耗口径变化。"},

	// 锚模型六价：跨模型倍率的分母。单独一组小标题由前端按 label 前缀区分，
	// 这里用 group="anchor" 让前端能整组折叠，避免危险参数摊满一屏。
	{Key: app.SettingKeyPlanAnchorPeakCached, Label: "锚模型 · 高峰缓存命中价",
		Min: 0.000001, Max: 1000, Group: "anchor",
		Note: "元/百万 token。跨模型倍率 = 该模型挂牌价 ÷ 锚模型同项价格；改这里会让所有非锚模型的消耗倍率整体变化。"},
	{Key: app.SettingKeyPlanAnchorPeakInput, Label: "锚模型 · 高峰未命中输入价",
		Min: 0.000001, Max: 1000, Group: "anchor", Note: "同上。"},
	{Key: app.SettingKeyPlanAnchorPeakOutput, Label: "锚模型 · 高峰输出价",
		Min: 0.000001, Max: 1000, Group: "anchor", Note: "同上。"},
	{Key: app.SettingKeyPlanAnchorOffpeakCached, Label: "锚模型 · 谷时缓存命中价",
		Min: 0.000001, Max: 1000, Group: "anchor", Note: "峰谷按上面的峰时占比加权后作为分母。"},
	{Key: app.SettingKeyPlanAnchorOffpeakInput, Label: "锚模型 · 谷时未命中输入价",
		Min: 0.000001, Max: 1000, Group: "anchor", Note: "同上。"},
	{Key: app.SettingKeyPlanAnchorOffpeakOutput, Label: "锚模型 · 谷时输出价",
		Min: 0.000001, Max: 1000, Group: "anchor", Note: "同上。"},
}

// planParamsPayload 只读返回：当前生效值 + 出厂默认值 + 字段元信息
func (s *Server) planParamsPayload() map[string]any {
	p := s.App.PlanParams()
	d := app.DefaultPlanParams()
	fields := make([]map[string]any, 0, len(planParamFields))
	for _, f := range planParamFields {
		group := f.Group
		if group == "" {
			group = "sell"
		}
		fields = append(fields, map[string]any{
			"key":   f.Key,
			"label": f.Label,
			"min":   f.Min,
			"max":   f.Max,
			"int":   f.Int,
			"note":  f.Note,
			"group": group,
			// 当前值单独给，前端不必自己解析 values 对象（类型会丢）
			"value": planParamValue(p, f.Key),
		})
	}
	return map[string]any{
		"fields": fields,
		"values": p.Map(),
		// 出厂默认值一并给出，页面显示「已改动」标记用
		"defaults": d.Map(),
		// 影响面说明（前端直接展示，避免文案两处维护）
		"scope_note": "保存后本实例立即生效（其它实例最迟 5 秒）。" +
			"「卖包参数」下，已卖出的额度包一分不动；在售商品的额度要你点「按当前参数重算」才会变。" +
			"「运行时参数」与「锚模型价格」例外：它们直接参与扣减与倍率计算，" +
			"保存后立即影响存量额度的消耗速度。" +
			"峰时占比决定峰价与谷价按什么比例加权；锚模型六项价格是跨模型倍率的分母。",
	}
}

// planParamValue 取某个键的当前值（int 参数回整数，避免前端显示 100.000）
func planParamValue(p app.PlanParams, key string) any {
	m := p.Map()
	if v, ok := m[key]; ok {
		return v
	}
	return nil
}

// adminSettingsExtPlanParamsSettings plan_params_settings 路由分支（只读）
func (s *Server) adminSettingsExtPlanParamsSettings(w http.ResponseWriter, r *http.Request) {
	apiOK(w, s.planParamsPayload())
}
