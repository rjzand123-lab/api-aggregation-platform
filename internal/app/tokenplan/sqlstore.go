// 套餐域 Store 的 MySQL 实现（token_plan* 6 张表 + resource_pools，DDL 见 internal/app/migrate_tokenplan.go）。
// 生产侧由 app 包在装配处创建，测试仍走 MemoryStore。WithLock 开一个 mydb 事务并把当前事务放进实例字段；事务内调用的
// 所有 Store 方法直接走该 tx（不再另开连接/事务），读写在同一事务里、与其他 WithLock 用 SELECT ... FOR UPDATE 串行化；
// WithLock 之外的读方法走连接池只读查询。Service 把所有写操作包在 WithLock 内（见 consume.go），调用方只需保证一处
// Service 一个 SQLStore。
package tokenplan

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"aiapigo/internal/mydb"
)

// SQLStore 套餐域存储的 MySQL 实现
type SQLStore struct {
	db  *mydb.Pool
	tx  *mydb.Tx // WithLock 进行中的事务（仅该临界区内非 nil）
	now func() time.Time
}

// NewSQLStore 用连接池构造 MySQL 存储
func NewSQLStore(db *mydb.Pool) *SQLStore {
	return &SQLStore{db: db, now: time.Now}
}

// querier 事务内优先用 tx，否则用连接池
type querier interface {
	Query(sql string, args ...any) ([]map[string]any, error)
	QueryRow(sql string, args ...any) (map[string]any, error)
	Exec(sql string, args ...any) (int64, int64, error)
}

func (s *SQLStore) q() querier {
	if s.tx != nil {
		return s.tx
	}
	return s.db
}

// WithLock 事务化执行：fn 内的读写同事务，fn 返回错误则回滚。
//
// 嵌套调用（同一 goroutine 内再次 WithLock，如 Service.Settle 调用内部 helper）
// 直接复用外层事务执行，不再开新事务——与 MemoryStore 可重入锁同语义。
func (s *SQLStore) WithLock(fn func() error) error {
	if s.db == nil {
		return fmt.Errorf("tokenplan: 数据库未初始化")
	}
	if s.tx != nil {
		return fn()
	}
	return s.db.Tx(func(tx *mydb.Tx) error {
		s.tx = tx
		defer func() { s.tx = nil }()
		return fn()
	})
}

// ---- 行值转换（与 app 包 mydb 文本协议一致：整数 int64，字符串 string） ----

func tpStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	}
	return ""
}

func tpInt(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	}
	return 0
}

func tpTime(m map[string]any, key string) time.Time {
	v, ok := m[key]
	if !ok || v == nil {
		return time.Time{}
	}
	switch x := v.(type) {
	case time.Time:
		return x
	case string:
		for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02"} {
			if t, err := time.ParseInLocation(layout, x, time.Local); err == nil {
				return t
			}
		}
	case []byte:
		return tpTime(map[string]any{key: string(x)}, key)
	}
	return time.Time{}
}

func tpTimePtr(m map[string]any, key string) *time.Time {
	v, ok := m[key]
	if !ok || v == nil || tpStr(m, key) == "" {
		return nil
	}
	t := tpTime(m, key)
	if t.IsZero() {
		return nil
	}
	return &t
}

// fmtTimePtr 时间 → SQL 参数（nil → NULL）
func fmtTimePtr(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.Format("2006-01-02 15:04:05")
}

func isNoRows(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mydb.ErrNoRows) {
		return true
	}
	return strings.Contains(err.Error(), "no rows")
}

func isDupErr(err error) bool {
	if err == nil {
		return false
	}
	var e *mydb.Err
	if errors.As(err, &e) && e.Code == 1062 {
		return true
	}
	return strings.Contains(err.Error(), "Duplicate entry") || strings.Contains(err.Error(), "1062")
}

// ---- 资源池 ----

