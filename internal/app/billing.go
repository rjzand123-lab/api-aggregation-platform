// 计费：模型名归一、费率匹配、峰谷、家族参考价、按 token 计价、余额门。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"aiapigo/internal/app/usergrant"
	"regexp"
	"strings"
	"time"
)

// BillingTokensPerUnit 单价计价分母（元 / 每百万 token）。
// 禁止在别处写字面量 1000/1000000 做除数——统一引用本常量。
const BillingTokensPerUnit = 1000000

// PriceRule 匹配到的费率
type PriceRule struct {
	Model       string
	Input       float64
	Output      float64
	Cached      float64
	AutoFamily  bool
	FamilyNote  string
	OffpeakUsed bool

	// 峰谷缓存用字段：缓存里存「高峰基准价」，每次读取时按当前时刻重新套用。
	//
	// 为什么需要这些：BillingPrice 现在有 2 秒缓存，而高峰/空闲是整点切换的
	// 事件——若在 11:59:59 缓存了高峰价，12:00:01 命中缓存会继续按高峰计费。
	// 因此缓存里保存两套价，由 applyOffpeakIfNeeded 现场选。
	PeakInput     float64
	PeakOutput    float64
	PeakCached    float64
	OffpeakInput  float64
	OffpeakOutput float64
	OffpeakCached float64
	// HasOffpeak 该规则是否配了谷价（未配则全天同价）
	HasOffpeak bool
}

// BillingEnforced 余额拦截开关（0=只记账不拦截，1=余额不足直接拒）
func (a *App) BillingEnforced() bool {
	return a.SettingGet("billing_enforce", "0") == "1"
}

// BillingUserID 密钥绑定的用户 ID；未绑定（超级密钥）返回 0
func BillingUserID(c *Client) int {
	if c == nil || c.UserID == nil {
		return 0
	}
	return *c.UserID
}

// FmtMoney 金额格式（dec 位小数，无千分位）
func FmtMoney(v float64, dec int) string {
	if dec == 2 {
		return trimFloat(strconvFormat(v, 2))
	}
	return trimFloat(strconvFormat(v, dec))
}

func strconvFormat(v float64, dec int) string {
	return formatFloatFixed(v, dec)
}

func trimFloat(s string) string { return s }

// ---------------------------------------------------------------- 峰谷

// billingPeakHours 高峰时段（北京时间，含左不含右）
var billingPeakHours = [][2]int{{9, 12}, {14, 18}}

// BillingHolidays 法定节假日表（YYYY-MM-DD），逗号分隔，进程内缓存
func (a *App) BillingHolidays() map[string]bool {
	if v, ok := a.l1.get("billing_holidays"); ok {
		if m, ok := v.(map[string]bool); ok {
			return m
		}
	}
	set := map[string]bool{}
	raw := a.SettingGet("billing_holidays", "")
	if raw != "" {
		for _, d := range splitAny(raw, " \t\r\n,，") {
			if validDate(d) {
				set[d] = true
			}
		}
	}
	a.l1.set("billing_holidays", set, 60*time.Second)
	return set
}

// BillingIsPeak 给定时刻是否高峰时段
func (a *App) BillingIsPeak(ts *time.Time) bool {
	var t time.Time
	if ts == nil {
		t = time.Now()
	} else {
		t = *ts
	}
	t = t.In(a.locOrUTC())
	dow := int(t.Weekday()) // 0=周日
	if dow == 0 || dow == 6 {
		return false // 周末全天空闲
	}
	if a.BillingHolidays()[t.Format("2006-01-02")] {
		return false
	}
	hm := t.Hour()*60 + t.Minute()
	for _, r := range billingPeakHours {
		if hm >= r[0]*60 && hm < r[1]*60 {
			return true
		}
	}
	return false
}

