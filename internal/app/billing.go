// 计费：模型名归一、费率匹配、峰谷、家族参考价、按 token 计价、余额门。
//
// 严格对齐 PHP 的 common/billing*.php：
//   - 单价口径统一「元 / 每百万 token」，除数必须引用 BillingTokensPerUnit 常量
//   - 规则匹配优先级：源+精确(3) > 全站+精确(2) > 源+通配(1) > 全站+通配(0)
//   - 命中通配规则时用家族参考价覆盖
//   - 谷时优先取 *_price_offpeak，为 NULL 则回落峰时价
package app

import (
	"math"
	"regexp"
	"strings"
	"time"
)

// BillingTokensPerUnit 单价计价分母（元 / 每百万 token）。
// 禁止在别处写字面量 1000/1000000 做除数——统一引用本常量。
const BillingTokensPerUnit = 1000000

// PriceRule 匹配到的费率
type PriceRule struct {
	Model        string
	Input        float64
	Output       float64
	Cached       float64
	AutoFamily   bool
	FamilyNote   string
	OffpeakUsed  bool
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
	t = t.In(a.loc)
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

// BillingModelCanonical 计费键归一。非 DeepSeek 家族原样返回（绝不猜测）。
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

// ---------------------------------------------------------------- 家族参考价

type familyRule struct {
	re    *regexp.Regexp
	price [3]float64 // 输入, 输出, 缓存命中（元/百万）
	note  string
}

func familyRules() []familyRule {
	return []familyRule{
		{regexp.MustCompile(`deepseek.*pro`), [3]float64{9, 27, 0.3}, "DeepSeek Pro 官方价"},
		{regexp.MustCompile(`deepseek`), [3]float64{2, 8, 0.04}, "DeepSeek Flash 官方价（高峰）"},
		{regexp.MustCompile(`glm.*flashx`), [3]float64{2, 7, 0.57}, "GLM-5.3-FlashX 官方价"},
		{regexp.MustCompile(`glm.*flash`), [3]float64{0.8, 2.8, 0.23}, "GLM-5.3-Flash 官方价"},
		{regexp.MustCompile(`glm-?5`), [3]float64{8, 28, 2}, "GLM-5.x 官方价"},
		{regexp.MustCompile(`glm`), [3]float64{1, 2, 0.5}, "GLM-4.x 参考价"},
		{regexp.MustCompile(`mimo.*ultraspeed`), [3]float64{30, 60, 0.25}, "MiMo V2.6 Pro UltraSpeed 官方价"},
		{regexp.MustCompile(`mimo.*pro`), [3]float64{3, 6, 0.025}, "MiMo V2.6 Pro 官方价"},
		{regexp.MustCompile(`mimo`), [3]float64{1, 2, 0.02}, "MiMo V2.6 Flash 官方价"},
		{regexp.MustCompile(`agnes`), [3]float64{1, 2, 0.1}, "Agnes 免费档参考价"},
		{regexp.MustCompile(`sensenova`), [3]float64{1, 2, 0.1}, "日日新免费档参考价"},
		{regexp.MustCompile(`^hy\d`), [3]float64{1, 2, 0.1}, "WorkBuddy 反代参考价"},
		{regexp.MustCompile(`gemini`), [3]float64{1, 2, 0.1}, "Gemini 免费档参考价"},
		{regexp.MustCompile(`kimi|moonshot`), [3]float64{1, 2, 0.1}, "Kimi 参考价"},
		{regexp.MustCompile(`qwen`), [3]float64{1, 2, 0.1}, "Qwen 参考价"},
		{regexp.MustCompile(`doubao`), [3]float64{1, 2, 0.1}, "豆包参考价"},
		{regexp.MustCompile(`claude`), [3]float64{1, 2, 0.1}, "Claude 参考价"},
		{regexp.MustCompile(`gpt|^o\d`), [3]float64{1, 2, 0.1}, "GPT 参考价"},
		{regexp.MustCompile(`glm|llama|mistral|gemma|codestral`), [3]float64{1, 2, 0.5}, "开源模型参考价"},
	}
}

func normalizeFamilyName(model string) string {
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	return strings.NewReplacer("_", "-", " ", "-").Replace(name)
}

// BillingFamilyPrice 按模型名查家族参考价；未命中返回 nil
func BillingFamilyPrice(model string) *[3]float64 {
	name := normalizeFamilyName(model)
	if name == "" {
		return nil
	}
	for _, r := range familyRules() {
		if r.re.MatchString(name) {
			p := r.price
			return &p
		}
	}
	return nil
}

// BillingFamilyNote 家族命中时的可读说明
func BillingFamilyNote(model string) string {
	name := normalizeFamilyName(model)
	for _, r := range familyRules() {
		if r.re.MatchString(name) {
			return r.note
		}
	}
	return ""
}

// ---------------------------------------------------------------- 费率匹配

// BillingPrice 匹配费率。返回 nil = 该源+模型未配价，不计费。
func (a *App) BillingPrice(sourceID int, model string) *PriceRule {
	canon := BillingModelCanonical(model)
	rows, err := a.DB.Query(
		`SELECT model, input_price, output_price, cached_price,
		        input_price_offpeak, output_price_offpeak, cached_price_offpeak,
		        (CASE WHEN source_id IS NOT NULL THEN 1 ELSE 0 END) + (CASE WHEN model <> '*' THEN 2 ELSE 0 END) AS score
		 FROM price_rules
		 WHERE enabled = 1 AND (source_id = ? OR source_id IS NULL) AND (model = ? OR model = '*')
		 ORDER BY score DESC, id ASC LIMIT 1`, sourceID, canon)
	if err != nil || len(rows) == 0 {
		return nil
	}
	r := rows[0]
	pr := &PriceRule{
		Model:  strOf(r, "model"),
		Input:  floatOf(r, "input_price"),
		Output: floatOf(r, "output_price"),
		Cached: floatOf(r, "cached_price"),
	}
	// 命中通配规则时用家族参考价覆盖（新增模型不必手工配价）
	if pr.Model == "*" {
		if fam := BillingFamilyPrice(model); fam != nil {
			pr.Input, pr.Output, pr.Cached = fam[0], fam[1], fam[2]
			pr.AutoFamily = true
			pr.FamilyNote = BillingFamilyNote(model)
		}
	}
	// 谷时：优先取 *_offpeak；NULL 说明该规则没有峰谷区分
	if !a.BillingIsPeak(nil) {
		if v, ok := r["input_price_offpeak"]; ok && v != nil {
			pr.Input = floatOf(r, "input_price_offpeak")
			pr.OffpeakUsed = true
		}
		if v, ok := r["output_price_offpeak"]; ok && v != nil {
			pr.Output = floatOf(r, "output_price_offpeak")
			pr.OffpeakUsed = true
		}
		if v, ok := r["cached_price_offpeak"]; ok && v != nil {
			pr.Cached = floatOf(r, "cached_price_offpeak")
			pr.OffpeakUsed = true
		}
	}
	return pr
}

// BillingTokens 用量
type BillingTokens struct {
	Prompt     int
	Completion int
	Cached     int
}

// BillingCost 按 token 计价（输入不含命中缓存部分，缓存走 cached 单价）
func BillingCost(p *PriceRule, t BillingTokens) float64 {
	if p == nil {
		return 0
	}
	prompt := maxInt(0, t.Prompt)
	output := maxInt(0, t.Completion)
	cached := minInt(prompt, maxInt(0, t.Cached))
	gross := float64(prompt-cached)*p.Input +
		float64(cached)*p.Cached +
		float64(output)*p.Output
	return roundTo(gross/float64(BillingTokensPerUnit), 6)
}

// BillingGate 请求前余额门。返回 nil 放行，否则返回错误描述。
func (a *App) BillingGate(c *Client) *GateError {
	if !a.BillingEnforced() || BillingUserID(c) <= 0 {
		return nil
	}
	balance := floatOf(c.User, "balance")
	if balance <= 0 {
		return &GateError{
			Code:    402,
			Type:    "insufficient_user_quota",
			Message: "余额不足，请充值后再试（当前 " + FmtMoney(balance, 4) + " 元）",
		}
	}
	limit := floatOf(c.Key, "quota_limit")
	if limit > 0 && floatOf(c.Key, "quota_used") >= limit {
		return &GateError{
			Code:    403,
			Type:    "quota_exceeded",
			Message: "本密钥累计消费已达上限 " + FmtMoney(limit, 4) + " 元，如需继续请联系管理员调整",
		}
	}
	return nil
}

// GateError 余额门拒绝
type GateError struct {
	Code    int
	Type    string
	Message string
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

// parseFloatLoose 宽松浮点解析（十进制字符串，允许负号与小数点）
func parseFloatLoose(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	neg := false
	i := 0
	if s[0] == '-' {
		neg = true
		i++
	} else if s[0] == '+' {
		i++
	}
	var intPart, fracPart float64
	div := 1.0
	seenDot := false
	for ; i < len(s); i++ {
		c := s[i]
		if c == '.' && !seenDot {
			seenDot = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		if seenDot {
			div *= 10
			fracPart += float64(c-'0') / div
		} else {
			intPart = intPart*10 + float64(c-'0')
		}
	}
	v := intPart + fracPart
	if neg {
		v = -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// roundTo 四舍五入到指定小数位（对应 PHP round）
func roundTo(v float64, dec int) float64 {
	p := math.Pow(10, float64(dec))
	return math.Round(v*p) / p
}

// formatFloatFixed 定点格式化（对应 PHP number_format 无千分位）
func formatFloatFixed(v float64, dec int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	p := math.Pow(10, float64(dec))
	r := math.Round(v * p)
	intPart := math.Floor(r / p)
	frac := r - intPart*p
	s := formatInt(int64(intPart))
	if dec > 0 {
		fs := formatInt(int64(frac))
		for len(fs) < dec {
			fs = "0" + fs
		}
		s += "." + fs
	}
	if neg && (intPart != 0 || frac != 0) {
		s = "-" + s
	}
	return s
}

func formatInt(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
