// 价格域：价格版本 / 价格规则 / 价格快照（p6-billing-tokenplan §3.2、§3.3、§6.2）。
// price_versions 版本（draft/active/retired，按 scope 隔离、带生效时间）；price_rules_v2 规则（源+模型+资源池+峰谷+
// 多模态单价+最低消费）；price_snapshots 每请求一份快照（规则整份 + 系数 + 分项金额，唯一 request_id，写入后无修改路径）。
// 规则匹配：原始模型名精确 > canon 归并 > '*' 通配，每轮源精确先于全局，同分按 id 升序；计价全链路 int64 µ 元、
// roundHalfUp、走 money.MulDiv；峰谷/节假日半价复用 BillingIsPeak / HolidayHalfApplies。完整口径见 ADR 0006 §3。
package billingv2

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aiapigo/internal/app/money"
)

// 价格版本作用域（§3.2）
const (
	ScopePlatform = "platform"
	ScopeSource   = "source"
	ScopePool     = "pool"
	ScopeUserTier = "user_tier"
)

// 价格版本状态
const (
	PriceDraft   = "draft"
	PriceActive  = "active"
	PriceRetired = "retired"
)

// 峰谷时段（对齐 internal/app/billing.go 的 billingPeakHours：含左不含右）
var peakHours = [][2]int{{9, 12}, {14, 18}}

// 跨档倍率表（对齐 internal/app/crosstier.go：跨 1/2/3 档统一 1.24；
// 2026-12-11 取值，下标 = 跨了几档）。
var defaultCrossTierFactors = []int64{1_000_000, 1_240_000, 1_240_000, 1_240_000}

// 用户等级倍率表（对齐 internal/app/usergrant/level.go：2026-11-27 起全部 1.0）。
var defaultLevelFactors = []int64{1_000_000, 1_000_000, 1_000_000, 1_000_000}

// 其他固定系数（millionths）
const (
	// PlatformFeeFactor 自有账号平台服务费（对齐 rating.go PlatformFeeFactor = 1%）
	PlatformFeeFactor int64 = 10_000
	// HolidayHalfFactor 节假日空闲时段半价（对齐 holiday.go 0.5）
	HolidayHalfFactor int64 = 500_000
)

// 模型名 canon 归并规则（与 internal/app/billing.go 同一表达式：
// deepseek-v4-flash 等 → deepseek-flash；deepseek-v4-pro 等 → deepseek-v4-pro）
var (
	reCanonFlash = regexp.MustCompile(`^deepseek-(?:v4(?:\.\d+)?-)?flash(?:-[a-z0-9][a-z0-9.\-]*)?$`)
	reCanonPro   = regexp.MustCompile(`^deepseek-(?:v4(?:\.\d+)?-)?pro(?:-[a-z0-9][a-z0-9.\-]*)?$`)
)

const (
	canonFlash = "deepseek-flash"
	canonPro   = "deepseek-v4-pro"
)

// 计价时刻统一按北京时间判定峰谷（与原 BillingIsPeak 的 locOrUTC 在线行为一致）
var priceLoc = time.FixedZone("CST", 8*3600)

// ErrPriceNotFound 生效版本缺失或该 源+模型+池 未配价。
var ErrPriceNotFound = errors.New("billingv2: 未找到匹配的价格规则")

// ---------------------------------------------------------------- 行值

// PriceVersion 价格版本（price_versions 一行）
type PriceVersion struct {
	ID            int64  `json:"id"`
	Scope         string `json:"scope"`
	Version       int    `json:"version"`
	Status        string `json:"status"`
	EffectiveFrom int64  `json:"effective_from"` // unix 秒，生效边界（含）
	CreatedBy     string `json:"created_by"`
	CreatedAt     int64  `json:"created_at"`
}

