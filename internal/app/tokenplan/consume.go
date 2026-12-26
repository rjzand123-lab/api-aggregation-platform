// 套餐域服务：购买实例、有效套餐匹配、预扣/结算/退款/过期。
// 并发模型：所有改额度的操作都在 Store.WithLock 内完成（生产 = 事务 + 行锁，测试 = 进程内互斥），额度修改一律「读-校验-写」
// 原子，同套餐 50 并发只会扣到总额度、不会超扣。额度守恒：remaining = quota_tokens_total - quota_tokens_used -
// quota_tokens_reserved >= 0；预扣时 reserved += n，结算时 reserved -= 预扣量、used += 实际量，释放时 reserved -= 预扣量；
// 过期/退款只接受无在途预扣的实例。详见 ADR 0006 §8。
package tokenplan

import (
	"fmt"
	"math"
	"time"
)

// Service 套餐域服务（无状态，所有状态在 Store 里）
type Service struct {
	store Store
	now   func() time.Time
}

// NewService 默认用 time.Now
func NewService(store Store) *Service {
	return &Service{store: store, now: func() time.Time { return time.Now() }}
}

// NewServiceWithClock 注入时钟（测试用）
func NewServiceWithClock(store Store, now func() time.Time) *Service {
	return &Service{store: store, now: now}
}

// nowIsZero 时钟兜底
func (s *Service) nowOrNow() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// ---- 资源池 / 套餐产品 ----

// ListPools 列出资源池
func (s *Service) ListPools() ([]ResourcePool, error) { return s.store.ListPools() }

// CreatePlan 创建套餐产品（额度与售价分离：此调用不涉及金额）
//
// 校验：名称非空、额度 > 0、有效期 >= 0（0=永久）、资源池必须是四级之一、
// token_unit_divisor 默认 1（0 视作 1，负值拒绝）。计划版本默认 1。
func (s *Service) CreatePlan(p *Plan) error {
	if p == nil {
		return fmt.Errorf("%w: nil", ErrPlanInvalid)
	}
	if p.PlanVersion <= 0 {
		p.PlanVersion = 1
	}
	if p.TokenDivisor == 0 {
		p.TokenDivisor = 1
	}
	if p.Status == 0 {
		p.Status = 1
	}
	if err := validatePlan(*p); err != nil {
		return err
	}
	if pool, err := s.store.GetPool(p.PoolCode); err != nil {
		return err
	} else if pool != nil {
		p.PoolID = pool.ID
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = s.nowOrNow()
	}
	return s.store.CreatePlan(p)
}

// GetPlan 取套餐产品
func (s *Service) GetPlan(id int64) (*Plan, error) { return s.store.GetPlan(id) }

// ListPlans 列出套餐产品
func (s *Service) ListPlans() ([]*Plan, error) { return s.store.ListPlans() }

// ---- 购买 ----

// PurchaseInput 购买套餐入参
type PurchaseInput struct {
	UserID         int64
	PlanID         int64
	PricePaidU     int64  // 实付金额（µ 元，由支付/订单侧定价后传入）
	IdempotencyKey string // 支付订单号/幂等键（唯一）
	PurchasedAt    *time.Time
}

