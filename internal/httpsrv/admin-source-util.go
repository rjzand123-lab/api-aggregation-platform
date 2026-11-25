// 源路由通用小工具：可空字段归一、三态开关解析与夹取、默认值。
//
// 从 adminsources.go 拆出（原文件 701 行，超 200 行硬上限）。
package httpsrv

import "aiapigo/internal/app"

func nullableStrValue(m map[string]any, k string) any {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	return strOf(m, k)
}

func nullableIntAny(v any) any {
	if v == nil {
		return nil
	}
	n := intOfAny(map[string]any{"v": v}, "v")
	if n <= 0 {
		return nil
	}
	return n
}

func defaultInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// clampTriState 把三态值夹到 -1/0/1（跟随全局/关/开）
//
// 前端下拉只给这三个值，但接口是公开的：非法值直接落库会让开关语义
// 变成「既不是开也不是关」，之后按 -1 处理反而又跟随了全局——
// 结果比报错更难排查。这里统一收敛。
func clampTriState(v int) int {
	switch v {
	case -1, 0, 1:
		return v
	}
	return -1
}

// triState 解析三态开关（-1 跟随全局 / 0 关 / 1 开）。
//
// 字段缺省（普通源表单没有该控件、旧客户端不传）时回 -1 而不是 0：
// 0 的语义是「强制关闭」，若拿缺省当 0，保存一次普通源就会把它从
// 「跟随全局」悄悄改成「强制关」，与全局开关永远对不上。
// 非 -1/0/1 的脏值同样回落到 -1（跟随全局），不猜测调用方意图。
func triState(body map[string]any, key string) int {
	if body == nil {
		return app.FeatureFollowGlobal
	}
	v, ok := body[key]
	if !ok || v == nil {
		return app.FeatureFollowGlobal
	}
	switch intOfAny(map[string]any{"v": v}, "v") {
	case app.FeatureOff:
		return app.FeatureOff
	case app.FeatureOn:
		return app.FeatureOn
	default:
		return app.FeatureFollowGlobal
	}
}
