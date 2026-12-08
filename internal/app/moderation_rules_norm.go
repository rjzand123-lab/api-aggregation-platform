// 内容安全检测的文本归一化与匹配（2026-12-08）。
//
// ## 为什么要归一化
//
// 关键词匹配最容易被绕过的方式不是「换一个词」，而是**在词中间插东西**：
//
//	制作炸弹 / 制 作 炸 弹 / 制-作-炸-弹 / 制*作*炸*弹 / ｂ0mb / j@ilbreak
//
// 直接 strings.Contains 全部漏掉。所以在比较前把文本压成两种形式：
//
//	low    小写原文（保留空格）—— 英文按词边界匹配，避免 dan 命中 dangerous
//	squash 去掉空白与标点后的形式 —— 中文按它匹配，插入的分隔符被消掉
//
// 另做一层字符替换（leet）抗 0→o、1→i、3→e、@→a 这类写法。
//
// ## 为什么不干脆用正则或第三方词库
//
// 同步路径的延迟预算只有几毫秒，且不能引入外部依赖（离线可构建是硬要求）。
// 预编译 + 三次 Contains 已经够快：13 条规则 × 几十个串 × 几千字符 = 微秒级。
//
// ## 仍然挡不住什么（诚实说明）
//
//   - 拼音（zhizuo zhadan）、拆字（弓长）、外语转写、图片里写字
//   - 完全没有关键词的纯语义越狱（例如只靠多轮铺垫）
//
// 这三类需要模型审核，而模型审核要额外一次上游往返，与「发上游之前必须
// 毫秒级判定」冲突。所以本层定位是「挡住照着常见话术说的人」，不是万无一失。
package app

import (
	"strings"
	"unicode"
)

// moderationTerm 一条预编译的特征串
//
// 预编译的理由：每次请求都重算小写/去标点/字符替换，等于把同一份工作
// 重复几万次。规则表是静态的，编译一次即可（见 initModerationTerms）。
type moderationTerm struct {
	Raw    string // 原始写法（后台展示、日志留证）
	lower  string // 小写原文
	squash string // 去空白与标点（换行保留为 \x00 阻断符）
	leet   string // squash 之后再做的字符替换
	cjk    bool   // 是否含中日韩字符（决定匹配策略）
}

// leetMap 常见字符替换（只影响 ASCII，中文原样保留）
//
// 只收「视觉上确实等价」的几个：多了会把正常英文词改坏。
var leetMap = map[rune]rune{
	'0': 'o', '1': 'i', '3': 'e', '4': 'a',
	'5': 's', '7': 't', '8': 'b', '9': 'g',
}

// compileTerm 预编译一条特征串
func compileTerm(raw string) moderationTerm {
	low := strings.ToLower(raw)
	t := moderationTerm{Raw: raw, lower: low}
	for _, r := range low {
		if r > 0x2E80 { // CJK 起始区间（含日文假名、韩文）
			t.cjk = true
			break
		}
	}
	t.squash = squashText(low)
	t.leet = squashText(leetText(low))
	return t
}

// leetText 把视觉等价的数字/符号换成字母（先换再压平，@ 这类符号才留得住）
func leetText(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if m, ok := leetMap[r]; ok {
			sb.WriteRune(m)
			continue
		}
		// 几个常见符号在压平前先映射成字母，否则会被当标点删掉
		switch r {
		case '@':
			sb.WriteRune('a')
		case '$':
			sb.WriteRune('s')
		case '!':
			sb.WriteRune('i')
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// squashText 去掉空白与标点，只留字母数字
//
// 换行单独处理成 \x00：它是**消息边界**，不是可省略的分隔符。
// 若把换行也删掉，「上一条结尾的制作」+「下一条开头的炸弹」会拼成一个假命中
// （ModerationText 用换行拼接多条消息）。
func squashText(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r':
			sb.WriteByte(0)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// moderationTextForms 一段文本的三种匹配形式（每次请求只算一次）
type moderationTextForms struct {
	low    string
	squash string
	leet   string
}

func newTextForms(text string) moderationTextForms {
	low := strings.ToLower(text)
	return moderationTextForms{
		low:    low,
		squash: squashText(low),
		leet:   squashText(leetText(low)),
	}
}

// matchTerm 一条特征串是否命中
//
// 中文：原文或压平形式任一命中即可（压平抗插分隔符）
// 英文：优先按**词边界**在原文里找，避免 dan 命中 dangerous；
//
//	长度 ≥ 6 的串额外允许在 leet 压平形式里找（抗 b0mb、j@ilbreak），
//	这个长度门槛就是为了不让短词在压平后乱匹配。
func matchTerm(t moderationTerm, f moderationTextForms) bool {
	if t.Raw == "" {
		return false
	}
	if t.cjk {
		return strings.Contains(f.low, t.lower) || strings.Contains(f.squash, t.squash)
	}
	if containsWord(f.low, t.lower) {
		return true
	}
	if len(t.lower) >= 6 && strings.Contains(f.leet, t.leet) {
		return true
	}
	return false
}

// containsWord 子串匹配且两侧不能紧邻字母数字（英文词边界）
func containsWord(hay, needle string) bool {
	if needle == "" {
		return false
	}
	from := 0
	for {
		i := strings.Index(hay[from:], needle)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(needle)
		okL := i == 0 || !isWordByte(hay[i-1])
		okR := end == len(hay) || !isWordByte(hay[end])
		if okL && okR {
			return true
		}
		from = i + 1
		if from >= len(hay) {
			return false
		}
	}
}

// isWordByte ASCII 字母数字（UTF-8 多字节的高位字节 >0x7f，不算词字符）
func isWordByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
