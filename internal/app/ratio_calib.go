// 上下文预算的「字符/token 换算系数」自动校准（2026-12-09）。
//
// ## 为什么需要这个
//
// api_sources.token_chars_ratio 决定「1 个 token 折合多少字符」，是上下文
// 预算估算的量尺。它一旦配错，裁剪判定就整体失真，而且**不会有任何报错**：
//
//	实测（2026-12-09，源 66 Trae）：配置 1.35，真实 3.00
//	→ 估算放大 2.2 倍 → 10 万字符的请求被当成 7.7 万 token
//	→ 预算 14 万，超过即裁剪 → 真实只用了 3 万 token 就被砍掉 166 条历史
//
// 更糟的是这个值**后台没有输入框**（前端从未引用过该列），只能改库，
// 于是「配错了没人知道、知道了也没地方改」。
//
// ## 为什么可以自动算
//
// 它本质由上游的分词器决定，不随内容飘。实测各时间窗口（1/3/7/14 天）
// 算出来完全一致：Trae 3.00、WB 2.18。标准差 0.1~0.2，足够稳定。
//
// 数据来源是 request_logs 里**上游真实回报的 prompt_tokens** 与
// 我们实际发出的 prompt_chars_sent —— 两者同源于同一次请求，比值即真实量尺。
// 这比任何主动探测都可信，且零成本（一次 GROUP BY）。
//
// ## 安全边界
//
// 自动写库必须能「自己停下来」，否则一次数据异常就会把全站裁剪判定带偏：
//   - 样本不足（< ratioMinSamples）不写
//   - 总 token 太少（< ratioMinTokens）不写：小请求的比值噪声大
//   - 单条请求比值离散度太大（max/min > ratioMaxSpread）不写：
//     说明这批请求内容构成差异极大，一个常数概括不了
//   - 与现有值差异不足 ratioMinChange 不写：避免每分钟抖动
//   - 结果必须落在 ctxCharsRatio 认的区间 (0.5, 20) 内，否则不写
//   - 全局开关 settings.ratio_auto_calib 可一键关掉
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
	// ratioMaxSpread 单条请求比值 max/min 的上限，超过说明样本不可概括
	ratioMaxSpread = 1.60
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
	MinRatio float64
	MaxRatio float64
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
	// 单条请求比值离散度：min 可能为 0（异常行），用 >0 才判
	if s.MinRatio > 0 && s.MaxRatio > 0 && s.MaxRatio/s.MinRatio > ratioMaxSpread {
		return false
	}
	return true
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
	rows, err := a.DB.Query(
		`SELECT source_id,
		        COUNT(*) AS n,
		        SUM(prompt_chars_sent) AS chars,
		        SUM(prompt_tokens) AS toks,
		        MIN(prompt_chars_sent / GREATEST(prompt_tokens, 1)) AS min_r,
		        MAX(prompt_chars_sent / GREATEST(prompt_tokens, 1)) AS max_r
		   FROM request_logs
		  WHERE created_at >= NOW() - INTERVAL ? DAY
		    AND source_id IS NOT NULL
		    AND response_state = 'ok'
		    AND prompt_tokens >= ?
		    AND prompt_chars_sent > 0
		  GROUP BY source_id`,
		sinceDays, ratioMinTokenPerReq)
	if err != nil {
		return nil, err
	}
	out := make([]RatioSample, 0, len(rows))
	for _, r := range rows {
		s := RatioSample{
			SourceID: intOf(r, "source_id"),
			Count:    intOf(r, "n"),
			Chars:    int64(floatOf(r, "chars")),
			Tokens:   int64(floatOf(r, "toks")),
			MinRatio: floatOf(r, "min_r"),
			MaxRatio: floatOf(r, "max_r"),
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