// PurchasePlan 购买套餐实例
//
// 幂等：同一 IdempotencyKey 重复调用返回已存在的实例（不重复扣款、不重复给额度）。
// 有效期：valid_days > 0 时 expires_at = purchased_at + valid_days 天；<=0 永不过期。
// 调用方（支付回调）负责在此前后写账本分录 plan_purchase —— 本包 FAQ 不写账本。
func (s *Service) PurchasePlan(in PurchaseInput) (*Purchase, error) {
	if in.UserID <= 0 {
		return nil, fmt.Errorf("%w: user_id 非法", ErrPurchaseNotFound)
	}
	if in.PricePaidU < 0 {
		return nil, fmt.Errorf("%w: 实付金额不能为负", ErrPlanInvalid)
	}
	if in.PlanID <= 0 {
		return nil, ErrPlanNotFound
	}
	plan, err := s.store.GetPlan(in.PlanID)
	if err != nil {
		return nil, err
	}
	now := s.nowOrNow()
	if in.PurchasedAt != nil {
		now = *in.PurchasedAt
	}
	var created *Purchase
	err = s.store.WithLock(func() error {
		if in.IdempotencyKey != "" {
			if ex, e := s.store.FindPurchaseByKey(in.IdempotencyKey); e != nil {
				return e
			} else if ex != nil {
				// 幂等重放：返回同一实例
				created = ex
				return nil
			}
		}
		p := &Purchase{
			UserID:           in.UserID,
			PlanID:           plan.ID,
			PlanVersion:      plan.PlanVersion,
			PoolCode:         plan.PoolCode,
			QuotaTokensTotal: plan.QuotaTokens,
			Status:           PurchaseActive,
			PurchasedAt:      now,
			PricePaidU:       in.PricePaidU,
			IdempotencyKey:   in.IdempotencyKey,
		}
		if plan.ValidDays > 0 {
			exp := now.AddDate(0, 0, plan.ValidDays)
			p.ExpiresAt = &exp
		}
		if err := s.store.CreatePurchase(p); err != nil {
			return err
		}
		created = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// GetPurchase 取购买实例
func (s *Service) GetPurchase(id int64) (*Purchase, error) { return s.store.GetPurchase(id) }

// ListUserPurchases 列出用户全部购买实例
func (s *Service) ListUserPurchases(userID int64) ([]*Purchase, error) {
	return s.store.ListUserPurchases(userID)
}

// MatchPlan 按请求源所属资源池匹配用户的有效套餐（不跨级：只匹配 pool_code 相等）
//
// 返回 nil 表示没有可用套餐（调用方走余额按量通道）。
// 优先级：同池有效实例里「先到期先用」（FIFO，见 store.ListActivePurchases 排序）。
func (s *Service) MatchPlan(userID int64, poolCode string) (*Purchase, error) {
	if _, ok := PoolByCode(poolCode); !ok {
		return nil, fmt.Errorf("%w: %q", ErrPoolInvalid, poolCode)
	}
	list, err := s.store.ListActivePurchases(userID, poolCode)
	if err != nil {
		return nil, err
	}
	now := s.nowOrNow()
	for _, p := range list {
		if p.CanUse(now) {
			return p, nil
		}
	}
	return nil, nil
}

// ---- 预扣 ----

// ReserveInput 预扣入参
type ReserveInput struct {
	UserID       int64  // 用户（用于归属校验；0=不校验）
	RequestID    string // 请求唯一 id（token_plan_reservations.request_id 唯一）
	PoolCode     string // 请求源所属资源池（必须与套餐池相等）
	EstimateToks int64  // 预估最大额度消耗（按 PlanTokens 口径估算）
}

// ReserveResult 预扣结果
type ReserveResult struct {
	PurchaseID int64 `json:"purchase_id"`
	Reserved   int64 `json:"reserved_tokens"`
	Remaining  int64 `json:"remaining_tokens"`
}

// Reserve 预扣额度。语义：校验套餐与资源池匹配（没找到有效套餐返回 ErrPurchaseNotFound，调用方转余额通道）；
// 额度不足（remaining < 预估）返回 ErrQuotaExhausted；request_id 幂等（已有同号预扣单时返回已冻结额度）；
// 并发安全（整个读-校验-写在 WithLock 内）。
func (s *Service) Reserve(in ReserveInput) (*ReserveResult, error) {
	if in.RequestID == "" {
		return nil, fmt.Errorf("%w: request_id 为空", ErrPlanInvalid)
	}
	if in.EstimateToks < 0 {
		return nil, fmt.Errorf("%w: 预估额度不能为负", ErrPlanInvalid)
	}
	if _, ok := PoolByCode(in.PoolCode); !ok {
		return nil, fmt.Errorf("%w: %q", ErrPoolInvalid, in.PoolCode)
	}
	var res *ReserveResult
	err := s.store.WithLock(func() error {
		// request_id 幂等
		if ex, err := s.store.GetReservation(in.RequestID); err != nil {
			return err
		} else if ex != nil {
			if ex.Status != ReservationActive {
				return fmt.Errorf("%w: 预扣单 %q 状态为 %s", ErrDuplicate, in.RequestID, ex.Status)
			}
			p, err := s.store.GetPurchase(ex.PurchaseID)
			if err != nil {
				return err
			}
			res = &ReserveResult{PurchaseID: p.ID, Reserved: ex.ReservedTokens, Remaining: p.Remaining()}
			return nil
		}
		now := s.nowOrNow()
		// 找同池有效套餐（FIFO）
		cands, err := s.store.ListActivePurchases(in.UserID, in.PoolCode)
		if err != nil {
			return err
		}
		var target *Purchase
		for _, p := range cands {
			if p.CanUse(now) && p.Remaining() >= in.EstimateToks {
				target = p
				break
			}
		}
		if target == nil {
			// 有同池有效套餐但余额不足 → 额度不足；否则 → 没有可用套餐
			for _, p := range cands {
				if p.CanUse(now) {
					return fmt.Errorf("%w: 需要 %d，剩余 %d", ErrQuotaExhausted, in.EstimateToks, p.Remaining())
				}
			}
			return fmt.Errorf("%w: 用户 %d 在资源池 %s 无可用的有效套餐", ErrPurchaseNotFound, in.UserID, in.PoolCode)
		}
		if target.PoolCode != in.PoolCode {
			// 双保险：存储侧必须精确匹配池，不跨级
			return fmt.Errorf("%w: 套餐池 %s != 请求池 %s", ErrPoolMismatch, target.PoolCode, in.PoolCode)
		}
		target.QuotaTokensReserved += in.EstimateToks
		r := &Reservation{
			RequestID:      in.RequestID,
			PurchaseID:     target.ID,
			ReservedTokens: in.EstimateToks,
			Status:         ReservationActive,
		}
		if err := s.store.CreateReservation(r); err != nil {
			return err
		}
		if in.EstimateToks >= target.QuotaTokensTotal-target.QuotaTokensUsed && target.Remaining() == 0 {
			// 刚好把额度全部预扣完：不改状态（还可能结算退回差额，变成可用），
			// 由结算/过期流程决定最终状态。
		}
		if err := s.store.UpdatePurchase(target); err != nil {
			return err
		}
		res = &ReserveResult{PurchaseID: target.ID, Reserved: in.EstimateToks, Remaining: target.Remaining()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// Release 释放预扣（上游无用量/失败时）：退回全部预扣额度，不写消费明细
//
// 幂等：已释放/已结算的预扣单直接返回成功（不重复回退）。
func (s *Service) Release(requestID string) error {
	if requestID == "" {
		return fmt.Errorf("%w: request_id 为空", ErrPlanInvalid)
	}
	return s.store.WithLock(func() error {
		r, err := s.store.GetReservation(requestID)
		if err != nil {
			return err
		}
		if r == nil {
			return nil // 没有预扣单：无事可做（上游失败未走套餐）
		}
		if r.Status != ReservationActive {
			return nil
		}
		p, err := s.store.GetPurchase(r.PurchaseID)
		if err != nil {
			return err
		}
		if p.QuotaTokensReserved >= r.ReservedTokens {
			p.QuotaTokensReserved -= r.ReservedTokens
		} else {
			p.QuotaTokensReserved = 0
		}
		r.Status = ReservationReleased
		if err := s.store.UpdateReservation(r); err != nil {
			return err
		}
		return s.store.UpdatePurchase(p)
	})
}

// ---- 结算 ----

// Usage 一次请求的原始用量（拆分口径同 app.SplitUsage）
type Usage struct {
	Prompt     int64 // 输入总量（含缓存命中）
	Completion int64 // 输出
	Cached     int64 // 缓存命中（可大于 Prompt，按现有口径只钳未命中）
}

// billTokens 合成计费 token（三项分别乘倍率后 round，再合成）
//
// 这是 app.PlanTokens 的算法复刻：tokensFromSplit 对三项各自 round 后相加，
// 缓存除数默认 1（billTokensFromParts 的 hit/divisor，divisor>=1 时整数除法
// 向下取整）。数值口径必须与现有 PlanTokens 逐 token 一致。
func billTokens(u Usage, m PartMultiplier, cacheDivisor int64) int64 {
	if cacheDivisor <= 0 {
		cacheDivisor = 1
	}
	prompt, hit, out := u.Prompt, u.Cached, u.Completion
	if prompt < 0 {
		prompt = 0
	}
	if hit < 0 {
		hit = 0
	}
	miss := prompt - hit
	if miss < 0 {
		miss = 0
	}
	if out < 0 {
		out = 0
	}
	billedHit := roundToInt64(float64(hit)*m.Hit) / cacheDivisor
	billedMiss := roundToInt64(float64(miss) * m.Miss)
	billedOut := roundToInt64(float64(out) * m.Out)
	n := billedHit + billedMiss + billedOut
	if n < 0 {
		return 0
	}
	return n
}

// roundToInt64 float 倍率乘整数后四舍五入（与 app 的 math.Round 一致）
func roundToInt64(v float64) int64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return int64(math.Round(v))
}

// PartMultiplier 三项跨模型倍率（与 app/usergrant.PartMultiplier 同构）
//
// 本包不依赖 usergrant（避免把 app 的引用拉进来），字段语义一致：
// 三项倍率 <=0 时按 1 处理（与 PartMultiplier.Normalize 一致）。
type PartMultiplier struct {
	Hit  float64
	Miss float64
	Out  float64
}

// normal 缺省倍率按 1（0/负数/NaN 视作 1）
func (m PartMultiplier) normal() PartMultiplier {
	fix := func(v float64) float64 {
		if v <= 0 || v != v { // v != v = NaN
			return 1
		}
		return v
	}
	return PartMultiplier{Hit: fix(m.Hit), Miss: fix(m.Miss), Out: fix(m.Out)}
}

// ConsumeInput 结算入参。请求主链路先 Reserve 拿到 purchase_id，上游完成后带真实用量调 Settle；
// 没有预扣单的请求不走套餐通道（返回 ErrPurchaseNotFound，由调用方走余额按量通道）——
// 套餐结算永远是「先预扣后结算」，不留无预扣直接扣的口子。
type ConsumeInput struct {
	RequestID       string
	RequestLogID    int64
	Model           string
	SourceID        int64
	PoolID          int64
	Usage           Usage
	Multiplier      PartMultiplier // 跨模型倍率（调用方从 app.CrossModelMultiplier 取）
	PriceSnapshotID int64          // 价格快照 id（结算只引用预扣时确定的那份快照）
}

// ConsumptionResult 结算结果
type ConsumptionResult struct {
	ConsumptionID int64 `json:"consumption_id"`
	PurchaseID    int64 `json:"purchase_id"`
	BilledTokens  int64 `json:"billed_tokens"`
	ChargedTokens int64 `json:"charged_tokens"` // = billed（当次实际扣减）
	Refunded      int64 `json:"refunded"`       // 预扣 − 实际（正数=退回）
	Shortfall     int64 `json:"shortfall"`      // 实际 − 预扣（正数=超出预扣，需额外扣/欠费）
	Remaining     int64 `json:"remaining_tokens"`
}

// Settle 结算：把预扣转成实际消耗并写逐笔明细（幂等）。预扣单不存在 → 视为未预扣直接按额度扣减（测试/补偿场景）；
// 预扣单已结算 → 返回已写入的明细（不重复扣）；实际 = PlanTokens(usage, multiplier)。实际 ≤ 预扣 → 退回差额（reserved 减预扣、
// used 加实际）；实际 > 预扣 → reserved 减预扣后再从剩余额度补扣，剩余不够则扣到 QuotaTokensUsed = total（不超扣，
// shortfall 记录差额，由上层决定欠费/拒绝策略）；写 token_plan_consumptions 一行（request_id 唯一）；用完后状态置 exhausted。
func (s *Service) Settle(in ConsumeInput) (*ConsumptionResult, error) {
	if in.RequestID == "" {
		return nil, fmt.Errorf("%w: request_id 为空", ErrPlanInvalid)
	}
	var out *ConsumptionResult
	err := s.store.WithLock(func() error {
		// 幂等：同 request_id 已结算 → 返回已有明细
		if ex, err := s.store.GetReservation(in.RequestID); err != nil {
			return err
		} else if ex != nil && ex.Status == ReservationSettled {
			// 已结算：按明细回放结果（不重复扣）
			p, e := s.store.GetPurchase(ex.PurchaseID)
			if e != nil {
				return e
			}
			cons, e := s.store.ListConsumptions(ex.PurchaseID)
			if e != nil {
				return e
			}
			for _, c := range cons {
				if c.RequestID == in.RequestID {
					out = &ConsumptionResult{ConsumptionID: c.ID, PurchaseID: c.PurchaseID,
						BilledTokens: c.BilledTokens, ChargedTokens: c.BilledTokens,
						Remaining: p.Remaining()}
					return nil
				}
			}
			return fmt.Errorf("%w: 预扣单已结算但无消费明细 %q", ErrDuplicate, in.RequestID)
		}
		var resv *Reservation
		if r, err := s.store.GetReservation(in.RequestID); err != nil {
			return err
		} else if r != nil {
			if r.Status != ReservationActive {
				return fmt.Errorf("%w: 预扣单状态为 %s", ErrPurchaseInactive, r.Status)
			}
			resv = r
		}

		if resv == nil {
			// 没有预扣单：此请求不在套餐通道上，调用方应走余额按量通道
			return fmt.Errorf("%w: 请求 %q 没有预扣单", ErrPurchaseNotFound, in.RequestID)
		}
		p, err := s.store.GetPurchase(resv.PurchaseID)
		if err != nil {
			return err
		}
		if p.Status != PurchaseActive {
			return fmt.Errorf("%w: 套餐实例状态 %s 不可结算", ErrPurchaseInactive, p.Status)
		}
		now := s.nowOrNow()
		if p.Expired(now) {
			return fmt.Errorf("%w: 套餐实例在结算时就已过期", ErrPurchaseExpired)
		}

		// 合成计费 token（缓存除数取套餐产品上的产品级快照，缺省 1）
		div := int64(1)
		if plan, e := s.store.GetPlan(p.PlanID); e == nil && plan != nil && plan.TokenDivisor > 0 {
			div = plan.TokenDivisor
		}
		billed := billTokens(in.Usage, in.Multiplier.normal(), div)

		// 先退回全部预扣，再按实际扣减已用；绝不使 used 超过 total（不超扣）
		if p.QuotaTokensReserved >= resv.ReservedTokens {
			p.QuotaTokensReserved -= resv.ReservedTokens
		} else {
			p.QuotaTokensReserved = 0
		}
		refunded := int64(0)
		shortfall := int64(0)
		if billed < resv.ReservedTokens {
			refunded = resv.ReservedTokens - billed
		} else if billed > resv.ReservedTokens {
			// 实际超预扣：差额需要补扣，记 shortfall（由上层决定欠费/拒绝策略）
			shortfall = billed - resv.ReservedTokens
		}
		avail := p.QuotaTokensTotal - p.QuotaTokensUsed
		if billed > avail {
			// 实际超出可用额度（预扣不足或并发把额度用完）：扣到 total 为止，
			// 差额记 shortfall 交由上层策略处理，绝不让 used 超过 total。
			shortfall += billed - avail
			p.QuotaTokensUsed = p.QuotaTokensTotal
		} else {
			p.QuotaTokensUsed += billed
		}
		if !p.Expired(now) && p.QuotaTokensUsed >= p.QuotaTokensTotal {
			p.Status = PurchaseExhausted
		}
		resv.Status = ReservationSettled
		// 逐笔明细：hit/miss/out 记原始三项（拆分口径同 SplitUsage）
		hitT, missT, outT := splitUsage(in.Usage)
		cons := &Consumption{
			PurchaseID:      p.ID,
			RequestID:       in.RequestID,
			RequestLogID:    in.RequestLogID,
			Model:           in.Model,
			SourceID:        in.SourceID,
			PoolID:          in.PoolID,
			HitTokens:       hitT,
			MissTokens:      missT,
			OutTokens:       outT,
			BilledTokens:    billed,
			PriceSnapshotID: in.PriceSnapshotID,
			CreatedAt:       s.nowOrNow().Format("2006-01-02 15:04:05"),
		}
		if err := s.store.CreateConsumption(cons); err != nil {
			return err
		}
		if err := s.store.UpdateReservation(resv); err != nil {
			return err
		}
		if err := s.store.UpdatePurchase(p); err != nil {
			return err
		}
		out = &ConsumptionResult{
			ConsumptionID: cons.ID, PurchaseID: p.ID,
			BilledTokens: billed, ChargedTokens: billed,
			Refunded: refunded, Shortfall: shortfall, Remaining: p.Remaining(),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// splitUsage 原始用量拆三项（SplitUsage 口径：命中不钳到 prompt，未命中钳 0）。
// 返回的 Usage 字段语义在此改名：Prompt 存**未命中**（miss）、Cached 存命中（hit）、Completion 存输出（out）；
// 入参 Prompt 是输入总量（含缓存命中）。调用方按 HitTokens=Cached / MissTokens=Prompt / OutTokens=Completion 读取。
func splitUsage(u Usage) (hit, miss, out int64) {
	prompt, h, o := u.Prompt, u.Cached, u.Completion
	if prompt < 0 {
		prompt = 0
	}
	if h < 0 {
		h = 0
	}
	m := prompt - h
	if m < 0 {
		m = 0
	}
	if o < 0 {
		o = 0
	}
	return h, m, o
}

// ---- 过期 ----

// ExpireResult 过期处理结果
type ExpireResult struct {
	PurchaseID    int64 `json:"purchase_id"`
	CancelledResv int64 `json:"cancelled_reserved"` // 过期时被取消的在途预扣总量
	UnusedTokens  int64 `json:"unused_tokens"`      // 过期作废的未使用额度
	Changed       bool  `json:"changed"`
}

// Expire 把已到期且仍 active 的实例置为 expired（写 plan_expire 状态/分录）
//
// now 不传用注入时钟。在途预扣（active reservation）一并作废（status=expired），
// 其冻结额度释放回未使用额度后随实例一起作废；结算时若发现预扣单已过期则拒绝。
// 幂等：已 expired/refunded/exhausted 的实例返回 Changed=false。
func (s *Service) Expire(purchaseID int64, now *time.Time) (*ExpireResult, error) {
	var out *ExpireResult
	err := s.store.WithLock(func() error {
		r, err := s.expireLocked(purchaseID, now)
		out = r
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// expireLocked 过期处理本体（调用方已持锁，不得再调 WithLock）
func (s *Service) expireLocked(purchaseID int64, now *time.Time) (*ExpireResult, error) {
	p, err := s.store.GetPurchase(purchaseID)
	if err != nil {
		return nil, err
	}
	t := s.nowOrNow()
	if now != nil {
		t = *now
	}
	out := &ExpireResult{PurchaseID: p.ID}
	if p.Status != PurchaseActive {
		return out, nil
	}
	if !p.Expired(t) {
		return out, nil
	}
	// 作废在途预扣
	resvs, err := s.store.ListReservationsByPurchase(p.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range resvs {
		if r.Status != ReservationActive {
			continue
		}
		r.Status = ReservationExpired
		out.CancelledResv += r.ReservedTokens
		if err := s.store.UpdateReservation(r); err != nil {
			return nil, err
		}
	}
	p.QuotaTokensReserved = 0
	p.Status = PurchaseExpired
	out.UnusedTokens = p.QuotaTokensTotal - p.QuotaTokensUsed
	if out.UnusedTokens < 0 {
		out.UnusedTokens = 0
	}
	out.Changed = true
	if err := s.store.UpdatePurchase(p); err != nil {
		return nil, err
	}
	return out, nil
}

// ExpireDue 扫描并过期所有已到期实例（后台定时任务调用），返回处理的实例数
func (s *Service) ExpireDue(now *time.Time) (int, error) {
	all, err := s.store.ListAllPurchases()
	if err != nil {
		return 0, err
	}
	// 生产侧等价 SQL：SELECT … WHERE status='active' AND expires_at<=?，逐条在事务内过期。
	n := 0
	for _, p := range all {
		if p.Status != PurchaseActive {
			continue
		}
		r, err := s.Expire(p.ID, now)
		if err != nil {
			return n, err
		}
		if r.Changed {
			n++
		}
	}
	return n, nil
}

// ---- 退款 ----

// RefundInput 退款入参
type RefundInput struct {
	PurchaseID int64
	Reason     string
	Operator   string
	// ApproveRequired 管理员审批开关：true=规则命中也要挂 pending 等审批；
	// false=规则命中直接置 executed 并标记实例 refunded。
	ApproveRequired bool
}

// RefundResult 退款结果
type RefundResult struct {
	RefundID int64  `json:"refund_id"`
	Status   string `json:"status"`
	AmountU  int64  `json:"amount_u"`
	Allowed  bool   `json:"allowed"`
	Reason   string `json:"reason"`
	RatioPPM int64  `json:"ratio_ppm"`
}

// Refund 申请/执行退款：按 RefundPolicy 规则化判定，写 token_plan_refunds。
// 规则不通过 → ErrRefundNotAllowed（不落退款单）；通过且 ApproveRequired=false → 退款单 status=executed、实例置 refunded；
// 通过且 ApproveRequired=true → 退款单 status=pending、实例保持 active。
// 退款金额的账本冲正（ledger plan_refund）由调用方拿到 executed 结果后写；实例状态变更在这里完成，保证「退一次只有一次」。
func (s *Service) Refund(in RefundInput) (*RefundResult, error) {
	if in.PurchaseID <= 0 {
		return nil, ErrPurchaseNotFound
	}
	var out *RefundResult
	err := s.store.WithLock(func() error {
		p, err := s.store.GetPurchase(in.PurchaseID)
		if err != nil {
			return err
		}
		rule := RefundPolicy(p, s.nowOrNow())
		if !rule.Allowed {
			return fmt.Errorf("%w: %s", ErrRefundNotAllowed, rule.Reason)
		}
		status := RefundExecuted
		if in.ApproveRequired {
			status = RefundPending
		}
		r := &Refund{
			PurchaseID: p.ID,
			AmountU:    rule.RefundU,
			Reason:     in.Reason,
			Operator:   in.Operator,
			Status:     status,
			CreatedAt:  s.nowOrNow().Format("2006-01-02 15:04:05"),
		}
		if err := s.store.CreateRefund(r); err != nil {
			return err
		}
		if status == RefundExecuted {
			if err := s.applyRefundLocked(p, r); err != nil {
				return err
			}
		}
		out = &RefundResult{RefundID: r.ID, Status: status, AmountU: rule.RefundU,
			Allowed: true, Reason: rule.Reason, RatioPPM: rule.RatioPPM}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// applyRefundLocked 执行退款落库：实例置 refunded（调用方已持有锁）
func (s *Service) applyRefundLocked(p *Purchase, r *Refund) error {
	if p.QuotaTokensReserved > 0 {
		return fmt.Errorf("%w: 仍有在途预扣", ErrRefundNotAllowed)
	}
	// 退款作废剩余额度：未使用额度归零（已用额度保留为历史事实）
	p.QuotaTokensTotal = p.QuotaTokensUsed
	p.Status = PurchaseRefunded
	r.Status = RefundExecuted
	if err := s.store.UpdateRefund(r); err != nil {
		return err
	}
	return s.store.UpdatePurchase(p)
}

// ApproveRefund 管理员审批退款：approve=true 执行退款并置实例 refunded；false 驳回
//
// 仅 pending 的退款单可审批（幂等：重复审批返回当前状态）。
// 审批通过时重新跑一遍 RefundPolicy（防止等待期间额度被用掉/已过期）。
func (s *Service) ApproveRefund(refundID int64, approve bool, operator string) (*Refund, error) {
	var out *Refund
	err := s.store.WithLock(func() error {
		r, err := s.store.FindRefund(refundID)
		if err != nil {
			return err
		}
		if r == nil {
			return fmt.Errorf("%w: 退款单 %d 不存在", ErrPurchaseNotFound, refundID)
		}
		if r.Status != RefundPending {
			out = r
			return nil
		}
		p, err := s.store.GetPurchase(r.PurchaseID)
		if err != nil {
			return err
		}
		if !approve {
			r.Status = RefundRejected
			r.Operator = operator
			if err := s.store.UpdateRefund(r); err != nil {
				return err
			}
			out = r
			return nil
		}
		// 审批通过：重新按当前状态计算退款规则
		rule := RefundPolicy(p, s.nowOrNow())
		if !rule.Allowed {
			return fmt.Errorf("%w: %s", ErrRefundNotAllowed, rule.Reason)
		}
		r.AmountU = rule.RefundU
		r.Operator = operator
		if err := s.applyRefundLocked(p, r); err != nil {
			return err
		}
		out = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