// PriceRuleV2 一条价格规则（price_rules_v2 一行）
//
// SourceID 0 表示全局（库中 NULL）；Model "*" 表示通配；Currency 空视为 CNY。
// 峰谷：Peak* 为高峰单价、Offpeak* 为空闲单价；未配置的那组（0）回落基础列
// （Input/Output/CacheRead/CacheWrite），即「未配谷价则全天同价」。
type PriceRuleV2 struct {
	ID               int64  `json:"id"`
	VersionID        int64  `json:"version_id"`
	SourceID         int64  `json:"source_id"`
	Model            string `json:"model"`
	AliasModel       string `json:"alias_model"`
	ResourcePool     string `json:"resource_pool"`
	Currency         string `json:"currency"`
	Input            int64  `json:"input_microusd"`
	Output           int64  `json:"output_microusd"`
	CacheRead        int64  `json:"cache_read_microusd"`
	CacheWrite       int64  `json:"cache_write_microusd"`
	ImagePerUnit     int64  `json:"image_per_unit"`
	AudioPerSec      int64  `json:"audio_per_sec"`
	VideoPerSec      int64  `json:"video_per_sec"`
	MinCharge        int64  `json:"min_charge"`
	FreeQuota        int64  `json:"free_quota"`
	PeakInput        int64  `json:"peak_input_microusd"`
	PeakOutput       int64  `json:"peak_output_microusd"`
	PeakCacheRead    int64  `json:"peak_cache_read_microusd"`
	PeakCacheWrite   int64  `json:"peak_cache_write_microusd"`
	OffpeakInput     int64  `json:"offpeak_input_microusd"`
	OffpeakOutput    int64  `json:"offpeak_output_microusd"`
	OffpeakCacheRead int64  `json:"offpeak_cache_read_microusd"`
	OffpeakCacheWr   int64  `json:"offpeak_cache_write_microusd"`
	// TierFactorsJSON 按用户等级覆盖倍率 JSON（如 {"0":1.0,"1":0.9}，倍率小数）；
	// 空=用版本外默认等级表（全 1.0）。
	TierFactorsJSON string `json:"tier_factors_json"`
	Note            string `json:"note"`
	CreatedAt       int64  `json:"created_at"`
}

// PriceSnapshotRecord 价格快照（price_snapshots 一行，§3.2）
type PriceSnapshotRecord struct {
	ID            int64  `json:"id"`
	RequestID     string `json:"request_id"`
	RequestLogID  int64  `json:"request_log_id"`
	VersionID     int64  `json:"version_id"`
	SourceID      int64  `json:"source_id"`
	Model         string `json:"model"`
	Pool          string `json:"pool"`
	RulesJSON     string `json:"rules_json"`
	FactorsJSON   string `json:"factors_json"`
	ComputedCostU int64  `json:"computed_cost_u"`
	CostJSON      string `json:"cost_json"`
	CreatedAt     int64  `json:"created_at"`
}

// ---------------------------------------------------------------- 快照 JSON 结构

// RulesDoc rules_json：本次匹配到的规则整份 + 匹配命中信息。
// 写入快照后不可变；之后改价只影响新版本的新快照。
type RulesDoc struct {
	RuleID           int64  `json:"rule_id"`
	VersionID        int64  `json:"version_id"`
	SourceID         int64  `json:"source_id"`
	Model            string `json:"model"`       // 规则行上的模型名（可能是 "*"）
	RequestModel     string `json:"req_model"`   // 请求的原始模型名
	AliasModel       string `json:"alias_model"` // canon 归并后的模型名
	ResourcePool     string `json:"resource_pool"`
	Currency         string `json:"currency"`
	Peak             bool   `json:"peak"`    // 命中时刻是否高峰
	Holiday          bool   `json:"holiday"` // 是否套用节假日半价
	Input            int64  `json:"input"`
	Output           int64  `json:"output"`
	CacheRead        int64  `json:"cache_read"`
	CacheWrite       int64  `json:"cache_write"`
	ListedInput      int64  `json:"listed_input"`
	ListedOutput     int64  `json:"listed_output"`
	ListedCacheRead  int64  `json:"listed_cache_read"`
	ListedCacheWrite int64  `json:"listed_cache_write"`
	PeakInput        int64  `json:"peak_input"`
	PeakOutput       int64  `json:"peak_output"`
	PeakCacheRead    int64  `json:"peak_cache_read"`
	PeakCacheWrite   int64  `json:"peak_cache_write"`
	OffpeakInput     int64  `json:"offpeak_input"`
	OffpeakOutput    int64  `json:"offpeak_output"`
	OffpeakCacheRead int64  `json:"offpeak_cache_read"`
	OffpeakCacheWr   int64  `json:"offpeak_cache_write"`
	ImagePerUnit     int64  `json:"image_per_unit"`
	AudioPerSec      int64  `json:"audio_per_sec"`
	VideoPerSec      int64  `json:"video_per_sec"`
	MinCharge        int64  `json:"min_charge"`
	FreeQuota        int64  `json:"free_quota"`
	Note             string `json:"note,omitempty"`
}

// FactorsDoc factors_json：等级/跨档/池/套餐/自有账号/节假日/免费额度系数与综合系数，
// 全部 millionths（1_000_000 = 1.0 倍）。快照冻结后不再随配置变化。
type FactorsDoc struct {
	Level      int64   `json:"level"`
	CrossTier  int64   `json:"cross_tier"`
	Pool       int64   `json:"pool"`
	Plan       int64   `json:"plan"`
	OwnAccount int64   `json:"own_account"`
	Holiday    int64   `json:"holiday"`
	FreeQuota  bool    `json:"free_quota_used"`
	FreeModel  bool    `json:"free_model"`
	Total      int64   `json:"total"`
	UserTier   int     `json:"user_tier"`
	TargetTier int     `json:"target_tier"`
	VersionIDs []int64 `json:"version_ids"`
}

