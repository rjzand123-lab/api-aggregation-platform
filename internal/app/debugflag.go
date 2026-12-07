// 进程内调试开关（app 包侧，2026-12-07 审查 #9）。
//
// 与 httpsrv.SetDebug 同步写入：启动时（main）与后台切换调试时都调用
// app.SetDebug，让 app 包内的高频诊断日志（如会话粘性命中）也走同一个
// 开关，默认关闭。用 atomic.Bool 是因为它在热路径上被读，必须零锁。
package app

import "sync/atomic"

var debugOn atomic.Bool

// SetDebug 同步调试开关状态。
func SetDebug(on bool) { debugOn.Store(on) }

// DebugOn 当前是否开启调试。
func DebugOn() bool { return debugOn.Load() }
