// messages 之外、但真正发给上游的顶层文本字段抽取（2026-12-12）。
//
// ModerationAllText 只读 messages，但 Anthropic 的 system/tools 与 Responses 的
// input 上游一定会读——检测范围不该取决于客户端用哪个协议。

// 分层没变：ModerationUserText 仍只看 user 消息，本文件只补关键词+骨架的输入面，
// 理由见 moderation_judge.go（顶层 system 混进语境层实测误伤 14/18）。
// 口径对齐：每字段一行，换行在 squashText 里是 \x00 边界符。
package app

import (
	"reflect"
	"sort"
	"strings"
)

const (
	// moderationExtraMaxDepth 递归深度上限
	//
	// tools.parameters 是 JSON Schema，真实嵌套 5～8 层到顶；再深就是病态请求，
	// 同步检测路径不能被它拖死。
	moderationExtraMaxDepth = 8

	// moderationExtraMaxChars 总字符上限（200000）
	//
	// 真实 system+tools 撑死几万，20 万留足余量；超了必须截断，否则单个病态
	// 请求就能耗尽同步路径的内存与时间。
	moderationExtraMaxChars = 200000

	// moderationExtraTruncatedMark 截断标记
	//
	// 用 \x00 开头：它是 squashText 的边界符，标记本身永远拼不出假命中。
	moderationExtraTruncatedMark = "\x00truncated"

	// moderationTruncationBudget 检测前的总文本预算（300000 字符）
	//
	// 引用转发链每深一层多抄一份内层内容，检测也要各自跑一遍；预算锁死这个
	// 放大比例，又远超真实请求（实测最长整份 70 万，那是聊天历史）。
	moderationTruncationBudget = 300000
)

// ModerationExtraText 返回 messages 之外、但会真正发给上游的顶层文本字段
//
//	system     string，或 Anthropic 的 [{"type":"text","text":"..."}] block 数组
//	tools      每项的 name / description / parameters 里的字符串值
//	functions  OpenAI 旧版的同义字段；input 支持 role/content 数组（按 messages 解析）

// 返回空串表示没有额外文本；空白字段不占行（否则会平白插入边界符）。
func ModerationExtraText(body map[string]any) string {
	if body == nil {
		return ""
	}
	e := &moderationExtraExtractor{seen: make(map[uintptr]struct{}, 8)}
	e.field(body["system"])
	e.field(body["tools"])
	e.field(body["functions"])
	e.fieldInput(body["input"])
	// 末尾不留空行：截断标记要能作为整串后缀被识别
	return strings.TrimRight(e.sb.String(), "\n")
}

// ModerationAllTextWithExtra = ModerationAllText + 换行 + ModerationExtraText
//
// 上层闸门把 ModerationAllText 的调用点换成这里（接线由主代理统一做）。
// 两段之间补换行，让 messages 结尾与 system 开头之间也有边界符。
func ModerationAllTextWithExtra(body map[string]any) string {
	base := ModerationAllText(body)
	extra := ModerationExtraText(body)
	switch {
	case base == "":
		return extra
	case extra == "":
		return base
	}
	return base + "\n" + extra
}

// moderationExtraExtractor 一次抽取过程的状态
type moderationExtraExtractor struct {
	sb  strings.Builder
	off bool // 已达字符上限，后续字段全部丢弃
	// seen 记录已展开的 map 指针，防止共享子树被重复展开
	//
	// JSON 解码不会产生环，但同一个子 map 可以被复用在成千上万个位置，
	// 逐次展开就是天量字符串；按指针去重不改变正常请求的结果。
	seen map[uintptr]struct{}
}

// field 写一个顶层字段，文本为空时不占行
//
// 字段写完不留末尾换行，边界符由下一个字段在开头补（writeFieldSeparator），
// 这样截断标记永远压在整串真正结尾，HasSuffix 判断才可靠。
func (e *moderationExtraExtractor) field(raw any) {
	e.writeFieldSeparator()
	e.value(raw, 0, true)
}

// writeFieldSeparator 前一个字段已有内容时，先补一个边界符
func (e *moderationExtraExtractor) writeFieldSeparator() {
	if e.sb.Len() == 0 || e.off {
		return
	}
	if !strings.HasSuffix(e.sb.String(), "\n") {
		e.sb.WriteByte('\n')
	}
}

// fieldInput 顶层 input 走独立入口（它是会话而不是参数组，见 moderation_extra_input.go）
func (e *moderationExtraExtractor) fieldInput(raw any) {
	e.writeFieldSeparator()
	e.extraInputText(raw, 0)
}

// value 递归抽字符串值（不抽对象 key、数字、布尔）
//
// inContent 为 true 表示当前节点本身就是一行内容（字段顶层 / input 的一项），
// 抽完补换行；嵌套里的字符串不逐条换行——否则 [{"text":"制"},{"text":"作"}]
// 会被边界符横插成两段，跨块的词全被拆散。
func (e *moderationExtraExtractor) value(v any, depth int, inContent bool) {
	if e.off || depth > moderationExtraMaxDepth {
		return
	}
	switch x := v.(type) {
	case string:
		e.text(x, inContent)
	case []string:
		for _, s := range x {
			if e.off {
				return
			}
			e.text(s, inContent)
		}
	case []any:
		for _, item := range x {
			if e.off {
				return
			}
			e.value(item, depth+1, inContent)
		}
	case map[string]any:
		e.mapValue(x, depth)
	}
}

// mapValue 展开一个对象：只取 value，key 是协议结构不是内容
func (e *moderationExtraExtractor) mapValue(m map[string]any, depth int) {
	if e.isSeen(m) {
		return
	}
	for _, k := range moderationSortedKeys(m) {
		if e.off {
			return
		}
		e.value(m[k], depth+1, false)
	}
}

// text 写一段字符串；只负责上限，不做裁剪以外的处理
func (e *moderationExtraExtractor) text(s string, newline bool) {
	if s == "" || e.off {
		return
	}
	e.write(s)
	if newline {
		e.write("\n")
	}
}

// write 按剩余额度写入
//
// 截断切在 UTF-8 字节边界上：检测侧大量按 rune 处理，切出半个中文字符会让
// 归一化产生 U+FFFD，既不安全也不美观。
func (e *moderationExtraExtractor) write(s string) {
	remain := moderationExtraMaxChars - e.sb.Len()
	if remain <= 0 {
		e.off = true
		return
	}
	if len(s) <= remain {
		e.sb.WriteString(s)
		return
	}
	cut := remain
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	e.sb.WriteString(s[:cut])
	e.sb.WriteString(moderationExtraTruncatedMark)
	e.off = true
}

// isSeen 用 map 底层指针判断是否已展开过
func (e *moderationExtraExtractor) isSeen(m map[string]any) bool {
	p := reflect.ValueOf(m).Pointer()
	if p == 0 {
		return false
	}
	if _, ok := e.seen[p]; ok {
		return true
	}
	e.seen[p] = struct{}{}
	return false
}

// utf8RuneStart 判断该字节是否是 UTF-8 字符的首字节
func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// moderationSortedKeys 按 key 排序遍历
//
// 顺序固定下来，同一请求跑几遍抽出的文本都一致：留证存的就是这段文本，
// 顺序抖动会让「同一次请求」在两台机器上对不上。
func moderationSortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
