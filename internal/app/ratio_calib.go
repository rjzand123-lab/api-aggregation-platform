// 上下文预算的「字符/token 换算系数」自动校准（2026-12-09；2026-12-15 改判据）。
// 从 request_logs 的 prompt_chars_sent / prompt_tokens 聚合比值反推真实系数并写回 api_sources。
// 准入边界见 Usable()：样本>=20、token>=10万、区间(0.5,20)、前后半窗聚合比值相对差<=ratioMaxDrift。
// 与现值差异 <= ratioMinChange 不写，避免每分钟抖动；settings.ratio_auto_calib=0 可关掉。
// 详细事故记录见 wiki「上下文预算的换算系数」。
package app

import (
	"log"
	"math"
)

// 自动校准的安全边界（见文件头「安全边界」）
const (
	// ratioMinSamples 至少要有这么多条成功请求才敢写
	ratioMinSamples = 20
	// ratioMinTokens 这些请求的 token 总和下限（小请求比值噪声大）
	ratioMinTokens = 100000
	// ratioMaxDrift 前后两半窗口聚合比值的相对差上限，超过说明内容构成在变
	ratioMaxDrift = 0.25
	// ratioMinChange 与现有值的相对差异超过它才写（避免每分钟抖动）
	ratioMinChange = 0.20
	// ratioMinTokenPerReq 单条请求至少这么多 token 才计入样本
	ratioMinTokenPerReq = 500
	// ratioSettingKey 全局开关：1=自动校准（默认），0=只用人工配置
	ratioSettingKey = "ratio_auto_calib"
)

// RatioSample 某个源在一段时间内的换算系数样本
type RatioSample struct {
	SourceID int
	Count    int
	Chars    int64
	Tokens   int64
	// RecentChars/RecentTokens 近一半窗口（sinceDays/2）的字符与 token 总量
	RecentChars  int64
	RecentTokens int64
}

// Measured 该样本算出的字符/token（0 = 样本不可用）
func (s RatioSample) Measured() float64 {
	if s.Tokens <= 0 || s.Count <= 0 {
		return 0
	}
	return float64(s.Chars) / float64(s.Tokens)
}

// Usable 样本是否足以概括出一个常数
//
// 纯函数，便于单测钉住边界——这里每放宽一点，就多一分「用脏数据改全站量尺」
// 的风险。
func (s RatioSample) Usable() bool {
	if s.Count < ratioMinSamples || s.Tokens < ratioMinTokens {
		return false
	}
	r := s.Measured()
	if r <= 0.5 || r >= 20 {
		return false // 与 ctxCharsRatio 的认可区间保持一致
	}
	// 前后两半窗口的聚合比值要一致；任一半样本不足时无从对比，放行
	olderTokens := s.Tokens - s.RecentTokens
	if s.RecentTokens < ratioMinTokens || olderTokens < ratioMinTokens {
		return true
	}
	recent := float64(s.RecentChars) / float64(s.RecentTokens)
	older := float64(s.Chars-s.RecentChars) / float64(olderTokens)
	return math.Abs(recent-older) <= r*ratioMaxDrift
}

// QueryRatioSamples 从历史日志统计各源的字符/token 实测比值
//
// 只统计 response_state='ok' 且 prompt_tokens 有回报的行：失败请求的
// prompt_tokens 是 0 或估算值，混进来会把比值拉偏。
func (a *App) QueryRatioSamples(sinceDays int) ([]RatioSample, error) {
	if a.DB == nil {
		return nil, nil
	}
	if sinceDays <= 0 {
		sinceDays = 14
	}
	half := sinceDays / 2
	if half < 1 {
		half = 1
	}
	rows, err := a.DB.Query(
		`SELECT source_id,
		        COUNT(*) AS n,
		        SUM(prompt_chars_sent) AS chars,
		        SUM(prompt_tokens) AS toks,
		        SUM(CASE WHEN created_at >= NOW() - INTERVAL ? DAY THEN prompt_chars_sent ELSE 0 END) AS recent_chars,
		        SUM(CASE WHEN created_at >= NOW() - INTERVAL ? DAY THEN prompt_tokens ELSE 0 END) AS recent_toks
		   FROM request_logs
		  WHERE created_at >= NOW() - INTERVAL ? DAY
		    AND source_id IS NOT NULL
		    AND response_state = 'ok'
		    AND prompt_tokens >= ?
		    AND prompt_chars_sent > 0
		  GROUP BY source_id`,
		half, half, sinceDays, ratioMinTokenPerReq)
	if err != nil {
		return nil, err
	}
	out := make([]RatioSample, 0, len(rows))
	for _, r := range rows {
		s := RatioSample{
			SourceID:     intOf(r, "source_id"),
			Count:        intOf(r, "n"),
			Chars:        int64(floatOf(r, "chars")),
			Tokens:       int64(floatOf(r, "toks")),
			RecentChars:  int64(floatOf(r, "recent_chars")),
			RecentTokens: int64(floatOf(r, "recent_toks")),
		}
		if s.SourceID <= 0 {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// CalibrateRatios 用历史日志自动校准 api_sources.token_chars_ratio
//
// 返回实际写入的源数。每轮只做一次 GROUP BY，代价可忽略。
func (a *App) CalibrateRatios(sinceDays int) int {
	if a.SettingGet(ratioSettingKey, "1") != "1" {
		return 0
	}
	samples, err := a.QueryRatioSamples(sinceDays)
	if err != nil {
		log.Printf("换算系数校准: 查询样本失败: %v", err)
		return 0
	}
	// 现有配置一次性读出，避免逐源查库
	current := map[int]*float64{}
	if rows, err := a.DB.Query("SELECT id, token_chars_ratio FROM api_sources"); err == nil {
		for _, r := range rows {
			if v, ok := r["token_chars_ratio"]; ok && v != nil {
				f := floatOf(r, "token_chars_ratio")
				current[intOf(r, "id")] = &f
			}
		}
	}

	written := 0
	for _, s := range samples {
		if !s.Usable() {
			continue
		}
		want := roundTo(s.Measured(), 3)
		if old := current[s.SourceID]; old != nil {
			// 差异不足则不写：避免每分钟把值改来改去
			if math.Abs(want-*old) <= *old*ratioMinChange {
				continue
			}
		}
		if _, _, err := a.DB.Exec(
			"UPDATE api_sources SET token_chars_ratio = ? WHERE id = ?", want, s.SourceID); err != nil {
			log.Printf("换算系数校准: 写源 %d 失败: %v", s.SourceID, err)
			continue
		}
		old := "未配置"
		if v := current[s.SourceID]; v != nil {
			old = formatFloatTrim(*v)
		}
		log.Printf("换算系数校准: 源 %d %s → %s（样本 %d 条，实测 %.3f 字符/token）",
			s.SourceID, old, formatFloatTrim(want), s.Count, s.Measured())
		written++
	}
	if written > 0 {
		// 源的整行缓存里带着旧系数，不清的话要等 TTL 才生效
		a.CacheClear("sources")
	}
	return written
}

// formatFloatTrim 系数展示（去掉多余的 0）
func formatFloatTrim(v float64) string {
	return trimNumStr(v)
}
