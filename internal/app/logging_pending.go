// 请求日志「先占位、后回填」：入口落一行 status=2，结束 UPDATE 同一行。
//
// 三步共用同一个 request_logs.id：BeginPendingLog → MarkLogSent → LogRequest。
// 一行贯穿而非两次 INSERT，日志页才不会出现重复行与永远卡住的孤儿行。
// 决策记录（旧行为、性能核算）见提交说明与知识卡「请求日志先占位后回填」。
package app

import (
	"context"
	"log"
	"strings"
	"time"
)

// logPendingWriteErr 占位行写入失败的统一留痕（不阻断请求）
func logPendingWriteErr(stage string, err error) {
	log.Printf("[log] 请求日志%s写入失败（不影响本次响应）：%v", stage, err)
}

// LogStatus 请求日志状态（request_logs.status）
const (
	// LogStatusFail 失败（既有取值，不可改：历史数据与统计都按它分界）
	LogStatusFail = 0
	// LogStatusOK 成功（既有取值）
	LogStatusOK = 1
	// LogStatusPending 进行中（本次新增）：还没有上游结果，任何统计都必须排除
	LogStatusPending = 2
)

// BeginPendingLog 请求入口写一行「进行中」占位日志，返回该行 id（0 = 写入失败）

// 写入失败不阻断请求：日志是观测手段，不能因为它写不进去就让用户请求失败。
// 返回 0 时后续的 MarkLogSent / 回填都是空操作（按 id=0 UPDATE 影响 0 行）。
func (a *App) BeginPendingLog(p LogParams, recvAt time.Time) int64 {
	if a == nil || a.DB == nil {
		return 0
	}
	if recvAt.IsZero() {
		recvAt = a.Now()
	}
	var clientID any
	if p.Client != nil {
		clientID = p.Client.KeyID
	}
	var sourceID any
	if p.Source != nil {
		sourceID = intOf(p.Source, "id")
	}
	if !a.pendingLogColumnReady() {
		return 0
	}
	cols := "client_key_id, source_id, model, stream, status, requested_at, recv_at, pending_at"
	args := []any{clientID, sourceID, truncateUTF8(p.Model, 100), BoolInt(p.Stream), LogStatusPending,
		recvAt.In(a.locOrUTC()).Format("2006-01-02 15:04:05"),
		dbTimeOrNil(recvAt, a.locOrUTC()),
		dbTimeOrNil(recvAt, a.locOrUTC())}
	// request_id 列由迁移补齐，未建列时省略该列（列存在才写入）
	if rid, ok := a.requestIDColumnArg(p.RequestID); ok {
		cols += ", request_id"
		args = append(args, rid)
	}
	// 阶段 8：入站协议与开始时并发数（列存在才写入，缺列时退回默认值）
	if p.Protocol != "" && a.requestLogColumnReady("protocol") {
		cols += ", protocol"
		args = append(args, truncateUTF8(p.Protocol, 16))
	}
	if p.ConcurrencyAtStart > 0 && a.requestLogColumnReady("concurrency_at_start") {
		cols += ", concurrency_at_start"
		args = append(args, p.ConcurrencyAtStart)
	}
	_, id, err := a.DB.Exec("INSERT INTO request_logs ("+cols+") VALUES (?,?,?,?,?,?,?,?"+strings.Repeat(",?", len(args)-8)+")", args...)
	if err != nil {
		// 占位行写不进去不能让请求失败，但必须留痕：静默失败会让「日志页看不到进行中」
		// 变成「以为是前端没实现」，排查方向完全跑偏。
		logPendingWriteErr("占位", err)
		return 0
	}
	return id
}

// pendingLogKey 把占位行 id 沿 ctx 传到转发层（发上游那一刻要补 sent_at）
type pendingLogKey struct{}

// WithPendingLogID 把占位行 id 放进 ctx，供转发层在真正发出上游时补 sent_at
func WithPendingLogID(ctx context.Context, id int64) context.Context {
	if id <= 0 {
		return ctx
	}
	return context.WithValue(ctx, pendingLogKey{}, id)
}

// PendingLogIDFrom 从 ctx 取占位行 id；没有则返回 0（老调用点/后台测试日志）
func PendingLogIDFrom(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	if v, ok := ctx.Value(pendingLogKey{}).(int64); ok {
		return v
	}
	return 0
}

// pendingLogColumnReady 检查 pending_at 列是否已存在（迁移跑过没）。
//
// 迁移幂等但不保证先于第一批请求完成；缺列时写带 pending_at 的 INSERT 会整条
// 失败（Unknown column），表现为「刚重启那几秒没有进行中记录」。结果进程内缓存
// 一次，避免每个请求都查 information_schema 拖慢热路径。
func (a *App) pendingLogColumnReady() bool {
	if a == nil {
		return false
	}
	// 进程内记一次即可：列只增不删，一旦就绪本进程不会再变回缺失
	if a.pendingLogColOK {
		return true
	}
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'request_logs' AND COLUMN_NAME = 'pending_at'")
	if err != nil || intOf(row, "c") <= 0 {
		return false
	}
	a.pendingLogColOK = true
	return true
}

// AbandonPendingLog 请求在上游之前就被拒时收尾占位行。
//
// 这条路径不走 LogRequest（没有上游用量可记），不标记就会永远停在「进行中」。
// 只改 status=2 的行，不覆盖已正常回填的结果。
func (a *App) AbandonPendingLog(id int64, msg string) {
	if a == nil || a.DB == nil || id <= 0 {
		return
	}
	a.DB.Exec("UPDATE request_logs SET status = ?, error_message = ? WHERE id = ? AND status = ?",
		LogStatusFail, truncateUTF8(msg, 500), id, LogStatusPending)
}

// MarkLogSent 补记「真正发出上游」的时刻（含切源重试的最终一次）

// 幂等：同一行被多次调用只是用更晚的时刻覆盖，不影响正确性。
// id<=0（占位行没写成）时直接返回，调用方不必判空。
func (a *App) MarkLogSent(id int64, sentAt time.Time) {
	if a == nil || a.DB == nil || id <= 0 || sentAt.IsZero() {
		return
	}
	a.DB.Exec(`UPDATE request_logs SET sent_at = ? WHERE id = ?`,
		dbTimeOrNil(sentAt, a.locOrUTC()), id)
}
