// 统一日志入口：单行 key=value 输出带 time/level/request_id，过滤控制字符防日志注入。
package observability

import (
	"context"
	"log"
	"strings"
)

// Log 统一日志入口（level: info/warn/error；kv 成对，奇数末项忽略）
//
// 用标准 log 包输出一行：时间由 log 包带（含标准 flag），这里补级别、
// request_id、msg 与清理后的 k=v。所有外部输入在落行前过滤换行与控制字符，
// 否则请求路径/模型名里的 \n 能伪造出第二条日志。
func Log(ctx context.Context, level, msg string, kv ...string) {
	if level == "" {
		level = "info"
	}
	var b strings.Builder
	b.WriteString("level=")
	b.WriteString(sanitizeLog(level))
	b.WriteString(" request_id=")
	b.WriteString(sanitizeLog(RequestIDFrom(ctx)))
	b.WriteString(" msg=")
	b.WriteString(sanitizeLog(msg))
	for i := 0; i+1 < len(kv); i += 2 {
		k := sanitizeLog(kv[i])
		if k == "" {
			continue
		}
		b.WriteString(" ")
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(sanitizeLog(kv[i+1]))
	}
	log.Print(b.String())
}

// sanitizeLog 去掉换行与 C0/C1 控制字符（含 \r\n\t），替换为空格避免粘连
func sanitizeLog(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
