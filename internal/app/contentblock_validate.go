// 内容块正文的形态校验（contentblock_write.go 按职责拆分出来）。
//
// ## 为什么需要它（2026-12-06 事故）
//
// 事故现场：content_blocks 里 page:index.html 这条的 body 只有 1 个字符 "b"
// （updated_by=test、version=3），而读路径「非空就输出」，于是整站首页
// 吐出这一个字符。Redis 侧又是永久缓存，这条垃圾会被一直读下去。
//
// 光靠「管理员不会乱填」不成立——测试接口、脚本、手滑都能写进去。
// 这里在写入口把「明显不是一个页面」的正文挡掉。
//
// ## 边界：只挡明显不对的，不替管理员做排版决定
//
// 校验必须宽松到不影响正常编辑（改一句话、改一段 FAQ 都要能存），
// 所以只拒绝三类：空白、过短、不含任何标签。
package app

import (
	"errors"
	"strconv"
	"strings"
)

// 正文长度下限（按字符数）。
//
// 8 个字符是刻意压得很低的门槛：它挡不住「乱填」，只挡得住「误填」。
// 真正的兜底是下面的「必须含标签」——一个正常页面不可能没有 <p>/<div>。
const contentBodyMinChars = 8

// validateContentBody 校验正文形态；返回 nil 表示可存
//
// 只对 html 格式生效：text 格式本来就是纯文字，不该要求标签。
func validateContentBody(key, body, format string) error {
	if strings.TrimSpace(body) == "" {
		return errors.New("正文不能为空")
	}
	if format != ContentFormatHTML {
		return nil
	}
	// 按字符数而不是字节数：中文一个字 3 字节，用 len() 会让
	// 「很短的正文」在中英文之间判得完全不一样。
	if n := len([]rune(body)); n < contentBodyMinChars {
		return errors.New("正文过短，不像一个页面（至少 " +
			strconv.Itoa(contentBodyMinChars) + " 个字符）")
	}
	if !looksLikePage(body) {
		return errors.New("正文里没有任何 HTML 标签，请确认存的是页面内容")
	}
	return nil
}

// looksLikePage 正文里是否至少有一个成对/自闭的标签
//
// 只找 "<" 后跟字母：这样 "a < b" 这种数学写法不会被误判成标签，
// 而 "<p>"、"<br/>"、"<div class=x>" 都能认出来。
func looksLikePage(body string) bool {
	for i := 0; i < len(body); i++ {
		if body[i] != '<' {
			continue
		}
		if i+1 >= len(body) {
			break
		}
		c := body[i+1]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	return false
}
