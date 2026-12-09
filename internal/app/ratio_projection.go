// 「实测 vs 配置」的对照投影（2026-12-09）。
//
// 从 ratio_calib.go 按职责拆出（那边已到 241 行，超 240 死线）：
//   - ratio_calib.go     写：从历史日志算出比值并写回配置
//   - 本文件             读：把实测比值投影给后台，用于展示偏差
//
// 两者分开的理由不只是行数：写有副作用、要能被单测钉边界；读是纯投影、
// 只服务一个页面。混在一起时，想给列表加一个字段就得先读懂整个校准算法。
package app

import "time"

// measuredRatioCacheTTL 实测比值的进程内缓存时长
//
// 源列表每打开一次要为每个源算一遍实测值，逐源查库就是 N+1。这里一次
// GROUP BY 拿全表、缓存 5 分钟——这个值按天级变化，5 分钟足够新鲜。
const measuredRatioCacheTTL = 5 * 60 * 1000 // 毫秒，配合 l1.set 使用

// MeasuredRatioMap 全部源的「实测字符/token」（source_id → 比值）
//
// 供后台源列表展示「实测 vs 配置」。没有足够样本的源不出现在返回里
// （前端据此显示「样本不足」而不是给一个假数字）。
func (a *App) MeasuredRatioMap() map[int]float64 {
	const ck = "ratio_measured_map"
	if v, ok := a.l1.get(ck); ok {
		if m, ok := v.(map[int]float64); ok {
			return m
		}
	}
	out := map[int]float64{}
	samples, err := a.QueryRatioSamples(14)
	if err == nil {
		for _, s := range samples {
			if s.Usable() {
				out[s.SourceID] = roundTo(s.Measured(), 3)
			}
		}
	}
	a.l1.set(ck, out, measuredRatioCacheTTL*time.Millisecond)
	return out
}

// MeasuredCharsPerToken 单个源的实测字符/token；样本不足返回 nil
func (a *App) MeasuredCharsPerToken(sourceID int) *float64 {
	if sourceID <= 0 {
		return nil
	}
	if v, ok := a.MeasuredRatioMap()[sourceID]; ok {
		return &v
	}
	return nil
}
