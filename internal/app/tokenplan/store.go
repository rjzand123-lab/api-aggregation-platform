// 套餐域的存储抽象与纯内存实现（测试/本地演示用）。Store 接口是套餐域唯一的数据访问面：生产侧由 SQL 实现，测试侧用
// MemoryStore；服务层（Service）只依赖这个接口，不直接碰数据库。WithLock 把一段「读-校验-写」包成原子区（生产侧 = 数据库
// 事务 + 行锁；内存侧 = 互斥锁）。MemoryStore 的锁是**可重入**的（按 goroutine 记持有者与重入深度）：Service 在 WithLock
// 里切调用存储方法，生产侧天然在同一个事务里、不会再次加锁，内存实现必须给出等价语义否则自锁死；可重入只针对同一 goroutine。
package tokenplan

import (
	"bytes"
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
)

// Reservation 预扣单（token_plan_reservations 一行）
type Reservation struct {
	ID             int64  `json:"id"`
	RequestID      string `json:"request_id"`
	PurchaseID     int64  `json:"purchase_id"`
	ReservedTokens int64  `json:"reserved_tokens"`
	Status         string `json:"status"`
	ExpiresAt      string `json:"expires_at"` // 站内时间字符串；空=不设逾期
}

// 预扣单状态
const (
	ReservationActive   = "active"
	ReservationSettled  = "settled"
	ReservationReleased = "released"
	ReservationExpired  = "expired"
)

// Consumption 逐笔消费明细（token_plan_consumptions 一行）
type Consumption struct {
	ID              int64  `json:"id"`
	PurchaseID      int64  `json:"purchase_id"`
	RequestID       string `json:"request_id"`
	RequestLogID    int64  `json:"request_log_id"`
	Model           string `json:"model"`
	SourceID        int64  `json:"source_id"`
	PoolID          int64  `json:"pool_id"`
	HitTokens       int64  `json:"hit_tokens"`
	MissTokens      int64  `json:"miss_tokens"`
	OutTokens       int64  `json:"out_tokens"`
	BilledTokens    int64  `json:"billed_tokens"`
	PriceSnapshotID int64  `json:"price_snapshot_id"`
	CreatedAt       string `json:"created_at"`
}

