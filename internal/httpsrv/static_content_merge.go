// 内容库读路径的骨架合成（static_content.go 按职责拆分出来）。
//
// ## 为什么需要合成（2026-12-06 事故）
//
// 内容块按整页存 HTML，于是页面里的 script/link 也被一起存进库。
// 而导入是 INSERT IGNORE（只补缺不覆盖），文件里 bump 了 ?v= 或新增了
// script，库里那份**永远不会更新**。实测 38 条里 28 条与文件不一致，
// 其中 3 条缺 script——页面能打开但对应区块静默不工作。
//
// ## 骨架标签必须原位保留，不能集中提前
//
// 实测全站 38 个页面：head 里有 35 个 script，**body 内有 574 个**，
// body 之后一个都没有。
//
// 一开始的实现是「把文件的 script 全部提到 body 开头再拼库正文」，
// 结果字节数一样但页面行为变了：script 在 body 内的位置本身就是语义——
// 某个脚本必须排在某些 DOM 节点之后才找得到它们，内联脚本也依赖
// 它前面的外链脚本先执行。集中提前会静默改变这些先后关系。
//
// 正确做法：**保留文件 body 的骨架布局**，只把正文换成库里的。
package httpsrv

import (
	"regexp"
	"strings"
)

// assetMarker 骨架标签的分隔标记
//
// 用控制字符 U+0000：HTML 正文里不可能出现，不会与内容撞车。
// 注意在 Go 源码里必须写成转义序列，不能写字面量，否则源文件本身
// 会被当成二进制文件（实测踩过）。
const assetMarker = "\u0000"

// 正文与骨架的定位标记。
//
// 不引入 HTML 解析器：本项目页面是手写、结构稳定、body 一定存在且不嵌套，
// 用定位标记比拖一个解析器进依赖树更可控，也保留了正文的原始字节
// （解析器会重排属性顺序、改写自闭合标签，反而制造 diff 噪音）。
var (
	reBodyOpen  = regexp.MustCompile(`(?i)<body[^>]*>`)
	reBodyClose = regexp.MustCompile(`(?i)</body\s*>`)
	// 骨架标签：script 与 link。它们的 src/href 指向静态资源，
	// 属于骨架层，必须跟着文件走（见文件头）。
	reAssetTag = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>|<script\b[^>]*/>|<link\b[^>]*>`)
)

// mergeContentBody 文件骨架 + 库正文 = 实际输出
//
// 定位失败就退回库正文——宁可少几个 script，
// 也不能因为格式异常把整页弄坏（输出空串或半截 HTML）。
func mergeContentBody(fileBody, dbBody string) string {
	// 内容完全一致时直接输出文件那一份。
	//
	// 这不是性能优化，是**正确性**要求：合成会重排字节（正文提前、
	// 骨架的空行留在原位），字节数相同但布局变了。库与文件一致是常态
	// （改完页面会跑 sync-content），此时没有任何理由去动它——
	// 动了只会让「线上输出」与「磁盘文件」对不上，出问题时无法用
	// diff 比对定位。
	if fileBody == dbBody {
		return fileBody
	}
	// bodyShell 已经包含「能不能定位 body」的判断，不必再单独调 bodyInner
	// 探一次——两次判断的失败条件完全重合，多一次调用只会让读者以为
	// 它们是不同的前提。
	head, tail, ok := bodyShell(fileBody)
	if !ok {
		return dbBody
	}
	fileInner, _ := bodyInner(fileBody)
	dbInner, _ := bodyInner(dbBody)
	return head + spliceBody(fileInner, dbInner) + tail
}

// spliceBody 保留文件 body 的骨架布局，正文换成库里的
//
// 规则：
//   - 文件 body 内的骨架标签**原位照抄**，位置与顺序都不动
//   - 文件 body 内的非标签内容丢弃（那是旧正文），只留空白保持缩进
//   - 库正文放在骨架标签之前（脚本要能操作到正文的 DOM 节点）
//   - 库正文里自带的骨架标签去重后一并输出
//
// 已知限制：文件里「夹在两段正文之间的 script」会被移到全部正文之后。
// 骨架标签彼此的相对顺序不变，所以脚本间依赖仍然成立；但如果某个脚本
// 依赖它前面某段正文里的元素先渲染，这个先后关系会变。本项目没有这种
// 写法（脚本都在页面末尾统一初始化），故不做更复杂的锚点还原。
func spliceBody(fileInner, dbInner string) string {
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