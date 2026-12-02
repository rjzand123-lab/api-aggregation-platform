// 复读熔断的入口与密钥开关判定。
//
// 文件职责（2026-12-02 重组后）：
//
//	repetition.go         本文件——密钥开关判定（RepDetectEnabled）
//	repetition_run.go     核心算法：数「连续重复多长」
//	repetition_detect.go  双通道检测器（正文 + 思维链）与客户端文案
//	repetition_config.go  后台可调参数
//
// ## 背景：这个开关为什么存在
//
// 某些上游模型会莫名陷入输出死循环（尤其小模型/量化模型），在用户完全
// 不知情的情况下反复吐同样的内容，直到 max_tokens 耗尽。网关是透传的，
// 拦不住模型生成，但可以在流式转发时实时检测并中止，避免白烧上游额度。
//
// ## 2026-12-02 的两处修正
//
// ① **判据换掉**。旧判据「同一单元重复 N 次（默认 6 次）」对短单元过于
// 敏感，Markdown 表格分隔行、分隔线、ASCII 边框全被误砍（实测 12 个典型
// 输出里 8 个合法结构被误判）。新判据数「连续重复覆盖的字符总长度」，
// 正常输出恒为 0、死循环迅速累积到几百字符，两者没有灰色地带。
// 详见 repetition_run.go 文件头。
//
// ② **思维链纳入检测**。旧实现只读 delta.content，reasoning_content 一个
// 字都不看，于是「思维链里反复输出『好，这么做。』直到预算烧光」这类真实
// 故障完全拦不住。现在两条通道各自独立检测，任一命中即中止。
// 详见 repetition_detect.go 文件头。
//
// ## 开关仍然是密钥级、默认关闭
//
// 为什么默认关闭：判据再准，误伤也无法归零（某些合法输出确实会长时间
// 重复，比如输出超长重复结构的测试数据）。所以只给明确需要的密钥开启，
// 由密钥所有者在自己的场景里权衡。
package app

// RepDetectEnabled 该密钥是否开启了复读熔断
//
// 默认关闭：未设置或非 "1" 一律视为关闭。
func RepDetectEnabled(key map[string]any) bool {
	if key == nil {
		return false
	}
	return intOf(key, "rep_detect") == 1
}

// runesEqual 逐字符比较（避免 string() 转换开销）
func runesEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