// CostItem 单个分项金额（µ 元）与用量计数
type CostItem struct {
	Units  int64 `json:"units,omitempty"`
	Amount int64 `json:"amount_u"`
}

// CostDoc cost_json：分项金额 + 系数前后合计 + 最低消费 + 最终金额（µ 元）
type CostDoc struct {
	Input        CostItem `json:"input"`
	CacheRead    CostItem `json:"cache_read"`
	CacheWrite   CostItem `json:"cache_write"`
	Output       CostItem `json:"output"`
	Image        CostItem `json:"image"`
	Audio        CostItem `json:"audio"`
	Video        CostItem `json:"video"`
	File         CostItem `json:"file"`
	Subtotal     int64    `json:"subtotal_u"`
	AfterFactor  int64    `json:"after_factor_u"`
	MinCharge    int64    `json:"min_charge_u"`
	Final        int64    `json:"final_u"`
	FreeModel    bool     `json:"free_model,omitempty"`
	FreeQuotaHit bool     `json:"free_quota_hit,omitempty"`
	Currency     string   `json:"currency,omitempty"`
}

// PriceSnapshotView 快照只读展开视图（结算 / 后台查询用）
type PriceSnapshotView struct {
	Snapshot *PriceSnapshotRecord
	Rules    *RulesDoc
	Factors  *FactorsDoc
	Cost     *CostDoc
}

// ---------------------------------------------------------------- 输入/用量

// PriceUsage 计价用量（结算层 finalize.go 的 Usage 是结算口径，这里是计价展开，
// 增加多模态计数：图片张数 / 音频秒 / 视频秒 / 文件 token / 缓存写入 token）。
type PriceUsage struct {
	Prompt     int64
	Completion int64
	Cached     int64
	CacheWrite int64
	ImageUnits int64
	AudioSec   int64
	VideoSec   int64
	FileTokens int64
}

// SnapshotInput 生成价格快照的输入
//
// RequestID 必填：快照按它唯一落库；同一 RequestID 再次 Resolve 直接返回原快照
// （幂等，不改写、不重算——改价不影响在途与历史）。
type SnapshotInput struct {
	RequestID    string
	RequestLogID int64
	SourceID     int64
	Model        string
	Pool         string // 资源池 code（basic/intermediate/advanced/top 等，空=不限）
	At           time.Time
	UserTier     int   // 用户等级（0..3）
	TargetTier   int   // 目标档位（源 tier，0..3）
	PlanFactor   int64 // 套餐系数 millionths（0 视为 1.0）
	OwnAccount   bool  // 自有账号（只收平台服务费）
	FreeModel    bool  // 免费模型（金额 0）
	FreeQuota    bool  // 本次由免费额度买单（系数 0）
	Usage        PriceUsage
	Holidays     map[string]bool // 法定节假日表（YYYY-MM-DD）；nil=无
	// 可覆盖项（测试与配置注入用；零值走默认表）
	CrossTierFactors []int64
	LevelFactors     []int64
	PeakHours        [][2]int
}

// ---------------------------------------------------------------- 存储接口

// PriceStore 价格域存储接口（真实实现走 DB，测试走 memPriceStore）。
//
// 语义：版本按 (scope, version) 唯一；同一 scope 同时只有一个 active；
// 规则按 id 更新（改价在该版本内更新规则，但历史快照不受影响——快照里是
// rules_json 拷贝，不是规则引用）；快照按 request_id 唯一、插入后不可改。
type PriceStore interface {
	EnsureVersion(v *PriceVersion) (*PriceVersion, bool, error)
	GetVersion(id int64) (*PriceVersion, error)
	ListVersions(scope string) ([]*PriceVersion, error)
	// ListActiveVersions 该 scope 在 at（unix 秒）已生效（effective_from <= at）的 active 版本
	ListActiveVersions(scope string, at int64) ([]*PriceVersion, error)
	// ActivateVersion draft → active（同 scope 其它 active → retired）
	ActivateVersion(id int64) (*PriceVersion, error)
	// RetireVersion active → retired（不可逆；版本不可变，只能新版本）
	RetireVersion(id int64) (*PriceVersion, error)

	InsertRule(r *PriceRuleV2) (*PriceRuleV2, error)
	UpdateRule(r *PriceRuleV2) (*PriceRuleV2, error)
	ListRules(versionID int64) ([]*PriceRuleV2, error)

	InsertSnapshot(s *PriceSnapshotRecord) (*PriceSnapshotRecord, bool, error)
	GetSnapshot(requestID string) (*PriceSnapshotRecord, error)
}

// PriceStore 不变量：EnsureVersion 重复插入返回已有行且 created=false；
// ActivateVersion 只在 draft 上成功，其它状态返回 ErrConflict；快照已存在时
// InsertSnapshot 返回首次落库的那份（不改写）。

