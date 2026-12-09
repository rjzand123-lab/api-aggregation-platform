package risk

import "strings"

// LatestUserText 只拼接最后一条 role=user 的消息，供旧检测器补充信号。
func LatestUserText(req *Request) string {
	if req == nil {
		return ""
	}
	latest := -1
	for _, seg := range req.Segments {
		if seg.Role == "user" && seg.MessageIndex > latest {
			latest = seg.MessageIndex
		}
	}
	if latest < 0 {
		return ""
	}
	var b strings.Builder
	for _, seg := range req.Segments {
		if seg.MessageIndex == latest {
			b.WriteString(seg.Text)
			b.WriteString("\n")
		}
	}
	return b.String()
}
