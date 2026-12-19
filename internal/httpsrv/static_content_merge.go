// 内容库读路径的骨架合成（static_content.go 按职责拆分出来）。
// 保留文件 body 的骨架布局，只把正文换成库里的；细节见知识库「内容库与骨架层同步」。
package httpsrv

import (
	"regexp"
	"strings"
)

// assetMarker 骨架标签的分隔标记；控制字符 U+0000 不会与正文撞车（须写转义序列）。
const assetMarker = "\u0000"

// 正文与骨架的定位标记；不引入 HTML 解析器，保留正文原始字节。
var (
	reBodyOpen  = regexp.MustCompile(`(?i)<body[^>]*>`)
	reBodyClose = regexp.MustCompile(`(?i)</body\s*>`)
	// 骨架标签：script 与 link。它们的 src/href 指向静态资源，
	// 属于骨架层，必须跟着文件走（见文件头）。
	reAssetTag = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>|<script\b[^>]*/>|<link\b[^>]*>`)
)

// mergeContentBody 文件骨架 + 库正文 = 实际输出；定位失败退回库正文。
func mergeContentBody(fileBody, dbBody string) string {
	// 内容完全一致时直接输出文件那一份（正确性：合成会重排字节，线上输出须与磁盘文件一致）。
	if fileBody == dbBody {
		return fileBody
	}
	head, tail, ok := bodyShell(fileBody)
	if !ok {
		return dbBody
	}
	fileInner, _ := bodyInner(fileBody)
	dbInner, _ := bodyInner(dbBody)
	return head + spliceBody(fileInner, dbInner) + tail
}

// spliceBody 保留文件 body 的骨架布局，正文换成库里的。
// 骨架标签数量一致时按段一一对应（正文段用库里的，标签原位、版本号用文件里的）；
// 数量不一致才退回「库正文为主、文件标签按序补上」。
// 夹在正文之间的内联调用脚本必须留在原位，否则内容会堆到页脚下面。
func spliceBody(fileInner, dbInner string) string {
	_, fileTags := splitSegments(fileInner)
	dbTexts, dbTags := splitSegments(dbInner)
	if len(fileTags) == len(dbTags) {
		var b strings.Builder
		b.Grow(len(fileInner) + len(dbInner))
		for i, tag := range fileTags {
			b.WriteString(dbTexts[i])
			b.WriteString(tag)
		}
		b.WriteString(dbTexts[len(fileTags)])
		return b.String()
	}
	fileAssets := assetTags(fileInner)
	// 库正文里的骨架标签先剥出来（避免同一标签在正文与骨架里各出现一次）
	dbAssets := assetTags(dbInner)
	dbText := reAssetTag.ReplaceAllString(dbInner, "")
	var b strings.Builder
	b.Grow(len(fileInner) + len(dbInner))
	// 库正文里的骨架标签：文件没有的才补（管理员可能真的加了 script）
	for _, a := range missingAssets(dbAssets, fileAssets) {
		b.WriteString(a)
	}
	b.WriteString(dbText)
	// 文件骨架：逐段输出，标记位换回标签原文，其余只保留空白
	for i, part := range strings.Split(markAssets(fileInner), assetMarker) {
		if i%2 == 1 {
			b.WriteString(part)
			continue
		}
		b.WriteString(blankOnly(part))
	}
	return b.String()
}

// splitSegments 把 body 内按骨架标签切成文本段与标签段（文本段永远多一个）。
func splitSegments(s string) (texts, tags []string) {
	prev := 0
	for _, m := range reAssetTag.FindAllStringIndex(s, -1) {
		texts = append(texts, s[prev:m[0]])
		tags = append(tags, s[m[0]:m[1]])
		prev = m[1]
	}
	texts = append(texts, s[prev:])
	return texts, tags
}

// markAssets 把每个骨架标签用 assetMarker 包起来，便于按段切分
func markAssets(s string) string {
	return reAssetTag.ReplaceAllStringFunc(s, func(tag string) string {
		return assetMarker + tag + assetMarker
	})
}

// blankOnly 只保留空白字符（缩进、换行），丢弃正文内容
//
// 为什么要保留空白而不是把标签紧挨着拼起来：文件里标签之间常有缩进与
// 换行，去掉会让整页变成一个超长行，出问题时要靠 diff 定位就废了。
func blankOnly(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// bodyInner 取 body 内部正文；第二个返回值表示「定位到了 body 标记」
func bodyInner(s string) (string, bool) {
	open := reBodyOpen.FindStringIndex(s)
	closeIdx := reBodyClose.FindStringIndex(s)
	if open == nil || closeIdx == nil || closeIdx[0] < open[1] {
		return s, false
	}
	return s[open[1]:closeIdx[0]], true
}

// bodyShell 取文件的 body 前后两段；定位不到返回 false
func bodyShell(s string) (head, tail string, ok bool) {
	open := reBodyOpen.FindStringIndex(s)
	closeIdx := reBodyClose.FindStringIndex(s)
	if open == nil || closeIdx == nil || closeIdx[0] < open[1] {
		return "", "", false
	}
	return s[:open[1]], s[closeIdx[0]:], true
}
