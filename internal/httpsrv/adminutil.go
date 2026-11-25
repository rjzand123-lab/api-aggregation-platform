// 管理端通用工具函数：类型转换、参数解析、金额格式化、有效期换算。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。本文件只放无状态的小工具，
// 不依赖 Server 状态，任何管理端子文件都可以直接用。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
	"time"
)

// boolInt 布尔转 0/1（PHP 侧的开关字段一律以整数下发，前端用 +g.xxx 强转）
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- 仪表盘

// queryUserID 从 query 里取用户 id，兼容 uid / user_id 两种写法。
//
// 前端各页历史命名不统一（有的传 uid，有的传 user_id），
// 后端只认一种时筛选会被静默忽略——不报错、只是结果不对，
// 属于最难发现的一类 bug。这里统一收口。
func queryUserID(r *http.Request) int {
	for _, k := range []string{"uid", "user_id"} {
		if v := app.AtoiSafe(strings.TrimSpace(r.URL.Query().Get(k))); v > 0 {
			return v
		}
	}
	return 0
}

// payloadSource 载荷来源标记，供前端决定展示方式
//
// 前端 admin-logs-render.js 依赖 d.source：'none' 时提示「该记录没有载荷」。
// 早期后端根本没回这个字段，前端拿到 undefined 既不算 none 也不算有内容，
// 弹窗打开是空的——用户以为功能坏了。
func payloadSource(reqBody, upErr, path string) string {
	if reqBody == "" && upErr == "" && path == "" {
		return "none"
	}
	if path != "" {
		return "file"
	}
	return "db"
}

func nullableIntValue(m map[string]any, k string) *int {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	n := intOfAny(m, k)
	return &n
}

func nullableFloatValue(m map[string]any, k string) *float64 {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	f := floatOfAny(v)
	return &f
}

func nullableFloatAny(v any) any {
	if v == nil {
		return nil
	}
	return floatOfAny(v)
}

func formatFloatAny(v any) string {
	return app.FmtMoney(floatOfAny(v), 6)
}

func toIntList(v any) []int {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(arr))
	for _, x := range arr {
		n := intOfAny(map[string]any{"v": x}, "v")
		if n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// parseLogTime 解析日志时间字符串为 Unix 秒（对齐 PHP strtotime）
//
// 只处理本项目实际出现的两种格式；解析失败返回 0，
// 调用方按「当日 00:00:00」兜底不会 panic。
func parseLogTime(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// ---------------------------------------------------------------- 反代协议自检（relay_status 支撑）

// redeemExpireDaysToUnitDays 把「数量 + 单位」换算成天数（卡密赠送有效期用）
//
// 单位与上限（需求指定，超限按上限夹紧而不是报错——管理员输入 999 小时
// 时按 24 小时处理，比让保存失败更符合预期）：
//
//	second 秒  最多 86400（= 1 天）
//	minute 分  最多 1440（= 1 天）
//	hour   时  最多 24（= 1 天）
//	day    天  最多 3650（= 10 年）
//	year   年  最多 10
//
// 结果统一成天数（向上取整到至少 1 天，但 0 表示永不过期，必须原样保留）。
func redeemExpireDaysToUnitDays(value int, unit string) int {
	if value < 0 {
		value = 0
	}
	if value == 0 {
		return 0 // 0 = 永不过期
	}
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "second", "s", "秒":
		if value > 86400 {
			value = 86400
		}
		// 秒级有效期不足 1 天时按 1 天算：天数是最小记账粒度
		d := (value + 86399) / 86400
		if d < 1 {
			d = 1
		}
		return d
	case "minute", "min", "分", "分钟":
		if value > 1440 {
			value = 1440
		}
		d := (value + 1439) / 1440
		if d < 1 {
			d = 1
		}
		return d
	case "hour", "h", "时", "小时":
		if value > 24 {
			value = 24
		}
		d := (value + 23) / 24
		if d < 1 {
			d = 1
		}
		return d
	case "year", "y", "年":
		if value > 10 {
			value = 10
		}
		return value * 365
	default: // day / 天 / 空
		if value > 3650 {
			value = 3650
		}
		return value
	}
}
