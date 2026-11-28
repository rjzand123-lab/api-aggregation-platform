// 豆包：字节跳动三行帧的切帧解析（从 doubao_stream.go 拆出）。
//
// 上游响应**不是标准 SSE**：每帧是 id: / event: / data: 三行 + 空行。
// 用只认 data: 的通用 SSE 解析器会**静默丢掉全部内容**——HTTP 200、
// 网关指标正常、客户端收到空回复，没有任何错误可查。
//
// 因此这里自己切帧，两个硬要求：
//   - data 可多行，用 \n 拼接
//   - 必须保留未成帧的尾巴（网络读边界与帧边界不对齐）
package app

import "strings"

// doubaoFrame 一个解析出的帧
type doubaoFrame struct {
	ID    string
	Event string
	Data  string
}

// doubaoParseFrames 从累积缓冲里切出完整帧，返回帧列表与剩余尾巴
//
// 帧边界是 \r?\n\r?\n。字段切分在第一个 ':' 处，value 前若有一个空格
// 则去掉一个（与上游编码一致，不能 trim 掉全部空格——data 里的空格有意义）。
func doubaoParseFrames(buf string) ([]doubaoFrame, string) {
	var frames []doubaoFrame

	for {
		idx, sepLen := doubaoFrameBoundary(buf)
		if idx < 0 {
			return frames, buf
		}
		raw := buf[:idx]
		buf = buf[idx+sepLen:]

		var (
			id, event string
			dataLines []string
		)
		for _, line := range strings.Split(raw, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if line == "" || strings.HasPrefix(line, ":") {
				continue // 空行与注释行跳过
			}
			field, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			// 只去掉一个前导空格，不 TrimSpace
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "id":
				id = value
			case "event":
				event = value
			case "data":
				dataLines = append(dataLines, value)
			}
		}
		// 既无 data 也无 event 的帧没有意义
		if len(dataLines) == 0 && event == "" {
			continue
		}
		frames = append(frames, doubaoFrame{
			ID:    id,
			Event: strings.TrimSpace(event),
			Data:  strings.Join(dataLines, "\n"),
		})
	}
}

// doubaoFrameBoundary 找第一个帧边界，返回位置与分隔符长度
//
// 优先匹配 \r\n\r\n：若只按 \n\n 找，会把 \r 残留在 data 尾部。
func doubaoFrameBoundary(buf string) (int, int) {
	if i := strings.Index(buf, "\r\n\r\n"); i >= 0 {
		return i, 4
	}
	if i := strings.Index(buf, "\n\n"); i >= 0 {
		return i, 2
	}
	return -1, 0
}
