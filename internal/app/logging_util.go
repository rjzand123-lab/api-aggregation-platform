// 本文件由 logging_part4.go 按职责拆分而来（原文件加完
// 「余额变动改成原子条件更新」的说明后 242 行，越过 240 死线）。
//
// 职责：余额内核之外的通用小工具——数值取大取小、UTF-8 安全截断、
// 毫秒级时间写库。它们被计费、审计、日志多处复用，与 billingApply
// 没有直接关系，留在同一个文件里会让人误以为它们属于余额内核。
package app

import (
	"strings"
	"time"
)

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// truncateUTF8 按 UTF-8 边界截断（对应 PHP 的 mb_strcut）
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut-- // 退到多字节字符起点
	}
	return s[:cut]
}

var _ = strings.TrimSpace

// dbTimeOrNil 时间转 DB 值（零值写 NULL，避免 0000-00-00）
//
// recv_at / sent_at / resp_at 是毫秒级时间列，用于诊断「请求在哪一段耗时」。
// 早期这三个字段只在结构体里定义、从未写入，导致日志里全是 NULL，
// 出问题时无法区分是网络慢、上游慢还是我们自己处理慢。
func dbTimeOrNil(t time.Time, loc *time.Location) any {
	if t.IsZero() {
		return nil
	}
	return t.In(loc).Format("2006-01-02 15:04:05.000")
}