// ---------------------------------------------------------------- 纯函数

// CanonicalModel 计费键归一（复刻 internal/app/billing.go BillingModelCanonical：
// 取最后一段路径、小写、下划线与空格转连字符；命中 flash/pro 家族规则归并，
// 其它模型原样返回，绝不猜测）。
func CanonicalModel(model string) string {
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

// PeakAt 给定时刻是否高峰时段（复刻 BillingIsPeak：北京时间工作日
// 9:00–12:00、14:00–18:00；周末与法定节假日全天空闲）。
func PeakAt(at time.Time, holidays map[string]bool, hours [][2]int) bool {
	if at.IsZero() {
		at = time.Now()
	}
	t := at.In(priceLoc)
	dow := int(t.Weekday())
	if dow == 0 || dow == 6 {
		return false
	}
	if holidays[t.Format("2006-01-02")] {
		return false
	}
	if len(hours) == 0 {
		hours = peakHours
	}
	hm := t.Hour()*60 + t.Minute()
	for _, r := range hours {
		if hm >= r[0]*60 && hm < r[1]*60 {
			return true
		}
	}
	return false
}

// HolidayHalfApplies 是否套用节假日半价（复刻 holiday.go HolidayHalfApplies）：
// 非高峰 + 国庆(10-01..10-07) 或 春节窗口(01-15..03-05 且节假日表命中)
// + 模型为 DeepSeek 系（2026-11-27 口径仅限 DeepSeek；设置关闭时不适用）。
func HolidayHalfApplies(at time.Time, holidays map[string]bool, model string) bool {
	if at.IsZero() {
		return false
	}
	t := at.In(priceLoc)
	if PeakAt(t, holidays, nil) {
		return false
	}
	if !SpringFestivalOrNationalDay(t, holidays) {
		return false
	}
	return strings.Contains(strings.ToLower(model), "deepseek")
}

// SpringFestivalOrNationalDay 日期是否在国庆或春节窗口内（holiday.go 同款判据）
func SpringFestivalOrNationalDay(t time.Time, holidays map[string]bool) bool {
	md := t.Format("01-02")
	if md >= "10-01" && md <= "10-07" {
		return true
	}
	if md < "01-15" || md > "03-05" {
		return false
	}
	return holidays[t.Format("2006-01-02")]
}

// CrossTierFactor 跨档倍率（复刻 crosstier.go CrossTierFactor：只向上跨档；
// 向下/同级 1.0；负值/越界回落 1.0 不多收也不少收）。
func CrossTierFactor(userLevel, targetTier int, table []int64) int64 {
	if userLevel < 0 || targetTier < 0 {
		return money.Mill
	}
	span := targetTier - userLevel
	if span <= 0 {
		return money.Mill
	}
	if len(table) == 0 {
		table = defaultCrossTierFactors
	}
	if span >= len(table) {
		span = len(table) - 1
	}
	if span < 0 || table[span] <= 0 {
		return money.Mill
	}
	return table[span]
}

// LevelFactor 等级倍率（表索引即等级，越界回落 1.0）
func LevelFactor(level int, table []int64) int64 {
	if level < 0 {
		return money.Mill
	}
	if len(table) == 0 {
		table = defaultLevelFactors
	}
	if level >= len(table) || table[level] <= 0 {
		return money.Mill
	}
	return table[level]
}

// EffectivePriceAt 按命中时段选出四项单价：
// 高峰取 Peak*（未配回落基础列）；空闲取 Offpeak*（未配回落基础列）；
// 两组都没配则全天同价 = 基础列（Input/Output/CacheRead/CacheWrite）。
func EffectivePriceAt(r *PriceRuleV2, peak bool) (input, output, cacheRead, cacheWrite int64) {
	if peak {
		return firstPos(r.PeakInput, r.Input),
			firstPos(r.PeakOutput, r.Output),
			firstPos(r.PeakCacheRead, r.CacheRead),
			firstPos(r.PeakCacheWrite, r.CacheWrite)
	}
	return firstPos(r.OffpeakInput, r.Input),
		firstPos(r.OffpeakOutput, r.Output),
		firstPos(r.OffpeakCacheRead, r.CacheRead),
		firstPos(r.OffpeakCacheWr, r.CacheWrite)
}

func firstPos(v, fallback int64) int64 {
	if v > 0 {
		return v
	}
	return fallback
}

// ruleMatchRank 一条规则对 (源, 模型, 池) 的匹配优先级排名（越大越优先，0=不匹配）。
// 模型：精确原始名 300 / canon 归并 200 / 通配 100；源：精确源 +20 / 全局 +0；
// 池：精确池 +30 / 不限（空或 '*'）+0。池限定规则只有池一致才参与；同分按 ID 升序。
func ruleMatchRank(r *PriceRuleV2, sourceID int64, models []string, canon, pool string) int {
	if r == nil {
		return 0
	}
	// 池：配了具体池时必须与请求池一致
	if r.ResourcePool != "" && r.ResourcePool != "*" {
		if r.ResourcePool != pool {
			return 0
		}
	}
	modelRank := 0
	switch {
	case containsStr(models, r.Model):
		modelRank = 300
	case r.Model == canon:
		modelRank = 200
	case r.Model == "*":
		modelRank = 100
	default:
		return 0
	}
	// 源：精确源优先；全局（0）次之；其它源的规则不匹配
	srcRank := 0
	switch {
	case r.SourceID == sourceID && sourceID > 0:
		srcRank = 20
	case r.SourceID == 0:
		srcRank = 0
	default:
		return 0
	}
	poolRank := 0
	if r.ResourcePool != "" && r.ResourcePool != "*" {
		poolRank = 30
	}
	return modelRank + srcRank + poolRank
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// matchRule 在版本规则中选出最优一条（无匹配返回 nil）
func matchRule(rules []*PriceRuleV2, sourceID int64, model, pool string) *PriceRuleV2 {
	raw := strings.TrimSpace(model)
	if raw == "" {
		return nil
	}
	canon := CanonicalModel(raw)
	models := []string{raw}
	if canon != raw {
		models = append(models, canon)
	}
	var best *PriceRuleV2
	bestRank := 0
	for _, r := range rules {
		rank := ruleMatchRank(r, sourceID, models, canon, pool)
		if rank <= 0 {
			continue
		}
		if rank > bestRank || (rank == bestRank && (best == nil || r.ID < best.ID)) {
			best, bestRank = r, rank
		}
	}
	return best
}

// tierOverride 解析规则 tier_factors_json 里某等级的倍率（如 {"0":1.0,"1":0.9}）。
// 倍率以小数或字符串给出，转 millionths；非法值不用（回落表值）。
func tierOverride(raw string, level int) (int64, bool) {
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return 0, false
	}
	v, ok := m[strconv.Itoa(level)]
	if !ok {
		return 0, false
	}
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, false
		}
		f = parsed
	default:
		return 0, false
	}
	if f <= 0 {
		return 0, false
	}
	return int64(f*float64(money.Mill) + 0.5), true
}

