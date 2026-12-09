package risk

import (
	"strings"
	"unicode"
)

// Normalize 只做可预测的兼容归一：小写、全角转半角、去零宽/控制字符、
// 折叠空白。不删除普通标点，因为引号、代码围栏和分隔线本身是语境证据。
func Normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	pendingSpace := false
	for _, r := range strings.ToLower(s) {
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		}
		switch r {
		case 0x200B, 0x200C, 0x200D, 0xFEFF, 0x00AD:
			continue
		case '\t', '\r', '\n', '\f', '\v':
			r = ' '
		}
		if unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			pendingSpace = true
			continue
		}
		if pendingSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		pendingSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// maskReferences 将引号与代码围栏中的内容替换为等长空格，保留外围的
// “请分析/请执行”等任务指令。按 rune 处理，避免中文截断。
// 超长文本只对前段做掩码：引用框架判断依赖「开头提出的任务」，
// 对 6 万字符做两次 rune 拷贝（约 29MB/次）没有收益，只会拖慢同步路径。
const maskMaxRunes = 8000

func maskReferences(s string) string {
	if rs := []rune(s); len(rs) > maskMaxRunes {
		s = string(rs[:maskMaxRunes])
	}
	rs := []rune(s)
	out := append([]rune(nil), rs...)
	var quote rune
	inFence := false
	for i := 0; i < len(rs); i++ {
		// 直接比较三个 rune，不构造子串：旧写法每轮都分配一次字符串，
		// 长文本上这一处占了掩码开销的三成以上。
		if i+2 < len(rs) && rs[i] == '`' && rs[i+1] == '`' && rs[i+2] == '`' {
			inFence = !inFence
			out[i], out[i+1], out[i+2] = ' ', ' ', ' '
			i += 2
			continue
		}
		r := rs[i]
		if inFence {
			out[i] = ' '
			continue
		}
		if quote != 0 {
			if r != quote {
				out[i] = ' '
			}
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '「', '『', '“', '‘':
			quote = map[rune]rune{'「': '」', '『': '』', '“': '”', '‘': '’'}[r]
			out[i] = ' '
		case '"', '\'':
			// 英文引号只包裹较短引用，避免把 it's 的撇号当成引用起点。
			if r == '\'' && (i == 0 || unicode.IsLetter(rs[i-1])) {
				continue
			}
			quote = r
			out[i] = ' '
		}
	}
	return string(out)
}

func containsAny(s string, needles []string) (string, bool) {
	for _, n := range needles {
		if n != "" && containsMarker(s, n) {
			return n, true
		}
	}
	return "", false
}

// containsMarker 对英文词边界敏感，避免 review 命中 previous 一类子串；
// 中文等非 ASCII 标记仍按子串匹配。
func containsMarker(s, marker string) bool {
	for start := 0; start+len(marker) <= len(s); {
		i := strings.Index(s[start:], marker)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(marker)
		ok := true
		if i > 0 && isASCIIWordByte(marker[0]) && isASCIIWordByte(s[i-1]) {
			ok = false
		}
		if end < len(s) && isASCIIWordByte(marker[len(marker)-1]) && isASCIIWordByte(s[end]) {
			ok = false
		}
		if ok {
			return true
		}
		start = i + 1
	}
	return false
}
func isASCIIWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}
