// Package tokenplan 实现阶段 6 的 TokenPlan 套餐域：资源池、套餐产品、购买实例、额度预扣/结算/退款/过期与模拟定价。
// 边界：本包只负责套餐域，不接请求主链路、不写账本（ledger_entries 由 billingv2 负责）、不做旧 grantbatch 迁移；所有存储
// 访问收敛在 Store 接口上，测试侧用 MemoryStore。金额一律 int64 µ 元（1 元 = 1_000_000 µ），乘法走 money.MulDiv/MulPercent
// （math/big + roundHalfUp）；套餐「额度」是 token 数（int64），扣减口径沿用 app.PlanTokens（三项原始量 × 跨模型倍率合成
// 一个标量）；valid_days <= 0 表示永不过期（与旧赠送袋 expireDays 口径一致）。
package tokenplan

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"aiapigo/internal/app/money"
)

// 资源池 code（四级，顺序即 level 0..3）
const (
	PoolBasic        = "basic"
	PoolIntermediate = "intermediate"
	PoolAdvanced     = "advanced"
	PoolTop          = "top"
)

// 套餐实例状态
const (
	PurchaseActive    = "active"    // 有效，可继续消费
	PurchaseExhausted = "exhausted" // 额度用尽
	PurchaseExpired   = "expired"   // 已过期
	PurchaseRefunded  = "refunded"  // 已退款
)

// 退款单状态（规则化退款 + 管理员审批开关）
const (
	RefundAuto     = "auto"     // 规则命中且审批开关开，直接可执行
	RefundPending  = "pending"  // 待管理员审批（审批开关关）
	RefundApproved = "approved" // 审批通过
	RefundRejected = "rejected" // 审批驳回
	RefundExecuted = "executed" // 已实际执行（金额已冲正）
)

// 套餐/实例/退款错误
var (
	ErrPlanNotFound     = errors.New("tokenplan: 套餐产品不存在")
	ErrPlanInvalid      = errors.New("tokenplan: 套餐产品定义非法")
	ErrPoolInvalid      = errors.New("tokenplan: 未知资源池")
	ErrPurchaseNotFound = errors.New("tokenplan: 套餐实例不存在")
	ErrPoolMismatch     = errors.New("tokenplan: 资源池不匹配（套餐不自动跨级）")
	ErrPurchaseInactive = errors.New("tokenplan: 套餐实例非有效状态")
	ErrPurchaseExpired  = errors.New("tokenplan: 套餐实例已过期")
	ErrQuotaExhausted   = errors.New("tokenplan: 套餐额度不足")
	ErrDuplicate        = errors.New("tokenplan: 幂等键冲突（已处理过）")
	ErrRefundNotAllowed = errors.New("tokenplan: 当前状态不允许退款")
)

// ResourcePool 资源池：basic/intermediate/advanced/top 四级
type ResourcePool struct {
	ID     int64  `json:"id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Level  int    `json:"level"` // 0=basic 1=intermediate 2=advanced 3=top
	Status int    `json:"status"`
}

// Pools 内置四级资源池表（迁移种子与测试同源）
func Pools() []ResourcePool {
	return []ResourcePool{
		{Code: PoolBasic, Name: "初级", Level: 0, Status: 1},
		{Code: PoolIntermediate, Name: "中级", Level: 1, Status: 1},
		{Code: PoolAdvanced, Name: "高级", Level: 2, Status: 1},
		{Code: PoolTop, Name: "顶级", Level: 3, Status: 1},
	}
}

// PoolByCode 按 code 取内置资源池
func PoolByCode(code string) (ResourcePool, bool) {
	for _, p := range Pools() {
		if p.Code == code {
			return p, true
		}
	}
	return ResourcePool{}, false
}

// Plan 套餐产品：只描述「哪个资源池 + 多少额度 + 多久有效」。售价不放在这里
// （与额度分离，见 p6 §3.2）；购买时的实付价记在 Purchase.PricePaidU。
type Plan struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	PoolID          int64     `json:"pool_id"`
	PoolCode        string    `json:"pool_code"`
	PriceVersionID  int64     `json:"price_version_id"`
	PlanVersion     int       `json:"plan_version"`
	QuotaTokens     int64     `json:"quota_tokens"`
	TokenDivisor    int64     `json:"token_unit_divisor"` // 产品级缓存除数快照（默认 1，口径同现有 tokenPlanCacheDivisor）
	ValidDays       int       `json:"valid_days"`         // <=0 永久
	PurchaseTierMin int       `json:"purchase_tier_min"`  // 0=不限购买者档位；>0 表示最低档位（沿用按量档位口径）
	Status          int       `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
}