func poolFromRow(m map[string]any) *ResourcePool {
	return &ResourcePool{
		ID:     tpInt(m, "id"),
		Code:   tpStr(m, "code"),
		Name:   tpStr(m, "name"),
		Level:  int(tpInt(m, "level")),
		Status: int(tpInt(m, "status")),
	}
}

// GetPool 按 code 取资源池（不存在返回 nil, nil，与 MemoryStore 一致）
func (s *SQLStore) GetPool(code string) (*ResourcePool, error) {
	rows, err := s.q().Query("SELECT id, code, name, level, status FROM resource_pools WHERE code = ? LIMIT 1", code)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return poolFromRow(rows[0]), nil
}

// ListPools 列出全部资源池（按 level 升序）
func (s *SQLStore) ListPools() ([]ResourcePool, error) {
	rows, err := s.q().Query("SELECT id, code, name, level, status FROM resource_pools ORDER BY level ASC")
	if err != nil {
		return nil, err
	}
	out := make([]ResourcePool, 0, len(rows))
	for _, r := range rows {
		out = append(out, *poolFromRow(r))
	}
	return out, nil
}

// ---- 套餐产品 ----

const planCols = "id, name, pool_id, pool_code, price_version_id, plan_version, quota_tokens, " +
	"token_unit_divisor, valid_days, purchase_tier_min, status, created_at"

func planFromRow(m map[string]any) *Plan {
	return &Plan{
		ID:              tpInt(m, "id"),
		Name:            tpStr(m, "name"),
		PoolID:          tpInt(m, "pool_id"),
		PoolCode:        tpStr(m, "pool_code"),
		PriceVersionID:  tpInt(m, "price_version_id"),
		PlanVersion:     int(tpInt(m, "plan_version")),
		QuotaTokens:     tpInt(m, "quota_tokens"),
		TokenDivisor:    tpInt(m, "token_unit_divisor"),
		ValidDays:       int(tpInt(m, "valid_days")),
		PurchaseTierMin: int(tpInt(m, "purchase_tier_min")),
		Status:          int(tpInt(m, "status")),
		CreatedAt:       tpTime(m, "created_at"),
	}
}

// CreatePlan 创建套餐产品（name+plan_version 唯一；池 code 同时落库便于匹配）
func (s *SQLStore) CreatePlan(p *Plan) error {
	poolID := p.PoolID
	if poolID == 0 && p.PoolCode != "" {
		if pool, err := s.GetPool(p.PoolCode); err == nil && pool != nil {
			poolID = pool.ID
		}
	}
	now := s.now().Format("2006-01-02 15:04:05")
	if p.CreatedAt.IsZero() {
		p.CreatedAt = s.now()
	}
	_, _, err := s.q().Exec(
		"INSERT INTO token_plans (name, pool_id, pool_code, price_version_id, plan_version, quota_tokens, "+
			"token_unit_divisor, valid_days, purchase_tier_min, status, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
		p.Name, poolID, p.PoolCode, p.PriceVersionID, p.PlanVersion, p.QuotaTokens,
		p.TokenDivisor, p.ValidDays, p.PurchaseTierMin, p.Status, now)
	if err != nil {
		if isDupErr(err) {
			return fmt.Errorf("%w: 套餐 %q v%d 已存在", ErrDuplicate, p.Name, p.PlanVersion)
		}
		return err
	}
	row, err := s.q().QueryRow(
		"SELECT "+planCols+" FROM token_plans WHERE name = ? AND plan_version = ? LIMIT 1", p.Name, p.PlanVersion)
	if err != nil {
		return err
	}
	p.ID = tpInt(row, "id")
	p.PoolID = poolID
	return nil
}

// GetPlan 按 id 取套餐产品
func (s *SQLStore) GetPlan(id int64) (*Plan, error) {
	rows, err := s.q().Query("SELECT "+planCols+" FROM token_plans WHERE id = ? LIMIT 1", id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrPlanNotFound
	}
	return planFromRow(rows[0]), nil
}

