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

// debugSink 跨包调试日志出口（httpsrv 启动时注册，把 app 层失败写进 debug.log）
var debugSink atomic.Value // func(level, screen, action, msg, raw string)

// SetDebugSink 注册调试日志出口（传 nil 关闭）
func SetDebugSink(fn func(level, screen, action, msg, raw string)) {
	if fn == nil {
		fn = func(string, string, string, string, string) {}
	}
	debugSink.Store(fn)
}

// DebugEmit 记一条 app 层调试日志：普通模式只记摘要，调试开启时附完整原文
func DebugEmit(level, screen, action, msg, raw string) {
	fn, ok := debugSink.Load().(func(string, string, string, string, string))
	if !ok || fn == nil {
		return
	}
	if !DebugOn() {
		raw = ""
	}
	fn(level, screen, action, msg, raw)
}