// Refund 退款单（token_plan_refunds 一行）
type Refund struct {
	ID         int64  `json:"id"`
	PurchaseID int64  `json:"purchase_id"`
	AmountU    int64  `json:"amount_u"`
	Reason     string `json:"reason"`
	Operator   string `json:"operator"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
}

// Store 套餐域存储接口
//
// 方法在 Service 的 WithLock 原子区内被调用；生产侧实现应保证「在事务内
// 调用时复用同一连接/事务，不另行加锁」。
type Store interface {
	// 资源池
	GetPool(code string) (*ResourcePool, error)
	ListPools() ([]ResourcePool, error)
	// 套餐产品
	CreatePlan(p *Plan) error
	GetPlan(id int64) (*Plan, error)
	GetPlanByNameVersion(name string, v int) (*Plan, error)
	ListPlans() ([]*Plan, error)
	// 购买实例
	CreatePurchase(p *Purchase) error
	GetPurchase(id int64) (*Purchase, error)
	FindPurchaseByKey(key string) (*Purchase, error)
	ListUserPurchases(userID int64) ([]*Purchase, error)
	ListActivePurchases(userID int64, poolCode string) ([]*Purchase, error)
	UpdatePurchase(p *Purchase) error
	ListAllPurchases() ([]*Purchase, error)
	// 预扣
	CreateReservation(r *Reservation) error
	GetReservation(requestID string) (*Reservation, error)
	ListReservationsByPurchase(purchaseID int64) ([]*Reservation, error)
	UpdateReservation(r *Reservation) error
	// 消费明细
	CreateConsumption(c *Consumption) error
	ListConsumptions(purchaseID int64) ([]*Consumption, error)
	// 退款
	CreateRefund(r *Refund) error
	ListRefunds(purchaseID int64) ([]*Refund, error)
	UpdateRefund(r *Refund) error
	FindRefund(id int64) (*Refund, error)

	// WithLock 在套餐域串行区执行 fn（生产侧 = 数据库事务，内存实现 = 可重入互斥锁）。
	// 所有会改额度/状态的操作必须在此内完成。
	WithLock(fn func() error) error
}

// memoryState 内存存储的内部状态（所有方法都假定调用方已持有 MemoryStore 锁）
type memoryState struct {
	pools         map[string]*ResourcePool
	plans         map[int64]*Plan
	purchases     map[int64]*Purchase
	reservations  map[string]*Reservation // key = request_id（唯一）
	resByPurchase map[int64][]*Reservation
	consumptions  map[int64][]*Consumption
	refunds       map[int64][]*Refund
	consumptionID map[string]bool // request_id 唯一（consumptions）
	nextPlanID    int64
	nextPurchase  int64
	nextReserve   int64
	nextConsume   int64
	nextRefund    int64
}

// MemoryStore 存储接口的进程内实现（测试用；语义与 SQL 侧一致：唯一约束模拟）
type MemoryStore struct {
	mu    sync.Mutex
	owner atomic.Int64 // 当前持有者 goroutine id（0=未持有；atomic 支持无锁快速判重入）
	depth atomic.Int32 // 重入深度
	state memoryState
}

// gid 当前 goroutine 标识（可重入锁需要；Go 无标准 API，从 runtime.Stack 首行取）
func gid() int64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	// 形如 "goroutine 123 [running]:"，取第二个字段
	fields := bytes.Fields(buf[:n])
	if len(fields) >= 2 {
		if v, err := strconv.ParseInt(string(fields[1]), 10, 64); err == nil {
			return v
		}
	}
	return 0
}

// lock 获取可重入锁
//
// 注意：必须在 s.mu.Lock() **之前**判断重入（owner 字段用 atomic 读写），
// 否则重入时第二次 s.mu.Lock() 会直接阻塞。
func (s *MemoryStore) lock() {
	me := gid()
	if s.owner.Load() == me {
		s.depth.Add(1)
		return
	}
	s.mu.Lock()
	if s.owner.Load() == me { // 双检：持锁后再次确认（同一 goroutine 不会并发进入此处）
		s.mu.Unlock()
		s.depth.Add(1)
		return
	}
	s.owner.Store(me)
	s.depth.Store(1)
}

// unlock 释放可重入锁
func (s *MemoryStore) unlock() {
	if s.depth.Add(-1) > 0 {
		return
	}
	s.depth.Store(0)
	s.owner.Store(0)
	s.mu.Unlock()
}

// NewMemoryStore 创建带内置四级资源池的内存存储
func NewMemoryStore() *MemoryStore {
	s := &MemoryStore{}
	s.state = memoryState{
		pools:         map[string]*ResourcePool{},
		plans:         map[int64]*Plan{},
		purchases:     map[int64]*Purchase{},
		reservations:  map[string]*Reservation{},
		resByPurchase: map[int64][]*Reservation{},
		consumptions:  map[int64][]*Consumption{},
		refunds:       map[int64][]*Refund{},
		consumptionID: map[string]bool{},
	}
	for _, p := range Pools() {
		pc := p
		pc.ID = int64(pc.Level) + 1
		pc.Status = 1
		s.state.pools[pc.Code] = &pc
	}
	return s
}

// WithLock 串行执行（与 SQL 事务的临界区等价）；可重入
func (s *MemoryStore) WithLock(fn func() error) error {
	s.lock()
	defer s.unlock()
	return fn()
}

// ---- 资源池 ----

// GetPool 按 code 取资源池（不存在返回 nil, nil）
func (s *MemoryStore) GetPool(code string) (*ResourcePool, error) {
	s.lock()
	defer s.unlock()
	if p, ok := s.state.pools[code]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, nil
}

// ListPools 列出全部资源池（按 level 升序）
func (s *MemoryStore) ListPools() ([]ResourcePool, error) {
	s.lock()
	defer s.unlock()
	out := make([]ResourcePool, 0, len(s.state.pools))
	for _, p := range s.state.pools {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Level < out[j].Level })
	return out, nil
}

// ---- 套餐产品 ----

// CreatePlan 创建套餐产品（名称+版本唯一）
func (s *MemoryStore) CreatePlan(p *Plan) error {
	s.lock()
	defer s.unlock()
	for _, ex := range s.state.plans {
		if ex.Name == p.Name && ex.PlanVersion == p.PlanVersion {
			return fmt.Errorf("%w: 套餐 %q v%d 已存在", ErrDuplicate, p.Name, p.PlanVersion)
		}
	}
	s.state.nextPlanID++
	if p.ID == 0 {
		p.ID = s.state.nextPlanID
	} else if p.ID > s.state.nextPlanID {
		s.state.nextPlanID = p.ID
	}
	cp := *p
	s.state.plans[cp.ID] = &cp
	return nil
}

// GetPlan 按 id 取套餐产品
func (s *MemoryStore) GetPlan(id int64) (*Plan, error) {
	s.lock()
	defer s.unlock()
	if p, ok := s.state.plans[id]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, ErrPlanNotFound
}

// GetPlanByNameVersion 按名称+版本取套餐产品
func (s *MemoryStore) GetPlanByNameVersion(name string, v int) (*Plan, error) {
	s.lock()
	defer s.unlock()
	for _, p := range s.state.plans {
		if p.Name == name && p.PlanVersion == v {
			cp := *p
			return &cp, nil
		}
	}
	return nil, ErrPlanNotFound
}

// ListPlans 列出全部套餐产品（按 id 升序）
func (s *MemoryStore) ListPlans() ([]*Plan, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Plan, 0, len(s.state.plans))
	for _, p := range s.state.plans {
		cp := *p
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---- 购买实例 ----

// CreatePurchase 创建购买实例（幂等键唯一）
func (s *MemoryStore) CreatePurchase(p *Purchase) error {
	s.lock()
	defer s.unlock()
	if p.IdempotencyKey != "" {
		for _, ex := range s.state.purchases {
			if ex.IdempotencyKey == p.IdempotencyKey {
				return fmt.Errorf("%w: 幂等键 %q", ErrDuplicate, p.IdempotencyKey)
			}
		}
	}
	s.state.nextPurchase++
	if p.ID == 0 {
		p.ID = s.state.nextPurchase
	} else if p.ID > s.state.nextPurchase {
		s.state.nextPurchase = p.ID
	}
	s.state.purchases[p.ID] = copyPurchase(p)
	return nil
}

// GetPurchase 按 id 取购买实例
func (s *MemoryStore) GetPurchase(id int64) (*Purchase, error) {
	s.lock()
	defer s.unlock()
	if p, ok := s.state.purchases[id]; ok {
		return copyPurchase(p), nil
	}
	return nil, ErrPurchaseNotFound
}

// FindPurchaseByKey 按幂等键查购买实例（幂等重放返回同一实例）
func (s *MemoryStore) FindPurchaseByKey(key string) (*Purchase, error) {
	s.lock()
	defer s.unlock()
	if key == "" {
		return nil, nil
	}
	for _, p := range s.state.purchases {
		if p.IdempotencyKey == key {
			return copyPurchase(p), nil
		}
	}
	return nil, nil
}

// ListUserPurchases 列出用户全部购买实例（按 id 升序）
func (s *MemoryStore) ListUserPurchases(userID int64) ([]*Purchase, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Purchase, 0)
	for _, p := range s.state.purchases {
		if p.UserID == userID {
			out = append(out, copyPurchase(p))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ListActivePurchases 列出用户在指定资源池的候选实例（active、有剩余）
//
// 池匹配只做「相等」：套餐不跨级。SQL 侧同样用 `pool_code = ?` 精确过滤。
func (s *MemoryStore) ListActivePurchases(userID int64, poolCode string) ([]*Purchase, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Purchase, 0)
	for _, p := range s.state.purchases {
		if p.UserID != userID || p.PoolCode != poolCode || p.Status != PurchaseActive {
			continue
		}
		if p.Remaining() <= 0 {
			continue
		}
		out = append(out, copyPurchase(p))
	}
	sort.Slice(out, func(i, j int) bool {
		// 先到期先用（FIFO），NULL 到期排最后
		a, b := out[i].ExpiresAt, out[j].ExpiresAt
		if a == nil && b == nil {
			return out[i].ID < out[j].ID
		}
		if a == nil {
			return false
		}
		if b == nil {
			return true
		}
		if a.Equal(*b) {
			return out[i].ID < out[j].ID
		}
		return a.Before(*b)
	})
	return out, nil
}

// UpdatePurchase 覆盖更新购买实例
func (s *MemoryStore) UpdatePurchase(p *Purchase) error {
	s.lock()
	defer s.unlock()
	if _, ok := s.state.purchases[p.ID]; !ok {
		return ErrPurchaseNotFound
	}
	s.state.purchases[p.ID] = copyPurchase(p)
	return nil
}

// ListAllPurchases 列出全部购买实例（过期扫描用）
func (s *MemoryStore) ListAllPurchases() ([]*Purchase, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Purchase, 0, len(s.state.purchases))
	for _, p := range s.state.purchases {
		out = append(out, copyPurchase(p))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---- 预扣 ----

// CreateReservation 创建预扣单（request_id 唯一）
func (s *MemoryStore) CreateReservation(r *Reservation) error {
	s.lock()
	defer s.unlock()
	if _, ok := s.state.reservations[r.RequestID]; ok {
		return fmt.Errorf("%w: request_id %q", ErrDuplicate, r.RequestID)
	}
	s.state.nextReserve++
	if r.ID == 0 {
		r.ID = s.state.nextReserve
	} else if r.ID > s.state.nextReserve {
		s.state.nextReserve = r.ID
	}
	cp := *r
	s.state.reservations[cp.RequestID] = &cp
	s.state.resByPurchase[cp.PurchaseID] = append(s.state.resByPurchase[cp.PurchaseID], &cp)
	return nil
}

// GetReservation 按 request_id 取预扣单（不存在返回 nil, nil）
func (s *MemoryStore) GetReservation(requestID string) (*Reservation, error) {
	s.lock()
	defer s.unlock()
	if r, ok := s.state.reservations[requestID]; ok {
		cp := *r
		return &cp, nil
	}
	return nil, nil
}

// ListReservationsByPurchase 列出某购买实例的全部预扣单
func (s *MemoryStore) ListReservationsByPurchase(purchaseID int64) ([]*Reservation, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Reservation, 0, len(s.state.resByPurchase[purchaseID]))
	for _, r := range s.state.resByPurchase[purchaseID] {
		cp := *r
		out = append(out, &cp)
	}
	return out, nil
}

// UpdateReservation 覆盖更新预扣单（按 request_id 定位）
func (s *MemoryStore) UpdateReservation(r *Reservation) error {
	s.lock()
	defer s.unlock()
	if _, ok := s.state.reservations[r.RequestID]; !ok {
		return fmt.Errorf("%w: request_id %q", ErrPurchaseNotFound, r.RequestID)
	}
	cp := *r
	s.state.reservations[r.RequestID] = &cp
	for i, e := range s.state.resByPurchase[r.PurchaseID] {
		if e.RequestID == r.RequestID {
			s.state.resByPurchase[r.PurchaseID][i] = &cp
		}
	}
	return nil
}

// ---- 消费明细 ----

// CreateConsumption 追加逐笔消费明细（request_id 唯一）
func (s *MemoryStore) CreateConsumption(c *Consumption) error {
	s.lock()
	defer s.unlock()
	if s.state.consumptionID[c.RequestID] {
		return fmt.Errorf("%w: request_id %q 已结算", ErrDuplicate, c.RequestID)
	}
	s.state.nextConsume++
	if c.ID == 0 {
		c.ID = s.state.nextConsume
	} else if c.ID > s.state.nextConsume {
		s.state.nextConsume = c.ID
	}
	cp := *c
	s.state.consumptionID[cp.RequestID] = true
	s.state.consumptions[cp.PurchaseID] = append(s.state.consumptions[cp.PurchaseID], &cp)
	return nil
}

// ListConsumptions 列出某购买实例的逐笔明细（按 id 升序）
func (s *MemoryStore) ListConsumptions(purchaseID int64) ([]*Consumption, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Consumption, 0, len(s.state.consumptions[purchaseID]))
	for _, c := range s.state.consumptions[purchaseID] {
		cp := *c
		out = append(out, &cp)
	}
	return out, nil
}

// ---- 退款 ----

// CreateRefund 创建退款单
func (s *MemoryStore) CreateRefund(r *Refund) error {
	s.lock()
	defer s.unlock()
	s.state.nextRefund++
	if r.ID == 0 {
		r.ID = s.state.nextRefund
	} else if r.ID > s.state.nextRefund {
		s.state.nextRefund = r.ID
	}
	cp := *r
	s.state.refunds[cp.PurchaseID] = append(s.state.refunds[cp.PurchaseID], &cp)
	return nil
}

// ListRefunds 列出某购买实例的退款单
func (s *MemoryStore) ListRefunds(purchaseID int64) ([]*Refund, error) {
	s.lock()
	defer s.unlock()
	out := make([]*Refund, 0, len(s.state.refunds[purchaseID]))
	for _, r := range s.state.refunds[purchaseID] {
		cp := *r
		out = append(out, &cp)
	}
	return out, nil
}

// UpdateRefund 覆盖更新退款单（按 id 定位）
func (s *MemoryStore) UpdateRefund(r *Refund) error {
	s.lock()
	defer s.unlock()
	list := s.state.refunds[r.PurchaseID]
	for i, e := range list {
		if e.ID == r.ID {
			cp := *r
			list[i] = &cp
			return nil
		}
	}
	return fmt.Errorf("%w: 退款单 %d", ErrPurchaseNotFound, r.ID)
}

// FindRefund 按退款单 id 查（审批用）
func (s *MemoryStore) FindRefund(id int64) (*Refund, error) {
	s.lock()
	defer s.unlock()
	for _, list := range s.state.refunds {
		for _, r := range list {
			if r.ID == id {
				cp := *r
				return &cp, nil
			}
		}
	}
	return nil, nil
}

// copyPurchase 深拷贝购买实例（返回给调用方的副本不得回写存储内部状态）
func copyPurchase(p *Purchase) *Purchase {
	cp := *p
	if cp.ExpiresAt != nil {
		t := *cp.ExpiresAt
		cp.ExpiresAt = &t
	}
	return &cp
}