// GetPlanByNameVersion 按名称+版本取套餐产品
func (s *SQLStore) GetPlanByNameVersion(name string, v int) (*Plan, error) {
	rows, err := s.q().Query("SELECT "+planCols+" FROM token_plans WHERE name = ? AND plan_version = ? LIMIT 1", name, v)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrPlanNotFound
	}
	return planFromRow(rows[0]), nil
}

// ListPlans 列出全部套餐产品（id 升序）
func (s *SQLStore) ListPlans() ([]*Plan, error) {
	rows, err := s.q().Query("SELECT " + planCols + " FROM token_plans ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	out := make([]*Plan, 0, len(rows))
	for _, r := range rows {
		out = append(out, planFromRow(r))
	}
	return out, nil
}

// ---- 购买实例 ----

const purchaseCols = "id, user_id, plan_id, plan_version, pool_code, quota_tokens_total, quota_tokens_used, " +
	"quota_tokens_reserved, status, purchased_at, expires_at, price_paid_u, idempotency_key"

func purchaseFromRow(m map[string]any) *Purchase {
	return &Purchase{
		ID:                  tpInt(m, "id"),
		UserID:              tpInt(m, "user_id"),
		PlanID:              tpInt(m, "plan_id"),
		PlanVersion:         int(tpInt(m, "plan_version")),
		PoolCode:            tpStr(m, "pool_code"),
		QuotaTokensTotal:    tpInt(m, "quota_tokens_total"),
		QuotaTokensUsed:     tpInt(m, "quota_tokens_used"),
		QuotaTokensReserved: tpInt(m, "quota_tokens_reserved"),
		Status:              tpStr(m, "status"),
		PurchasedAt:         tpTime(m, "purchased_at"),
		ExpiresAt:           tpTimePtr(m, "expires_at"),
		PricePaidU:          tpInt(m, "price_paid_u"),
		IdempotencyKey:      tpStr(m, "idempotency_key"),
	}
}

// CreatePurchase 创建购买实例（idempotency_key 唯一）
func (s *SQLStore) CreatePurchase(p *Purchase) error {
	purchased := p.PurchasedAt
	if purchased.IsZero() {
		purchased = s.now()
	}
	_, _, err := s.q().Exec(
		"INSERT INTO token_plan_purchases (user_id, plan_id, plan_version, pool_code, quota_tokens_total, "+
			"quota_tokens_used, quota_tokens_reserved, status, purchased_at, expires_at, price_paid_u, idempotency_key) "+
			"VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
		p.UserID, p.PlanID, p.PlanVersion, p.PoolCode, p.QuotaTokensTotal,
		p.QuotaTokensUsed, p.QuotaTokensReserved, p.Status,
		purchased.Format("2006-01-02 15:04:05"), fmtTimePtr(p.ExpiresAt), p.PricePaidU, p.IdempotencyKey)
	if err != nil {
		if isDupErr(err) || strings.Contains(err.Error(), "uk_idempotency_key") {
			return fmt.Errorf("%w: 幂等键 %q", ErrDuplicate, p.IdempotencyKey)
		}
		return err
	}
	if p.ID == 0 {
		row, err := s.q().QueryRow(
			"SELECT id FROM token_plan_purchases WHERE idempotency_key = ? LIMIT 1", p.IdempotencyKey)
		if err != nil {
			return err
		}
		p.ID = tpInt(row, "id")
	}
	p.PurchasedAt = purchased
	return nil
}

// GetPurchase 按 id 取购买实例
func (s *SQLStore) GetPurchase(id int64) (*Purchase, error) {
	rows, err := s.q().Query("SELECT "+purchaseCols+" FROM token_plan_purchases WHERE id = ? LIMIT 1", id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrPurchaseNotFound
	}
	return purchaseFromRow(rows[0]), nil
}

// FindPurchaseByKey 按幂等键查购买实例（不存在返回 nil, nil）
func (s *SQLStore) FindPurchaseByKey(key string) (*Purchase, error) {
	if key == "" {
		return nil, nil
	}
	rows, err := s.q().Query("SELECT "+purchaseCols+" FROM token_plan_purchases WHERE idempotency_key = ? LIMIT 1", key)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return purchaseFromRow(rows[0]), nil
}

// ListUserPurchases 列出用户全部购买实例（id 升序）
func (s *SQLStore) ListUserPurchases(userID int64) ([]*Purchase, error) {
	rows, err := s.q().Query("SELECT "+purchaseCols+" FROM token_plan_purchases WHERE user_id = ? ORDER BY id ASC", userID)
	if err != nil {
		return nil, err
	}
	out := make([]*Purchase, 0, len(rows))
	for _, r := range rows {
		out = append(out, purchaseFromRow(r))
	}
	return out, nil
}

// ListActivePurchases 列出用户在指定资源池的可用候选（active、未用尽、池精确匹配）
//
// 排序与 MemoryStore 一致：先到期先用（FIFO），无到期排最后。
func (s *SQLStore) ListActivePurchases(userID int64, poolCode string) ([]*Purchase, error) {
	rows, err := s.q().Query(
		"SELECT "+purchaseCols+" FROM token_plan_purchases "+
			"WHERE user_id = ? AND pool_code = ? AND status = ? AND quota_tokens_total - quota_tokens_used - quota_tokens_reserved > 0 "+
			"ORDER BY (expires_at IS NULL) ASC, expires_at ASC, id ASC", userID, poolCode, PurchaseActive)
	if err != nil {
		return nil, err
	}
	out := make([]*Purchase, 0, len(rows))
	for _, r := range rows {
		out = append(out, purchaseFromRow(r))
	}
	return out, nil
}

// UpdatePurchase 覆盖更新购买实例（按 id，含过期/退款状态与额度）
func (s *SQLStore) UpdatePurchase(p *Purchase) error {
	affected, _, err := s.q().Exec(
		"UPDATE token_plan_purchases SET plan_version = ?, pool_code = ?, quota_tokens_total = ?, quota_tokens_used = ?, "+
			"quota_tokens_reserved = ?, status = ?, expires_at = ?, purchased_at = ? WHERE id = ?",
		p.PlanVersion, p.PoolCode, p.QuotaTokensTotal, p.QuotaTokensUsed,
		p.QuotaTokensReserved, p.Status, fmtTimePtr(p.ExpiresAt),
		p.PurchasedAt.Format("2006-01-02 15:04:05"), p.ID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrPurchaseNotFound
	}
	return nil
}

// ListAllPurchases 列出全部购买实例（过期扫描用，id 升序）
func (s *SQLStore) ListAllPurchases() ([]*Purchase, error) {
	rows, err := s.q().Query("SELECT " + purchaseCols + " FROM token_plan_purchases ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	out := make([]*Purchase, 0, len(rows))
	for _, r := range rows {
		out = append(out, purchaseFromRow(r))
	}
	return out, nil
}

// ---- 预扣单 ----

const reservationCols = "id, request_id, purchase_id, reserved_tokens, status, expires_at"

func reservationFromRow(m map[string]any) *Reservation {
	return &Reservation{
		ID:             tpInt(m, "id"),
		RequestID:      tpStr(m, "request_id"),
		PurchaseID:     tpInt(m, "purchase_id"),
		ReservedTokens: tpInt(m, "reserved_tokens"),
		Status:         tpStr(m, "status"),
		ExpiresAt:      tpStr(m, "expires_at"),
	}
}

// CreateReservation 创建预扣单（request_id 唯一）
func (s *SQLStore) CreateReservation(r *Reservation) error {
	_, _, err := s.q().Exec(
		"INSERT INTO token_plan_reservations (request_id, purchase_id, reserved_tokens, status, expires_at) VALUES (?,?,?,?,?)",
		r.RequestID, r.PurchaseID, r.ReservedTokens, r.Status, r.ExpiresAt)
	if err != nil {
		if isDupErr(err) {
			return fmt.Errorf("%w: request_id %q", ErrDuplicate, r.RequestID)
		}
		return err
	}
	if r.ID == 0 {
		if row, err := s.q().QueryRow("SELECT id FROM token_plan_reservations WHERE request_id = ? LIMIT 1", r.RequestID); err == nil {
			r.ID = tpInt(row, "id")
		}
	}
	return nil
}

// GetReservation 按 request_id 取预扣单（不存在返回 nil, nil）
func (s *SQLStore) GetReservation(requestID string) (*Reservation, error) {
	rows, err := s.q().Query("SELECT "+reservationCols+" FROM token_plan_reservations WHERE request_id = ? LIMIT 1", requestID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return reservationFromRow(rows[0]), nil
}

// ListReservationsByPurchase 列出某购买实例的预扣单（id 升序）
func (s *SQLStore) ListReservationsByPurchase(purchaseID int64) ([]*Reservation, error) {
	rows, err := s.q().Query(
		"SELECT "+reservationCols+" FROM token_plan_reservations WHERE purchase_id = ? ORDER BY id ASC", purchaseID)
	if err != nil {
		return nil, err
	}
	out := make([]*Reservation, 0, len(rows))
	for _, r := range rows {
		out = append(out, reservationFromRow(r))
	}
	return out, nil
}

// UpdateReservation 更新预扣单（按 request_id）
func (s *SQLStore) UpdateReservation(r *Reservation) error {
	affected, _, err := s.q().Exec(
		"UPDATE token_plan_reservations SET purchase_id = ?, reserved_tokens = ?, status = ?, expires_at = ? WHERE request_id = ?",
		r.PurchaseID, r.ReservedTokens, r.Status, r.ExpiresAt, r.RequestID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: request_id %q", ErrPurchaseNotFound, r.RequestID)
	}
	return nil
}

// ---- 消费明细 ----

const consumptionCols = "id, purchase_id, request_id, request_log_id, model, source_id, pool_id, " +
	"hit_tokens, miss_tokens, out_tokens, billed_tokens, price_snapshot_id, created_at"

func consumptionFromRow(m map[string]any) *Consumption {
	return &Consumption{
		ID:              tpInt(m, "id"),
		PurchaseID:      tpInt(m, "purchase_id"),
		RequestID:       tpStr(m, "request_id"),
		RequestLogID:    tpInt(m, "request_log_id"),
		Model:           tpStr(m, "model"),
		SourceID:        tpInt(m, "source_id"),
		PoolID:          tpInt(m, "pool_id"),
		HitTokens:       tpInt(m, "hit_tokens"),
		MissTokens:      tpInt(m, "miss_tokens"),
		OutTokens:       tpInt(m, "out_tokens"),
		BilledTokens:    tpInt(m, "billed_tokens"),
		PriceSnapshotID: tpInt(m, "price_snapshot_id"),
		CreatedAt:       tpStr(m, "created_at"),
	}
}

// CreateConsumption 追加逐笔消费明细（request_id 唯一）
func (s *SQLStore) CreateConsumption(c *Consumption) error {
	created := c.CreatedAt
	if created == "" {
		created = s.now().Format("2006-01-02 15:04:05")
	}
	_, _, err := s.q().Exec(
		"INSERT INTO token_plan_consumptions (purchase_id, request_id, request_log_id, model, source_id, pool_id, "+
			"hit_tokens, miss_tokens, out_tokens, billed_tokens, price_snapshot_id, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
		c.PurchaseID, c.RequestID, c.RequestLogID, c.Model, c.SourceID, c.PoolID,
		c.HitTokens, c.MissTokens, c.OutTokens, c.BilledTokens, c.PriceSnapshotID, created)
	if err != nil {
		if isDupErr(err) {
			return fmt.Errorf("%w: request_id %q 已结算", ErrDuplicate, c.RequestID)
		}
		return err
	}
	c.CreatedAt = created
	if c.ID == 0 {
		if row, err := s.q().QueryRow("SELECT id FROM token_plan_consumptions WHERE request_id = ? LIMIT 1", c.RequestID); err == nil {
			c.ID = tpInt(row, "id")
		}
	}
	return nil
}

// ListConsumptions 列出某购买实例的逐笔明细（id 升序）
func (s *SQLStore) ListConsumptions(purchaseID int64) ([]*Consumption, error) {
	rows, err := s.q().Query(
		"SELECT "+consumptionCols+" FROM token_plan_consumptions WHERE purchase_id = ? ORDER BY id ASC", purchaseID)
	if err != nil {
		return nil, err
	}
	out := make([]*Consumption, 0, len(rows))
	for _, r := range rows {
		out = append(out, consumptionFromRow(r))
	}
	return out, nil
}

// ---- 退款单 ----

const refundCols = "id, purchase_id, amount_u, reason, operator, status, created_at"

func refundFromRow(m map[string]any) *Refund {
	return &Refund{
		ID:         tpInt(m, "id"),
		PurchaseID: tpInt(m, "purchase_id"),
		AmountU:    tpInt(m, "amount_u"),
		Reason:     tpStr(m, "reason"),
		Operator:   tpStr(m, "operator"),
		Status:     tpStr(m, "status"),
		CreatedAt:  tpStr(m, "created_at"),
	}
}

// CreateRefund 创建退款单
func (s *SQLStore) CreateRefund(r *Refund) error {
	created := r.CreatedAt
	if created == "" {
		created = s.now().Format("2006-01-02 15:04:05")
	}
	_, _, err := s.q().Exec(
		"INSERT INTO token_plan_refunds (purchase_id, amount_u, reason, operator, status, created_at) VALUES (?,?,?,?,?,?)",
		r.PurchaseID, r.AmountU, r.Reason, r.Operator, r.Status, created)
	if err != nil {
		return err
	}
	r.CreatedAt = created
	if r.ID == 0 {
		row, err := s.q().QueryRow(
			"SELECT id FROM token_plan_refunds WHERE purchase_id = ? ORDER BY id DESC LIMIT 1", r.PurchaseID)
		if err != nil {
			return err
		}
		r.ID = tpInt(row, "id")
	}
	return nil
}

// ListRefunds 列出某购买实例的退款单（id 升序）
func (s *SQLStore) ListRefunds(purchaseID int64) ([]*Refund, error) {
	rows, err := s.q().Query("SELECT "+refundCols+" FROM token_plan_refunds WHERE purchase_id = ? ORDER BY id ASC", purchaseID)
	if err != nil {
		return nil, err
	}
	out := make([]*Refund, 0, len(rows))
	for _, r := range rows {
		out = append(out, refundFromRow(r))
	}
	return out, nil
}

// UpdateRefund 更新退款单（按 id）
func (s *SQLStore) UpdateRefund(r *Refund) error {
	affected, _, err := s.q().Exec(
		"UPDATE token_plan_refunds SET amount_u = ?, reason = ?, operator = ?, status = ? WHERE id = ?",
		r.AmountU, r.Reason, r.Operator, r.Status, r.ID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: 退款单 %d", ErrPurchaseNotFound, r.ID)
	}
	return nil
}

// FindRefund 按 id 查退款单
func (s *SQLStore) FindRefund(id int64) (*Refund, error) {
	rows, err := s.q().Query("SELECT "+refundCols+" FROM token_plan_refunds WHERE id = ? LIMIT 1", id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrPurchaseNotFound
	}
	return refundFromRow(rows[0]), nil
}