// ---------------------------------------------------------------- 计价

// ComputeCost 按规则 + 时段 + 综合系数 + 用量算分项与最终金额（纯函数）。
//
// 每一步走 money.MulDiv/MulPercent（big.Int + roundHalfUp，溢出返回错误）。
// 免费模型或免费额度：金额全 0（仍记录各分项用量便于审计，最低消费不兜底，
// 避免免费额度被最低消费反向收费）。
func ComputeCost(r *PriceRuleV2, peak bool, factor int64, freeModel, freeQuota bool, u PriceUsage) (*CostDoc, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: 规则为空", ErrInvalid)
	}
	doc := &CostDoc{Currency: "CNY", FreeModel: freeModel, FreeQuotaHit: freeQuota}
	if r.Currency != "" {
		doc.Currency = r.Currency
	}
	if freeModel || freeQuota {
		doc.Input = CostItem{Units: unitsOf(u)}
		doc.Output = CostItem{Units: max64(0, u.Completion)}
		doc.CacheRead = CostItem{Units: hitTokensOf(u)}
		doc.CacheWrite = CostItem{Units: max64(0, u.CacheWrite)}
		doc.Image = CostItem{Units: max64(0, u.ImageUnits)}
		doc.Audio = CostItem{Units: max64(0, u.AudioSec)}
		doc.Video = CostItem{Units: max64(0, u.VideoSec)}
		doc.File = CostItem{Units: max64(0, u.FileTokens)}
		return doc, nil
	}
	input, output, cacheRead, cacheWrite := EffectivePriceAt(r, peak)

	// 用量钳负（与 SplitUsage / BillingCost 口径：hit 不超 prompt，负值按 0）
	prompt := max64(0, u.Prompt)
	hit := max64(0, u.Cached)
	if hit > prompt {
		hit = prompt
	}
	miss := prompt - hit
	out := max64(0, u.Completion)

	var subtotal int64
	addItem := func(dst *CostItem, units, price int64) error {
		dst.Units = units
		if units <= 0 || price <= 0 {
			return nil
		}
		amt, err := money.MulDiv(units, price, 1_000_000)
		if err != nil {
			return fmt.Errorf("%w: 计价溢出: %v", ErrInvalid, err)
		}
		dst.Amount = amt
		sum, err := money.Add(subtotal, amt)
		if err != nil {
			return fmt.Errorf("%w: 计价溢出: %v", ErrInvalid, err)
		}
		subtotal = sum
		return nil
	}
	addMulItem := func(dst *CostItem, units, price int64) error {
		dst.Units = units
		if units <= 0 || price <= 0 {
			return nil
		}
		amt, err := money.MulDiv(units, price, 1)
		if err != nil {
			return fmt.Errorf("%w: 多模态计价溢出: %v", ErrInvalid, err)
		}
		dst.Amount = amt
		sum, err := money.Add(subtotal, amt)
		if err != nil {
			return fmt.Errorf("%w: 计价溢出: %v", ErrInvalid, err)
		}
		subtotal = sum
		return nil
	}
	// token 三项
	if err := addItem(&doc.Input, miss, input); err != nil {
		return nil, err
	}
	if err := addItem(&doc.CacheRead, hit, cacheRead); err != nil {
		return nil, err
	}
	if err := addItem(&doc.Output, out, output); err != nil {
		return nil, err
	}
	// 缓存写入：按 cache_write 单价 × 写入 token 数（未配价则不收）
	if err := addItem(&doc.CacheWrite, max64(0, u.CacheWrite), cacheWrite); err != nil {
		return nil, err
	}
	// 多模态：图片（张）/音频（秒）/视频（秒）。单价是 µ 元/单位（不是 µ 元/百万），
	// 金额 = units × price，直接相乘（溢出走 money 检查）。
	if err := addMulItem(&doc.Image, max64(0, u.ImageUnits), r.ImagePerUnit); err != nil {
		return nil, err
	}
	if err := addMulItem(&doc.Audio, max64(0, u.AudioSec), r.AudioPerSec); err != nil {
		return nil, err
	}
	if err := addMulItem(&doc.Video, max64(0, u.VideoSec), r.VideoPerSec); err != nil {
		return nil, err
	}
	// 文件：按 token 计费，沿用输入单价（规则未给单独文件价）
	if err := addItem(&doc.File, max64(0, u.FileTokens), input); err != nil {
		return nil, err
	}
	doc.Subtotal = subtotal

	// 综合系数（0 视为 1.0；多模态/缓存一并乘）
	f := factor
	if f <= 0 {
		f = money.Mill
	}
	after, err := money.MulPercent(subtotal, f)
	if err != nil {
		return nil, fmt.Errorf("%w: 系数运算溢出: %v", ErrInvalid, err)
	}
	doc.AfterFactor = after

	// 最低消费
	final := after
	doc.MinCharge = r.MinCharge
	if r.MinCharge > 0 && final < r.MinCharge {
		final = r.MinCharge
	}
	if final < 0 {
		final = 0
	}
	doc.Final = final
	return doc, nil
}

