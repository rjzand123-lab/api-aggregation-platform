// 账本域入口：金额基础库、存储接口与行值转换。
//
// 真实实现走 internal/mydb（项目零依赖 MySQL 客户端），测试走内存实现（memStore，不依赖真实 DB）；
// 两者共用同一份 SQL 与同一套行级语义（条件更新影响行数、唯一约束冲突、事务回滚、行锁）。
// 金额一律 int64 µ 元（1 元 = 1_000_000 µ），见 internal/app/money。
package billingv2

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"aiapigo/internal/mydb"
)

// ErrNotFound 记录不存在。
var ErrNotFound = errors.New("billingv2: 记录不存在")

// ErrConflict 状态冲突（如 hold 已释放后又被结算）或并发修改。
var ErrConflict = errors.New("billingv2: 状态冲突")

// ErrInvalid 入参非法（空请求号、负数金额等）。
var ErrInvalid = errors.New("billingv2: 参数非法")

// ErrDuplicateKey idempotency_key 唯一约束冲突（并发同 key 竞态）；
// 上层收到后回滚事务重放，重放时会走「已存在」分支按幂等成功处理。
var ErrDuplicateKey = errors.New("billingv2: 幂等键冲突")

// Hold 状态
const (
	HoldActive   = "active"
	HoldSettled  = "settled"
	HoldReleased = "released"
	HoldReversed = "reversed"
)

// DB 账本存储接口：mydb.Pool 直接满足；测试用 memStore 实现。
//
// Tx 的回调里任意 error 都会回滚并原样返回；nil 才提交。
type DB interface {
	Tx(fn func(tx Tx) error) error
	Query(sql string, args ...any) ([]map[string]any, error)
	Exec(sql string, args ...any) (int64, int64, error)
}

// Tx 事务内句柄：*mydb.Tx 直接满足。
type Tx interface {
	Query(sql string, args ...any) ([]map[string]any, error)
	QueryRow(sql string, args ...any) (map[string]any, error)
	Exec(sql string, args ...any) (int64, int64, error)
}

// Store 账本存储：包装真实 DB 或内存实现，另带时钟（测试可注入）。
type Store struct {
	db  DB
	now func() time.Time
}

// NewStore 用 mydb 池构造账本存储（真实 DB）。
func NewStore(db *mydb.Pool) *Store {
	if db == nil {
		return nil
	}
	return &Store{db: mydbDB{db}, now: time.Now}
}

// mydbDB 把 *mydb.Pool 适配成 DB：mydb.Tx 回调签名是 func(*mydb.Tx) error，
// 且 *mydb.Tx 方法集（Query/QueryRow/Exec）与 billingv2.Tx 一致，直接转交。
type mydbDB struct{ p *mydb.Pool }

func (m mydbDB) Tx(fn func(tx Tx) error) error {
	return m.p.Tx(func(tx *mydb.Tx) error { return fn(tx) })
}

func (m mydbDB) Query(sql string, args ...any) ([]map[string]any, error) {
	return m.p.Query(sql, args...)
}

func (m mydbDB) Exec(sql string, args ...any) (int64, int64, error) {
	return m.p.Exec(sql, args...)
}

// codeOf 取数据库错误的 MySQL 错误码（非 mydb 错误返回 0）。
func codeOf(err error) int {
	if err == nil {
		return 0
	}
	var e *mydb.Err
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

// NewStoreWith 用任意 DB 实现构造（内存实现测试用）。
func NewStoreWith(db DB) *Store {
	return &Store{db: db, now: time.Now}
}

// SetClock 替换时钟（测试模拟过期用）；nil 恢复 time.Now。
func (s *Store) SetClock(fn func() time.Time) {
	if fn == nil {
		s.now = nil
		return
	}
	s.now = fn
}

func (s *Store) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// nowUnix 账本时间列用 Unix 秒
func (s *Store) nowUnix() int64 { return s.clock().Unix() }

// ---- 行值转换（mydb 文本协议把整数还原为 int64，字符串列为 string） ----

func valStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return anyStr(v)
}

func anyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	}
	return ""
}

func valInt(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		return parseI64(x)
	case []byte:
		return parseI64(string(x))
	}
	return 0
}

func parseI64(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	return 0
}

// fuzzyNoRows 兼容 mydb.ErrNoRows 与其他实现的 no-rows 错误。
func fuzzyNoRows(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mydb.ErrNoRows) {
		return true
	}
	return strings.Contains(err.Error(), "no rows")
}

// MariaDB 快照隔离下并发更新返回 ER_CHECKREAD，需要新事务重新读取幂等结果。
func snapshotConflict(err error) bool {
	var dbErr *mydb.Err
	return errors.As(err, &dbErr) && dbErr.Code == 1020
}
