// 本文件由 payload.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"os"
	"path/filepath"
	"strings"
)

// payloadChunks 按字节切段（UTF-8 安全：不会把多字节字符切成两半）
//
// 分段是「不截断」的实现手段：拼回去与原文逐字节一致。
//
// 关键：回退到字符边界时，**下一段必须从回退后的位置接着切**。
// 早期实现用固定的 off += 步进，回退掉的字节会直接丢失（实测 2MB 中文串少 2 字节）。
func payloadChunks(data string) []string {
	var out []string
	b := []byte(data)
	off := 0
	for off < len(b) {
		end := off + PayloadDBChunkBytes
		if end > len(b) {
			end = len(b)
		}
		// 回退到 UTF-8 字符边界：不能切在多字节字符中间
		for end < len(b) && end > off && b[end]&0xC0 == 0x80 {
			end--
		}
		if end <= off {
			// 极端情况：单段上限比一个字符还小，退化为按字节切，避免死循环
			end = off + PayloadDBChunkBytes
			if end > len(b) {
				end = len(b)
			}
		}
		piece := string(b[off:end])
		if piece == "" {
			break
		}
		out = append(out, piece)
		off = end // 从回退后的位置继续，不能丢字节
	}
	return out
}

// PayloadPart 分段正文的一条
type PayloadPart struct {
	Kind  string // request / error
	Seq   int
	Chunk string
}

// PayloadDBFallback 落盘失败时的库内降级：绝不截断
//
// 单个流 ≤ 单段上限 → 整段返回（写 request_body / upstream_error 列）；
// 超过 → 该列返回 nil，正文改为分段数组，由调用方写 request_payload_parts 表。
func PayloadDBFallback(body, errorBody *string) (inlineBody, inlineError *string, parts []PayloadPart) {
	type pair struct {
		kind string
		data *string
	}
	for _, p := range []pair{{"request", body}, {"error", errorBody}} {
		if p.data == nil {
			continue
		}
		if len(*p.data) <= PayloadDBChunkBytes {
			if p.kind == "request" {
				v := *p.data
				inlineBody = &v
			} else {
				v := *p.data
				inlineError = &v
			}
			continue
		}
		for seq, piece := range payloadChunks(*p.data) {
			parts = append(parts, PayloadPart{Kind: p.kind, Seq: seq, Chunk: piece})
		}
	}
	return
}

// PayloadPartsWrite 写入分段正文（日志行插入后调用）
func (a *App) PayloadPartsWrite(logID int64, parts []PayloadPart) {
	if logID <= 0 || len(parts) == 0 {
		return
	}
	for _, p := range parts {
		a.DB.Exec(
			"INSERT INTO request_payload_parts (log_id, kind, seq, chunk) VALUES (?, ?, ?, ?)",
			logID, p.Kind, p.Seq, p.Chunk)
	}
}

// PayloadPartsRead 读取分段正文并拼接（降级场景回读）
//
// 无分段数据返回空串。
func (a *App) PayloadPartsRead(logID int64, kind string) string {
	if logID <= 0 {
		return ""
	}
	rows, err := a.DB.Query(
		"SELECT chunk FROM request_payload_parts WHERE log_id = ? AND kind = ? ORDER BY seq ASC",
		logID, kind)
	if err != nil {
		return ""
	}
	var sb strings.Builder
	for _, r := range rows {
		sb.WriteString(strOf(r, "chunk"))
	}
	return sb.String()
}

// ---------------------------------------------------------------- 保留期清理

// PayloadPurgeDay 删除单个日期目录下所有文件并移除空目录；返回删除文件数
func (a *App) PayloadPurgeDay(dayDir string) int {
	abs := a.payloadAbs(dayDir + "/x")
	if abs == "" {
		return 0
	}
	dir := filepath.Dir(abs)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil {
			n++
		}
	}
	_ = os.Remove(dir)
	return n
}

// PayloadPurgeBefore 删除 dateYmd（含）之前所有日期目录；返回删除文件数
func (a *App) PayloadPurgeBefore(dateYmd string) int {
	root := a.PayloadRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !payloadRelRe.MatchString(name + "/x") {
			continue
		}
		// 严格小于 dateYmd（含当天之前的）
		if name >= dateYmd {
			continue
		}
		n += a.PayloadPurgeDay(name)
	}
	return n
}