// Purchase 用户购买实例
type Purchase struct {
	ID                  int64      `json:"id"`
	UserID              int64      `json:"user_id"`
	PlanID              int64      `json:"plan_id"`
	PlanVersion         int        `json:"plan_version"`
	PoolCode            string     `json:"pool_code"`
	QuotaTokensTotal    int64      `json:"quota_tokens_total"`
	QuotaTokensUsed     int64      `json:"quota_tokens_used"`
	QuotaTokensReserved int64      `json:"quota_tokens_reserved"`
	Status              string     `json:"status"`
	PurchasedAt         time.Time  `json:"purchased_at"`
	ExpiresAt           *time.Time `json:"expires_at"`
	PricePaidU          int64      `json:"price_paid_u"`
	IdempotencyKey      string     `json:"idempotency_key"`
}

// Remaining 可用额度（总额 − 已用 − 在途预扣）
func (p *Purchase) Remaining() int64 {
	if p == nil {
		return 0
	}
	r := p.QuotaTokensTotal - p.QuotaTokensUsed - p.QuotaTokensReserved
	if r < 0 {
		return 0
	}
	return r
}

// Expired 在 now 时点是否已过期
//
// 过期判定只看 expires_at 与时间，不单看 status：过期是时间事实，status 只是
// 被 Expire 扫描回写后的结果，两者不能互相替代（否则 worker 没跑到时会放行过期包）。
func (p *Purchase) Expired(now time.Time) bool {
	return p != nil && p.ExpiresAt != nil && !now.Before(*p.ExpiresAt)
}

// CanUse 在 now 时点能否作为套餐通道（状态 active、未过期、有剩余额度）
func (p *Purchase) CanUse(now time.Time) bool {
	return p != nil && p.Status == PurchaseActive && !p.Expired(now) && p.Remaining() > 0
}

// RefundRule 一次退款的可退判定结果
type RefundRule struct {
	Allowed  bool   `json:"allowed"`
	Reason   string `json:"reason"`
	RefundU  int64  `json:"refund_u"`  // 应退金额（µ 元，四舍五入）
	RatioPPM int64  `json:"ratio_ppm"` // 已用比例（百万分比 0..1_000_000）
}

// RefundPolicy 退款规则：未使用（used+reserved == 0）→ 全额退；部分使用 → 按未使用比例退（四舍五入到 µ 元）；
// 已过期 / 已退款 / 已用尽 → 不可退。
// 「部分使用」的基数是 QuotaTokensUsed，不含在途预扣（在途预扣属于还没发生的消费，不能先按「已用」扣钱）；
// 但若有在途预扣也不能按「未使用」全额退——必须先结算/释放再退，这里直接判不可退并给出原因。
func RefundPolicy(p *Purchase, now time.Time) RefundRule {
	if p == nil {
		return RefundRule{Reason: "套餐实例不存在"}
	}
	if p.Status == PurchaseRefunded {
		return RefundRule{Reason: "该套餐已退款"}
	}
	if p.Expired(now) {
		return RefundRule{Reason: "套餐已过期，不可退款"}
	}
	used := p.QuotaTokensUsed
	if used < 0 {
		used = 0
	}
	if p.QuotaTokensReserved > 0 {
		return RefundRule{Reason: "仍有在途预扣未结算，暂不可退款"}
	}
	if p.QuotaTokensTotal <= 0 || used >= p.QuotaTokensTotal {
		return RefundRule{Reason: "额度已用尽，不可退款"}
	}
	if used == 0 {
		return RefundRule{Allowed: true, Reason: "未使用，全额退款", RefundU: p.PricePaidU, RatioPPM: 0}
	}
	unused := p.QuotaTokensTotal - used
	ratio, err := money.MulDiv(unused, money.Mill, p.QuotaTokensTotal)
	if err != nil {
		return RefundRule{Reason: "退款比例计算溢出"}
	}
	refund, err := money.MulDiv(p.PricePaidU, ratio, money.Mill)
	if err != nil {
		return RefundRule{Reason: "退款金额计算溢出"}
	}
	if refund < 0 {
		refund = 0
	}
	if refund > p.PricePaidU {
		refund = p.PricePaidU
	}
	return RefundRule{Allowed: true, Reason: "部分使用，按未使用比例退款", RefundU: refund, RatioPPM: ratio}
}

// validatePlan 套餐定义校验：名称、资源池、额度、有效期、除数都必须合法
func validatePlan(p Plan) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: 名称为空", ErrPlanInvalid)
	}
	if p.QuotaTokens <= 0 {
		return fmt.Errorf("%w: 额度必须为正", ErrPlanInvalid)
	}
	if p.ValidDays < 0 {
		return fmt.Errorf("%w: 有效期天数不能为负", ErrPlanInvalid)
	}
	if p.TokenDivisor < 0 {
		return fmt.Errorf("%w: token_unit_divisor 不能为负", ErrPlanInvalid)
	}
	if p.PoolCode == "" {
		return fmt.Errorf("%w: 未指定资源池", ErrPoolInvalid)
	}
	if _, ok := PoolByCode(p.PoolCode); !ok {
		return fmt.Errorf("%w: %q", ErrPoolInvalid, p.PoolCode)
	}
	return nil
}