func unitsOf(u PriceUsage) int64 {
	prompt := max64(0, u.Prompt)
	hit := max64(0, u.Cached)
	if hit > prompt {
		hit = prompt
	}
	return prompt - hit
}

func hitTokensOf(u PriceUsage) int64 {
	prompt := max64(0, u.Prompt)
	hit := max64(0, u.Cached)
	if hit > prompt {
		hit = prompt
	}
	return hit
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// combineFactors 各系数相乘得综合系数（millionths，逐步 roundHalfUp，溢出报错）。
// 0 值按 1.0 跳过（FreeModel/FreeQuota 由调用方直接置 0，不走这里）。
func combineFactors(parts ...int64) (int64, error) {
	total := money.Mill
	for _, p := range parts {
		if p == 0 {
			continue
		}
		v, err := money.MulPercent(total, p)
		if err != nil {
			return 0, fmt.Errorf("%w: 系数运算溢出: %v", ErrInvalid, err)
		}
		total = v
	}
	if total < 0 {
		return 0, fmt.Errorf("%w: 综合系数为负 %d", ErrInvalid, total)
	}
	return total, nil
}

// ---------------------------------------------------------------- 解析

// Resolve 按 源 + 模型 + 池 + 时间 + 生效版本 取规则、计算、落 price_snapshots。
//
// 时间边界：at（零值取 now）∈ [effective_from, +∞)，版本必须 active；platform scope 无 active 版本 → ErrPriceNotFound。
// 幂等：同 RequestID 已落快照 → 原样返回（改价不影响历史/在途）；综合系数 = 等级 × 跨档 × 资源池 × 套餐
// × 自有账号平台费 × 节假日半价，免费模型或免费额度 → 0。详见 ADR 0006 §3。
func Resolve(st PriceStore, now func() time.Time, in SnapshotInput) (*PriceSnapshotRecord, error) {
	if st == nil {
		return nil, errors.New("billingv2: price store 未初始化")
	}
	if now == nil {
		now = time.Now
	}
	reqID := strings.TrimSpace(in.RequestID)
	model := strings.TrimSpace(in.Model)
	if reqID == "" || model == "" || in.SourceID < 0 {
		return nil, fmt.Errorf("%w: request_id/模型缺失或源为负", ErrInvalid)
	}
	if in.PlanFactor < 0 {
		return nil, fmt.Errorf("%w: 套餐系数为负 %d", ErrInvalid, in.PlanFactor)
	}
	// ① 幂等：已有快照直接返回（绝不重算）
	if existing, err := st.GetSnapshot(reqID); err == nil && existing != nil {
		return existing, nil
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	at := in.At
	if at.IsZero() {
		at = now()
	}
	atUnix := at.Unix()

	// ② 生效版本（platform scope，按生效时间边界）
	platformVersions, err := st.ListActiveVersions(ScopePlatform, atUnix)
	if err != nil {
		return nil, err
	}
	if len(platformVersions) == 0 {
		return nil, fmt.Errorf("%w: 时刻 %d 无生效的 platform 价格版本", ErrPriceNotFound, atUnix)
	}
	version := platformVersions[0]

	// ③ 版本规则匹配：源+模型+池
	rules, err := st.ListRules(version.ID)
	if err != nil {
		return nil, err
	}
	rule := matchRule(rules, in.SourceID, model, strings.TrimSpace(in.Pool))
	if rule == nil {
		return nil, fmt.Errorf("%w: 源 %d 模型 %q 池 %q 在版本 %d 无匹配规则",
			ErrPriceNotFound, in.SourceID, model, in.Pool, version.ID)
	}

	// ④ 时段与节假日
	peak := PeakAt(at, in.Holidays, in.PeakHours)
	holiday := HolidayHalfApplies(at, in.Holidays, model)

	// ⑤ 系数
	levelFactor := LevelFactor(in.UserTier, in.LevelFactors)
	if v, ok := tierOverride(rule.TierFactorsJSON, in.UserTier); ok {
		levelFactor = v
	}
	crossFactor := CrossTierFactor(in.UserTier, in.TargetTier, in.CrossTierFactors)
	poolFactor := int64(money.Mill) // 资源池倍率：版本/规则未存，默认 1.0（预留）
	planFactor := in.PlanFactor
	if planFactor <= 0 {
		planFactor = money.Mill
	}
	ownFactor := int64(money.Mill)
	if in.OwnAccount {
		ownFactor = PlatformFeeFactor
	}
	holidayFactor := int64(money.Mill)
	if holiday {
		holidayFactor = HolidayHalfFactor
	}
	totalFactor, err := combineFactors(levelFactor, crossFactor, poolFactor, planFactor, ownFactor, holidayFactor)
	if err != nil {
		return nil, err
	}
	freeQuota := in.FreeQuota
	if in.FreeModel || freeQuota {
		totalFactor = 0
	}

	// ⑥ 金额
	cost, err := ComputeCost(rule, peak, totalFactor, in.FreeModel, freeQuota, in.Usage)
	if err != nil {
		return nil, err
	}

	// ⑦ 规则整份 + 系数 JSON（快照冻结）
	input, output, cacheRead, cacheWrite := EffectivePriceAt(rule, peak)
	rulesDoc := RulesDoc{
		RuleID:           rule.ID,
		VersionID:        rule.VersionID,
		SourceID:         rule.SourceID,
		Model:            rule.Model,
		RequestModel:     model,
		AliasModel:       CanonicalModel(model),
		ResourcePool:     rule.ResourcePool,
		Currency:         rule.Currency,
		Peak:             peak,
		Holiday:          holiday,
		Input:            input,
		Output:           output,
		CacheRead:        cacheRead,
		CacheWrite:       cacheWrite,
		ListedInput:      rule.Input,
		ListedOutput:     rule.Output,
		ListedCacheRead:  rule.CacheRead,
		ListedCacheWrite: rule.CacheWrite,
		PeakInput:        rule.PeakInput,
		PeakOutput:       rule.PeakOutput,
		PeakCacheRead:    rule.PeakCacheRead,
		PeakCacheWrite:   rule.PeakCacheWrite,
		OffpeakInput:     rule.OffpeakInput,
		OffpeakOutput:    rule.OffpeakOutput,
		OffpeakCacheRead: rule.OffpeakCacheRead,
		OffpeakCacheWr:   rule.OffpeakCacheWr,
		ImagePerUnit:     rule.ImagePerUnit,
		AudioPerSec:      rule.AudioPerSec,
		VideoPerSec:      rule.VideoPerSec,
		MinCharge:        rule.MinCharge,
		FreeQuota:        rule.FreeQuota,
		Note:             rule.Note,
	}
	factorsDoc := FactorsDoc{
		Level:      levelFactor,
		CrossTier:  crossFactor,
		Pool:       poolFactor,
		Plan:       planFactor,
		OwnAccount: ownFactor,
		Holiday:    holidayFactor,
		FreeQuota:  freeQuota,
		FreeModel:  in.FreeModel,
		Total:      totalFactor,
		UserTier:   in.UserTier,
		TargetTier: in.TargetTier,
		VersionIDs: []int64{version.ID},
	}
	rulesJSON, err := json.Marshal(rulesDoc)
	if err != nil {
		return nil, fmt.Errorf("%w: rules_json 序列化失败: %v", ErrInvalid, err)
	}
	factorsJSON, err := json.Marshal(factorsDoc)
	if err != nil {
		return nil, fmt.Errorf("%w: factors_json 序列化失败: %v", ErrInvalid, err)
	}
	costJSON, err := json.Marshal(cost)
	if err != nil {
		return nil, fmt.Errorf("%w: cost_json 序列化失败: %v", ErrInvalid, err)
	}
	snap := &PriceSnapshotRecord{
		RequestID:     reqID,
		RequestLogID:  in.RequestLogID,
		VersionID:     version.ID,
		SourceID:      in.SourceID,
		Model:         model,
		Pool:          in.Pool,
		RulesJSON:     string(rulesJSON),
		FactorsJSON:   string(factorsJSON),
		ComputedCostU: cost.Final,
		CostJSON:      string(costJSON),
		CreatedAt:     now().Unix(),
	}
	stored, _, err := st.InsertSnapshot(snap)
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// ---------------------------------------------------------------- 视图/转换

// SnapshotView 把落库的快照 JSON 展开为只读视图（结算/后台查询用）。
func SnapshotView(s *PriceSnapshotRecord) (*PriceSnapshotView, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: 快照为空", ErrInvalid)
	}
	var rules RulesDoc
	var factors FactorsDoc
	var cost CostDoc
	if err := json.Unmarshal([]byte(s.RulesJSON), &rules); err != nil {
		return nil, fmt.Errorf("%w: rules_json 解析失败: %v", ErrInvalid, err)
	}
	if err := json.Unmarshal([]byte(s.FactorsJSON), &factors); err != nil {
		return nil, fmt.Errorf("%w: factors_json 解析失败: %v", ErrInvalid, err)
	}
	if err := json.Unmarshal([]byte(s.CostJSON), &cost); err != nil {
		return nil, fmt.Errorf("%w: cost_json 解析失败: %v", ErrInvalid, err)
	}
	return &PriceSnapshotView{Snapshot: s, Rules: &rules, Factors: &factors, Cost: &cost}, nil
}

// ToFinalizeSnapshot 转成结算层 finalize.go 的 PriceSnapshot（结算只认快照，
// 绝不重新取当前价）。Factor 取快照冻结的综合系数；Free 为免费模型或免费额度命中。
func (v *PriceSnapshotView) ToFinalizeSnapshot() PriceSnapshot {
	if v == nil || v.Snapshot == nil || v.Rules == nil || v.Factors == nil {
		return PriceSnapshot{}
	}
	return PriceSnapshot{
		InputMicrousd:     v.Rules.Input,
		OutputMicrousd:    v.Rules.Output,
		CacheReadMicrousd: v.Rules.CacheRead,
		Factor:            v.Factors.Total,
		Free:              v.Factors.FreeModel || v.Factors.FreeQuota,
	}
}

// PublishVersion 创建版本并激活（管理员发布新价入口）：
// 同 (scope, version) 已存在则直接返回；draft 激活为 active（同 scope 旧 active
// 自动 retired）；retired 版本不可重新激活（版本不可变，只能新版本）。
func PublishVersion(st PriceStore, v *PriceVersion) (*PriceVersion, bool, error) {
	if st == nil {
		return nil, false, errors.New("billingv2: price store 未初始化")
	}
	if err := validateScope(v.Scope); err != nil {
		return nil, false, err
	}
	if v.Version <= 0 {
		return nil, false, fmt.Errorf("%w: 版本号必须为正 %d", ErrInvalid, v.Version)
	}
	cur, created, err := st.EnsureVersion(v)
	if err != nil {
		return nil, false, err
	}
	if cur.Status == PriceActive {
		return cur, created, nil
	}
	if cur.Status != PriceDraft {
		return cur, created, fmt.Errorf("%w: 版本 %d 状态为 %s，不能激活", ErrConflict, cur.Version, cur.Status)
	}
	active, err := st.ActivateVersion(cur.ID)
	if err != nil {
		return nil, false, err
	}
	return active, created, nil
}

// validateScope 校验 scope 取值（§3.2 四类）
func validateScope(scope string) error {
	switch scope {
	case ScopePlatform, ScopeSource, ScopePool, ScopeUserTier:
		return nil
	}
	return fmt.Errorf("%w: 非法价格版本 scope %q（须为 platform/source/pool/user_tier）", ErrInvalid, scope)
}

// IsValidPriceStatus 校验版本状态取值
func IsValidPriceStatus(status string) bool {
	switch status {
	case PriceDraft, PriceActive, PriceRetired:
		return true
	}
	return false
}
