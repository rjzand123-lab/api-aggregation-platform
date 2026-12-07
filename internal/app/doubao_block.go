// 豆包：块（content_block）树的解析与状态（从 doubao_stream.go 拆出）。
// 豁免：215 行（200 目标线之上，240 死线之下）。原因：doubaoBlockScanner 的 Feed/walk/visitBlock/appendSummary 与 doubaoThinkingPlaceholder/doubaoCreationURLs 是同一个跨帧块状态机的分步实现（thinkingIDs 必须跨帧保持），拆开要把这份状态结构单独导出。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 正文、思考、生图全在这套块结构里，靠 block_type 与 parent_id 区分：
//
//	10000  文本块
//	10040  思考容器（其 block_id 进入 thinkingIds 集合）
//	10000 且 parent_id ∈ thinkingIds  → 思考正文（不是答案！）
//	2074   生图块
//
// thinkingIds 必须**跨帧保持状态**：容器块与它的子块常常不在同一帧里，
// 每帧重置集合会把思考内容错当正文吐给用户。
package app

import (
	"encoding/json"
	"strings"
)

const (
	doubaoBlockText     = 10000
	doubaoBlockThinking = 10040
	doubaoBlockCreation = 2074
)

// doubaoBlockScanner 跨帧累积的块状态
type doubaoBlockScanner struct {
	thinkingIDs map[string]bool
	answer      strings.Builder
	reasoning   strings.Builder
	// summaryPrev 思考摘要的前一次快照
	//
	// summary 是**累积快照**而不是增量：直接拼会整段重复，
	// 必须只取比上次新增的尾部。
	summaryPrev string
	images      []string
}

func newDoubaoBlockScanner() *doubaoBlockScanner {
	return &doubaoBlockScanner{thinkingIDs: map[string]bool{}}
}

// doubaoBlockResult 一次喂入产生的新增内容
type doubaoBlockResult struct {
	Text      string
	Reasoning string
	Images    []string
}

// Feed 递归扫描任意 JSON 值里的块节点
//
// 不依赖固定外层结构：上游在不同事件里把块放在 message/content/patch_value
// 等不同位置，只认「长得像块」的节点。对上层做严格 schema 校验会漏帧。
func (s *doubaoBlockScanner) Feed(v any) doubaoBlockResult {
	var out doubaoBlockResult
	s.walk(v, &out)
	return out
}

// walk 递归遍历
func (s *doubaoBlockScanner) walk(v any, out *doubaoBlockResult) {
	switch x := v.(type) {
	case map[string]any:
		s.visitBlock(x, out)
		for _, child := range x {
			s.walk(child, out)
		}
	case []any:
		for _, child := range x {
			s.walk(child, out)
		}
	}
}

// visitBlock 处理单个可能是块的节点
func (s *doubaoBlockScanner) visitBlock(m map[string]any, out *doubaoBlockResult) {
	blockType := intOf(m, "block_type")
	blockID := strings.TrimSpace(strOf(m, "block_id"))
	parentID := strings.TrimSpace(strOf(m, "parent_id"))

	// 思考容器：记住 id，后续子块据此分流
	if blockType == doubaoBlockThinking {
		if blockID != "" {
			s.thinkingIDs[blockID] = true
		}
		// 容器自身的 text_block 可能是占位标题（「正在思考」），不进正文
		return
	}

	// 生图块
	if blockType == doubaoBlockCreation {
		for _, u := range doubaoCreationURLs(m) {
			s.images = append(s.images, u)
			out.Images = append(out.Images, u)
		}
		return
	}

	content, ok := m["content"].(map[string]any)
	if !ok {
		return
	}
	tb, ok := content["text_block"].(map[string]any)
	if !ok {
		return
	}

	// 有 text 就用 text；只有 summary 时走摘要增量路径
	text := strOf(tb, "text")
	if text == "" {
		s.appendSummary(strOf(tb, "summary"), parentID, out)
		return
	}

	// parent_id 指向思考容器 → 这是思考正文，不是答案
	if parentID != "" && s.thinkingIDs[parentID] {
		s.reasoning.WriteString(text)
		out.Reasoning += text
		return
	}
	if blockType == doubaoBlockText || blockType == 0 {
		s.answer.WriteString(text)
		out.Text += text
	}
}

// appendSummary 处理思考摘要的累积快照
//
// summary 是「当前完整摘要」而非增量，所以只取比上次多出来的尾部；
// 若新快照不以旧快照开头（上游重写了内容），则整段重发。
func (s *doubaoBlockScanner) appendSummary(summary, parentID string, out *doubaoBlockResult) {
	summary = strings.TrimSpace(summary)
	if summary == "" || doubaoThinkingPlaceholder(summary) {
		return
	}
	if parentID == "" || !s.thinkingIDs[parentID] {
		return
	}
	delta := summary
	if s.summaryPrev != "" {
		if strings.HasPrefix(summary, s.summaryPrev) {
			delta = strings.TrimPrefix(summary, s.summaryPrev)
		}
	}
	s.summaryPrev = summary
	if delta == "" {
		return
	}
	s.reasoning.WriteString(delta)
	out.Reasoning += delta
}

// doubaoThinkingPlaceholder 判断是否是思考占位标题
//
// 「正在思考 / 已完成思考 / thinking」这类标题会混在 summary 里，
// 直接当正文发会让用户看到一堆状态词而不是推理内容。
func doubaoThinkingPlaceholder(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "正在思考", "已完成思考", "思考中", "已深度思考", "深度思考中",
		"thinking", "thinking...", "thought":
		return true
	}
	return false
}

// doubaoCreationURLs 从生图块里取图片 URL（按质量从高到低回退）
func doubaoCreationURLs(m map[string]any) []string {
	content, ok := m["content"].(map[string]any)
	if !ok {
		return nil
	}
	cb, ok := content["creation_block"].(map[string]any)
	if !ok {
		return nil
	}
	creations, ok := cb["creations"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(creations))
	for _, c := range creations {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		img, ok := cm["image"].(map[string]any)
		if !ok {
			continue
		}
		// 原图优先，逐级回退；取不到就跳过，不报错
		for _, key := range []string{"image_ori_raw", "image_ori", "image_preview", "image_thumb"} {
			if v, ok := img[key].(map[string]any); ok {
				if u := strings.TrimSpace(strOf(v, "url")); u != "" {
					out = append(out, u)
					break
				}
			}
		}
	}
	return out
}

// doubaoJSON 宽松解析：解析失败返回 nil（不产生错误帧）
func doubaoJSON(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return nil
	}
	return v
}
