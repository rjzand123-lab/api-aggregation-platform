// 额度包参数**写入**（2026-12-11）。
//
// 从 adminsettings_planparams.go 拆出（那边加完重算接口后 308 行，超 240 死线）。
// 拆的依据是读写职责：那边只定义「有哪些参数、现在是什么值」，
// 本文件回答「管理员提交的值能不能落库、落成什么文本」。
//
// 两边的校验范围必须一致（见 planParamFields 的注释），所以拆文件而不是
// 拆规则——字段清单一处定义，本文件只按清单逐项校验。
package httpsrv

import (
	"net/http"
	"strconv"
	"strings"

	"aiapigo/internal/app"
)

// adminSettingsExtPlanParamsSet plan_params_set 路由分支（写）
//
// ## 只接受登记过的键
//
// 白名单而不是「body 里有什么就写什么」：settings 是全局键值表，
// 任意键可写意味着一个拼错的键会永久留在库里，且没人会发现它没生效。
//
// ## 逐项校验，任何一项不合法就整批拒绝
//
// 与读取侧的「单项回落默认」不同：读取侧面对的是已经进库的脏数据，
// 只能尽量救；写入侧面对的是管理员的输入，**必须让他知道填错了**。
// 静默改掉他填的数是最糟的失败方式（他会以为系统在乱改）。
func (s *Server) adminSettingsExtPlanParamsSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	raw, ok := body["values"].(map[string]any)
	if !ok {
		apiErr(w, "缺少 values 对象", 400)
		return
	}
	// 先全量校验，全部通过才写：避免「写了前 3 项、第 4 项报错」
	// 留下半新半旧的口径（那会让额度算出来既不是旧值也不是新值）。
	type kv struct {
		key string
		val string
	}
	batch := make([]kv, 0, len(planParamFields))
	for _, f := range planParamFields {
		v, ok := raw[f.Key]
		if !ok {
			continue // 未提交 = 不改这一项
		}
		// 用 floatOfAny 而不是 toNumber：后者只认整数，会把 0.400 解析成
		// 「字符串里有非数字字符」直接拒绝——四个档位倍率全是小数。
		fv, ok := planParamFloat(v)
		if !ok {
			apiErr(w, f.Label+" 必须是数字", 400)
			return
		}
		if fv < f.Min || fv > f.Max {
			apiErr(w, f.Label+" 超出允许范围（"+planNumText(f.Min)+" ~ "+planNumText(f.Max)+"）", 400)
			return
		}
		// 整数参数不接受 1.5 这类值：写进 int 列会被数据库四舍五入或截断，
		// 而接口回显的是另一个数，管理员无法判断到底存了什么。
		if f.Int && fv != float64(int64(fv)) {
			apiErr(w, f.Label+" 必须是整数", 400)
			return
		}
		batch = append(batch, kv{key: f.Key, val: planNumText(fv)})
	}
	if len(batch) == 0 {
		apiErr(w, "没有可保存的参数", 400)
		return
	}
	// 交叉校验：命中率 + 输出占比 < 1，上下限倒置
	if msg := s.validatePlanParamCross(raw); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	for _, it := range batch {
		if err := s.App.SettingPut(it.key, it.val); err != nil {
			apiErr(w, "保存失败："+it.key, 500)
			return
		}
	}
	// 让本实例立即按新值算：清掉参数快照缓存，不依赖 5 秒 TTL。
	// （SettingPut 已删 setting: 键，但 planparams 是聚合快照，要单独删。）
	s.App.InvalidatePlanParams()
	// 按量付费档位百分比是另一份缓存（paygtier_settings.go），
	// 这里一并失效，否则改了百分比要等重启才生效。
	s.App.ReloadPaygTierPct()
	apiOK(w, s.planParamsPayload())
}

// validatePlanParamCross 跨字段校验（单项都合法、组合起来不合法的情况）
func (s *Server) validatePlanParamCross(raw map[string]any) string {
	// 用「提交了就取提交值、没提交就取当前值」的口径校验，否则只改其中一个
	// 时永远校验不出问题（比如只把输出占比提到 0.5，命中率仍是 0.92）。
	cur := s.App.PlanParams()
	pick := func(key string, def float64) float64 {
		if v, ok := raw[key]; ok {
			if n, isNum := planParamFloat(v); isNum {
				return n
			}
		}
		return def
	}
	hit := pick(app.SettingKeyPlanCacheHit, cur.CacheHit)
	out := pick(app.SettingKeyPlanOutputRatio, cur.OutputRatio)
	if hit+out >= 1 {
		return "缓存命中率 + 输出占比必须小于 100%（否则未命中占比被算成 0，额度会虚高）"
	}
	lo := int(pick(app.SettingKeyPlanCustomMinFen, float64(cur.CustomMinFen)))
	hi := int(pick(app.SettingKeyPlanCustomMaxFen, float64(cur.CustomMaxFen)))
	if hi <= lo {
		return "自定义包单笔上限必须大于下限"
	}
	return ""
}

// planNumText 数字转设置值文本
//
// 整数不带小数点（100 而不是 100.000000），小数用最短可回读表示：
// 设置值会原样显示在后台，尾部一串 0 会让人怀疑「是不是精度丢了」。
func planNumText(v float64) string {
	if v == float64(int64(v)) {
		return app.Itoa(int(v))
	}
	// 6 位小数足够表达所有参数（最小的基准是 0.15416），
	// 再多的位数只会在后台显示出一串无意义的尾数。
	s := strings.TrimRight(strings.TrimRight(app.FormatFloatFixed(v, 6), "0"), ".")
	if s == "" {
		return "0"
	}
	return s
}

// planParamFloat 严格浮点解析（拒绝空串、非数字与多个小数点）
//
// **不能用 floatOfAny**：它会跳过 '-'，于是 "-1" 被解析成 1。峰时占比覆盖
// 恰恰靠 -1 表达「自动」，用它会把「自动」静默存成「100% 高峰」。
// 也不能用它的「遇到非法字符继续」策略：管理员填 "0.4x" 应当被拒绝，
// 而不是静默存成 0.4。
func planParamFloat(v any) (float64, bool) {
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
		dot := false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == '-' && i == 0 {
				continue
			}
			if c == '.' {
				if dot {
					return 0, false
				}
				dot = true
				continue
			}
			if c < '0' || c > '9' {
				return 0, false
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// adminSettingsExtPlanRecalc plan_recalc 路由分支（写）
//
// 把在售额度包商品的 token_limit 按当前参数重算一遍。
//
// ## 为什么不放在保存参数里自动做
//
// 需求方明确「只影响之后新建或手动改价的商品」。保存参数时顺手重算整个
// 货架，等于把「试一个新数字」变成「全站商品额度立刻变化」——参数填错
// 就一次性改动所有在售包，且没有任何中间状态可以回看。分开之后，
// 管理员可以先保存、看后台换算器给出的新额度，确认无误再点重算。
//
// ## 幂等
//
// 额度已等于目标值的行会跳过（计入 skipped），反复点不会产生无意义写入，
// 也不会把已售出的额度批次动到（那张表根本不在这里的写入范围内）。
func (s *Server) adminSettingsExtPlanRecalc(w http.ResponseWriter, r *http.Request) {
	changed, skipped, err := s.App.RecalcPlanProducts()
	if err != nil {
		apiErr(w, "重算失败："+err.Error(), 500)
		return
	}
	out := s.planParamsPayload()
	out["changed"] = changed
	out["skipped"] = skipped
	apiOK(w, out)
}
