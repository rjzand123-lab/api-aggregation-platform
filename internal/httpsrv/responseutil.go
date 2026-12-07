// HTTP 层通用取值工具。
//
// 从 server.go 拆出（原文件 207 行）。拆分依据：本文件是「与业务无关的类型转换」，
// 而 server.go 承担路由装配与健康检查——工具函数的变更频率与它们完全不同。
package httpsrv

import (
	"aiapigo/internal/app"
)

func intOfAny(m map[string]any, k string) int {
	v, ok := m[k]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case string:
		// 关键：DECIMAL/DECIMAL 聚合（SUM/AVG/ROUND）在 MySQL 文本协议里是 decimal 类型，
		// 驱动为保证精度还原为 string。只判 int64 会让所有 SUM/COUNT 结果读成 0
		// （dashboard 的 today_tokens/avg_ms 就曾因此恒为 0）。
		return app.AtoiSafe(x)
	case []byte:
		return app.AtoiSafe(string(x))
	}
	return 0
}