// validDate 严格校验 YYYY-MM-DD
func validDate(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	for i, c := range s {
		if i == 4 || i == 7 {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// splitAny 按任意分隔符切分（对应 PHP 的 preg_split）
func splitAny(s, seps string) []string {
	isSep := func(c rune) bool {
		for _, r := range seps {
			if c == r {
				return true
			}
		}
		return false
	}
	var out []string
	var cur strings.Builder
	for _, r := range s {
		if isSep(r) {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// ---------------------------------------------------------------- 模型名归一

const (
	canonFlash = "deepseek-flash"
	canonPro   = "deepseek-v4-pro"
)

var (
	reCanonFlash = regexp.MustCompile(`^deepseek-(?:v4(?:\.\d+)?-)?flash(?:-[a-z0-9][a-z0-9.\-]*)?$`)
	reCanonPro   = regexp.MustCompile(`^deepseek-(?:v4(?:\.\d+)?-)?pro(?:-[a-z0-9][a-z0-9.\-]*)?$`)
)

// ---- 合并自 billing_part2.go ----

// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**费率匹配的查询与缓存**（"用哪一行、什么价"）。
// 把 SQL 行转成 PriceRule、家族参考价、峰谷套用分别在
// billing_pricematch.go / billing_family.go / billing.go。

// BillingModelCanonical 计费键归一。非 DeepSeek 家族原样返回（绝不猜测）。
// 详细决策记录已移入知识库与提交说明。
func BillingModelCanonical(model string) string {
	raw := strings.TrimSpace(model)
	if raw == "" {
		return raw
	}
	name := raw
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	n := strings.ToLower(name)
	n = strings.NewReplacer("_", "-", " ", "-").Replace(n)
	if reCanonFlash.MatchString(n) {
		return canonFlash
	}
	if reCanonPro.MatchString(n) {
		return canonPro
	}
	return raw
}

// billingPriceCacheTTL 费率查询缓存时长
// 详细决策记录已移入知识库与提交说明。
const billingPriceCacheTTL = 2 * time.Second

// BillingPrice 匹配费率。返回 nil = 该源+模型未配价，不计费。
func (a *App) BillingPrice(sourceID int, model string) *PriceRule {
	raw := strings.TrimSpace(model)
	if raw == "" || a == nil {
		return nil
	}
	// 缓存键用**原始模型名**而不是 canon：精确名优先后，两个归并到同一
	// canon 的原始名可能命中不同的行（例如 deepseek-v4-flash 单独配过价），
	// 继续用 canon 当键会让它们互相串味。
	cacheKey := "price:" + Itoa(sourceID) + ":" + raw
	if v, ok := a.l1.get(cacheKey); ok {
		if pr, ok := v.(*PriceRule); ok {
			// 峰谷是「按当前时刻」判定的，不能缓存那一刻的结果：
			// 缓存命中后仍要按现在的时段重新套用 offpeak 单价。
			return a.applyOffpeakIfNeeded(pr, raw)
		}
		if v == nil {
			return nil // 负缓存：该组合无费率
		}
	}
	row := a.resolvePriceRuleRow(sourceID, raw)
	if row == nil {
		// 负缓存：未配价的结果也缓存，避免每次调用都查一次空
		a.l1.set(cacheKey, nil, billingPriceCacheTTL)
		return nil
	}
	pr := priceRuleFromRow(row, raw)
	// 缓存的是「高峰基准价 + 谷价 + 是否配了谷价」，时段与节假日
	// 详细决策记录已移入知识库与提交说明。
	cached := *pr
	a.l1.set(cacheKey, &cached, billingPriceCacheTTL)
	return a.applyOffpeakIfNeeded(pr, raw)
}

// applyOffpeakIfNeeded 缓存命中时按**当前时刻**重新套用峰谷价
//
// 为什么不能直接返回缓存里的规则：缓存存活 2 秒，但高峰/空闲切换是
// 整点事件——若在 11:59:59 缓存了高峰价，12:00:01 命中缓存就会继续
// 按高峰价计费。重新套用一次只多几行算术，比「整点算错账」划算得多。
func (a *App) applyOffpeakIfNeeded(pr *PriceRule, model string) *PriceRule {
	if pr == nil {
		return nil
	}
	// 复制一份再改：缓存里那份是所有调用方共享的，原地改会串味
	out := *pr
	// 先回到高峰基准
	out.Input, out.Output, out.Cached = pr.PeakInput, pr.PeakOutput, pr.PeakCached
	out.OffpeakUsed = false
	if !a.BillingIsPeak(nil) {
		// 只有配过谷价的规则才切（PeakInput 与谷价不同才说明有谷价；
		// 这里用 OffpeakInput 记录是否存在谷价）
		if pr.HasOffpeak {
			out.Input, out.Output, out.Cached = pr.OffpeakInput, pr.OffpeakOutput, pr.OffpeakCached
			out.OffpeakUsed = true
		}
		// 节假日半价（2026-11-27）：在**已经套用谷价之后**再乘 0.5。
		// 详细决策记录已移入知识库与提交说明。
		if a.HolidayHalfApplies(nil, model) {
			out.Input = ApplyHolidayHalf(out.Input)
			out.Output = ApplyHolidayHalf(out.Output)
			out.Cached = ApplyHolidayHalf(out.Cached)
		}
	}
	return &out
}

// BillingTokens 用量
type BillingTokens struct {
	Prompt     int
	Completion int
	Cached     int
}

// splitCostParts 一次用量按三档单价拆成三项金额 —— 这条算术全仓唯一实现
// 详细决策记录已移入知识库与提交说明。
func splitCostParts(t BillingTokens, inRate, hitRate, outRate float64) (miss, hit, out, sum float64) {
	prompt := maxInt(0, t.Prompt)
	cached := minInt(prompt, maxInt(0, t.Cached))
	output := maxInt(0, t.Completion)
	miss = float64(prompt-cached) * inRate
	hit = float64(cached) * hitRate
	out = float64(output) * outRate
	return miss, hit, out, miss + hit + out
}

// BillingCost 按 token 计价（输入不含命中缓存部分，缓存走 cached 单价）
//
// 算术与钳负见 splitCostParts；这里只把量纲换成元并保留 6 位小数
// （分以下的第三、四位），与流水表 amount 的精度一致。
func BillingCost(p *PriceRule, t BillingTokens) float64 {
	if p == nil {
		return 0
	}
	_, _, _, gross := splitCostParts(t, p.Input, p.Cached, p.Output)
	return roundTo(gross/float64(BillingTokensPerUnit), 6)
}

// ---- 合并自 billing_part3.go ----

// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**余额门**——请求发出前判断「这个人现在能不能发请求」。
// 通用数字工具（floatOf / roundTo 等）已拆到 numberutil.go。

// BillingGate 请求前余额门。返回 nil 放行，否则返回错误描述。
// 详细决策记录已移入知识库与提交说明。
func (a *App) BillingGate(c *Client) *GateError {
	if c == nil {
		return nil
	}
	// ① 密钥级消费封顶：不受 billing_enforce 与用户绑定状态影响
	limit := floatOf(c.Key, "quota_limit")
	if limit > 0 && floatOf(c.Key, "quota_used") >= limit {
		return &GateError{
			Code:    403,
			Type:    "quota_exceeded",
			Message: "本密钥累计消费已达上限 " + FmtMoney(limit, 4) + " 元，如需继续请联系管理员调整",
		}
	}
	// ② 额度包用尽后的行为（2026-12-05 方案 A）：**用完即停** vs 继续扣余额。
	// 详细决策记录已移入知识库与提交说明。
	channel := a.PickBillingChannel(c)
	tier := keyTierOf(c)
	hasUsable := c.UserID != nil && *c.UserID > 0 && a.HasUsableTokenPlanForTier(*c.UserID, tier)
	// ②.五 额度包被自动暂停：只有「这一笔确实要用包」时才拿它拒绝
	//
	// 判据从「未锁定档位」改为「通道不是余额」：锁定档位已经不再表示走余额，
	// 而抽到余额的人本来就不用包，按暂停拒绝等于把「我不花你的额度」也否掉。
	if channel != ChannelBalance && !hasUsable && c.UserID != nil && a.HasPausedTokenPlanForTier(*c.UserID, tier) {
		return &GateError{
			Code: 403,
			Type: "grant_paused",
			Message: "检测到可能存在异常使用，已将额度包暂停。后续将由管理员进行审核。" +
				"由于管理员不会时时刻刻查看，请通过渠道联系管理员。",
		}
	}
	// 手动「只用额度包」：没有可用包就直接拒绝，且必须说清楚
	if channel == ChannelTokenPlan && c.BillingMode == BillingModePlan && !hasUsable {
		// 峰时 + 只有谷价版包：包还在、只是时段不对。拒绝理由必须
		// 详细决策记录已移入知识库与提交说明。
		if a.BillingIsPeak(nil) && a.hasValleyPackageActiveForTier(*c.UserID, tier) {
			return &GateError{
				Code: 403,
				Type: "valley_peak_only",
				Message: "你的额度包是谷价版，只能在谷时使用（高峰时段：工作日 9:00–12:00、" +
					"14:00–18:00；周末与法定节假日全天为谷时）。请等到谷时再调用，" +
					"或在密钥设置里把计费方式切换为「自动」或「按量付费」。",
			}
		}
		return &GateError{
			Code: 402,
			Type: "grant_exhausted_stopped",
			Message: "本密钥设置为「只用额度包」，但当前档位没有可用的额度包（未购买、已用完、已过期或档位不覆盖）。" +
				"请购买/领取新的额度包，或在密钥设置里把计费方式切换为「自动」或「按量付费」",
		}
	}
	if channel == ChannelTokenPlan && hasUsable {
		return nil
	}

	// 「用完即停」开关（grant_exhaust_action）已不再参与判定（2026-12-08）。
	// 详细决策记录已移入知识库与提交说明。

	// ②.九 三段全付不起（没有包、余额也是 0）：直接拒绝
	//
	// 与 billing_enforce 无关：那是「允不允许欠费」的策略开关，而这里回答的是
	// 「这一笔到底有没有东西可付」。没有口袋可扣的单子如果放过去，成本全落在平台。
	if channel == ChannelBalance && BillingUserID(c) > 0 && floatOf(c.User, "balance") <= 0 {
		return &GateError{
			Code:    402,
			Type:    "insufficient_user_quota",
			Message: "余额不足且没有可用额度包，请充值或购买额度包后再试（当前 " + FmtMoney(floatOf(c.User, "balance"), 4) + " 元）",
		}
	}

	// ③ 用户余额不足拦截：开关关闭或超级密钥（未绑定用户）时放行
	if !a.BillingEnforced() || BillingUserID(c) <= 0 {
		return nil
	}
	balance := a.GateBalance(c)
	if balance > 0 {
		return nil
	}

	// ④ 已合并进 ②（2026-12-05 方案 A）。
	//
	// 旧实现这里还有一条「余额为 0 但有可用 Token Plan 就放行」。
	// 方案 A 把「有可用包」整体提到 ② 判定，本分支因此恒不成立
	// （走到这里时 HasUsableTokenPlan 必为 false），已删除以免误导。

	return &GateError{
		Code:    402,
		Type:    "insufficient_user_quota",
		Message: "余额不足且没有可用额度包，请充值或购买额度包后再试（当前 " + FmtMoney(balance, 4) + " 元）",
	}
}

// GateBalance 余额门看到的「可用余额」（元）：阶段 6 起按「可用余额 − 当前
// 冻结合计」判断（billing_v2 开启且账户存在时取账本 available_u；否则回落
// users.balance）。并发请求各自冻结后，后续请求立即看到减少后的可用额，
// 避免多个请求同时通过余额门后再各自预扣失败。
func (a *App) GateBalance(c *Client) float64 {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return 0
	}
	uid := *c.UserID
	if a.BillingV2Enabled() {
		if st := a.BillingV2Store(); st != nil {
			if acc, err := st.GetAccountByOwner("user", int64(uid)); err == nil && acc != nil {
				return microYuanFloat(acc.AvailableU)
			}
		}
	}
	return floatOf(c.User, "balance")
}

// GateError 余额门拒绝
type GateError struct {
	Code    int
	Type    string
	Message string
}

// hasValleyPackageActive 该用户是否有**未过期**的谷价版批次（含已暂停）
//
// 只用于余额门区分「谷价包在峰时不可用」与「包真用完了」两种拒绝原因。
// 用未过滤 Active() 的原始批次：暂停的谷价包即使不参与扣减，也说明
// 「用户确实持有谷价包」，拒绝文案就该指向时段而不是「包已用完」。
func (a *App) hasValleyPackageActive(userID int) bool {
	return a.hasValleyPackageActiveForTier(userID, -1)
}

// hasValleyPackageActiveForTier 该用户是否有覆盖指定档位的未过期谷价批次
func (a *App) hasValleyPackageActiveForTier(userID, tier int) bool {
	if userID <= 0 {
		return false
	}
	now := a.Now()
	for _, g := range a.UserGrantSet(userID).Grants {
		if g == nil || !g.Enabled || g.Expired(now) {
			continue
		}
		if g.PeakMode() == usergrant.PeakNone {
			if tier >= 0 && !grantCoversTier(g, tier) {
				continue
			}
			return true
		}
	}
	return false
}

func floatOf(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		return parseFloatLoose(x)
	case []byte:
		return parseFloatLoose(string(x))
	}
	return 0
}

// floatOf / parseFloatLoose / maxInt / minInt / roundTo / formatFloatFixed
// 已拆到 numberutil.go（本文件只保留余额门相关的逻辑）。
