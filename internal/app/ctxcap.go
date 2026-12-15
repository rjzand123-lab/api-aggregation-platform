// 上下文容量的自动学习：按「源 + 模型」记录实测能吃下多少字符。
//
// 取代原先「按换算系数估算 → 提前裁剪」的做法（2026-12-15 需求）：
// 不再猜，只用真实请求的结果——成功记下本次发了多少，超限记下本次发了多少。
// 两者一夹就是真实上限：下次遇到更大的请求，先按已学到的上限裁掉最旧历史。
package app

import (
	"log"
	"sync"
)

// ctxCapCache 进程内缓存：源+模型 → 已学到的容量
//
// 请求路径上每次都要读，走库太慢；这类数据变化很少（只在成功/超限时写），
// 因此进程内缓存即可，写入时同步更新本进程，其它进程靠 TTL 兜住。
var ctxCapCache sync.Map

// ctxCapKey 缓存键
func ctxCapKey(sourceID int, model string) string {
	return Itoa(sourceID) + "|" + model
}

// CtxCapRecord 一次实测结果
type CtxCapRecord struct {
	// MaxOKChars 已确认成功过的最大字符数（下限：至少能吃这么多）
	MaxOKChars int
	// MinFailChars 已确认超限的最小字符数（上限：这么多接不住）
	MinFailChars int
}

// CtxCapLookup 读取某源某模型已学到的容量（无记录返回零值）
//
// 只读缓存 + 只读库，不在请求路径上写；查不到就按零值处理，
// 调用方据此判断「还没学到东西」并原样放行。
func (a *App) CtxCapLookup(sourceID int, model string) CtxCapRecord {
	var out CtxCapRecord
	if sourceID <= 0 || model == "" {
		return out
	}
	if v, ok := ctxCapCache.Load(ctxCapKey(sourceID, model)); ok {
		if rec, ok := v.(CtxCapRecord); ok {
			return rec
		}
	}
	if a.DB == nil {
		return out
	}
	row, err := a.DB.QueryRow(
		`SELECT max_ok_chars, min_fail_chars FROM model_meta
		  WHERE source_id = ? AND model_id = ? LIMIT 1`, sourceID, model)
	if err != nil || row == nil {
		return out
	}
	out.MaxOKChars = intOf(row, "max_ok_chars")
	out.MinFailChars = intOf(row, "min_fail_chars")
	ctxCapCache.Store(ctxCapKey(sourceID, model), out)
	return out
}

// CtxCapRecordOK 记一次成功：该请求发了 chars 个字符，上游接住了
//
// 只上调不下调：成功只能证明「至少能吃这么多」，更大的历史成功值仍然成立。
func (a *App) CtxCapRecordOK(sourceID int, model string, chars int) {
	a.ctxCapRecord(sourceID, model, chars, 0)
}

// CtxCapRecordFail 记一次超限：该请求发了 chars 个字符，上游没接住
//
// 只下调不上调：超限只能证明「这么多接不住」，更小的失败值仍然成立。
func (a *App) CtxCapRecordFail(sourceID int, model string, chars int) {
	a.ctxCapRecord(sourceID, model, 0, chars)
}

// ctxCapRecord 写入实测结果（okChars 与 failChars 二选一）
//
// 单条 SQL 完成「只在更优时更新」的判定，不做先读后写（并发会互相覆盖）。
func (a *App) ctxCapRecord(sourceID int, model string, okChars, failChars int) {
	if sourceID <= 0 || model == "" || a.DB == nil {
		return
	}
	if okChars <= 0 && failChars <= 0 {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		  ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, model); err != nil {
		return
	}
	if okChars > 0 {
		if _, _, err := a.DB.Exec(
			`UPDATE model_meta SET max_ok_chars = ?
			  WHERE source_id = ? AND model_id = ?
			    AND (max_ok_chars IS NULL OR max_ok_chars < ?)`,
			okChars, sourceID, model, okChars); err != nil {
			log.Printf("上下文容量记录(成功)失败：源%d 模型%s：%v", sourceID, model, err)
		}
	}
	if failChars > 0 {
		if _, _, err := a.DB.Exec(
			`UPDATE model_meta SET min_fail_chars = ?
			  WHERE source_id = ? AND model_id = ?
			    AND (min_fail_chars IS NULL OR min_fail_chars > ?)`,
			failChars, sourceID, model, failChars); err != nil {
			log.Printf("上下文容量记录(超限)失败：源%d 模型%s：%v", sourceID, model, err)
		}
	}
	// 本进程立刻可见，其它进程靠 TTL；不调 ModelMetaInvalidate——
	// 那会清掉别名/窗口等整套缓存，这里只影响容量一列。
	ctxCapCache.Delete(ctxCapKey(sourceID, model))
}