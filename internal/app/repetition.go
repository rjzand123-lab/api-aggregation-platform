// 流式输出复读机检测与截断（degenerate repetition）
//
// 对应 PHP common/proxy-repetition.php。
//
// 背景：某些模型（尤其小模型/快速模型）在特定提示词下会陷入输出死循环，
// 不断重复同一短句（"你好你好你好……"），直到 max_tokens 耗尽或超时。
// 网关是透传的，拦不住模型生成，但可以在流式转发时实时检测并截断，
// 让客户端正常结束，避免白烧上游额度与带宽。
//
// 开关是**密钥级**的（client_keys.rep_detect），默认关闭：
// 误伤面不小——Markdown 表格、代码块、分隔线都会产生合法的重复结构，
// 所以只给明确需要的密钥开启。
//
// 检测原理：维护最近 N 个字符的滚动窗口，对每个候选单元长度 L，
// 取窗口末尾 L 个字符作为单元，向前数连续重复次数，达到阈值即判定复读。
package app

import (
	"encoding/json"
	"strings"
)

// 默认值（后台 settings 未配置时使用）
//
// 这四项原本是编译期常量，改任何一个都要重新编译部署。
// 现在改为运行时从 settings 读取（见 RepetitionConfig），后台可随时调整：
//
//	rep_window        滚动窗口字符数       默认 400
//	rep_unit_min      候选单元最短长度     默认 2
//	rep_unit_max      候选单元最长长度     默认 40
//	rep_trigger       连续重复次数阈值     默认 6
const (
	// RepetitionWindow 滚动窗口保留的最大字符数（只检测最近这段输出）
	RepetitionWindow = 400
	// RepetitionUnitMin 候选重复单元的最小长度（字符）
	RepetitionUnitMin = 2
	// RepetitionUnitMax 候选重复单元的最大长度（字符）
	RepetitionUnitMax = 40
	// RepetitionTrigger 同一短句连续重复达到该次数即判定复读
	RepetitionTrigger = 6
)

// RepetitionDetector 复读检测器
//
// 非并发安全：一个流式请求一个实例。
type RepetitionDetector struct {
	buf     []rune // 滚动窗口（按字符，不按字节，中文不会被切坏）
	stopped bool
	cfg     RepetitionConfig // 可调参数（后台 settings 驱动，见 repetition_config.go）
}

// NewRepetitionDetector 创建检测器
//
// cfg 来自后台设置（App.RepetitionConfig）。传零值会回落到默认参数，
// 这样调用方即使漏传也不会让检测彻底失效。
func NewRepetitionDetector(cfg RepetitionConfig) *RepetitionDetector {
	if cfg.Window <= 0 || cfg.Trigger <= 0 {
		cfg = DefaultRepetitionConfig()
	}
	return &RepetitionDetector{cfg: cfg}
}

// Stopped 是否已判定复读（调用方据此停止转发）
func (d *RepetitionDetector) Stopped() bool { return d.stopped }

// Feed 喂入一段文本增量；返回 true 表示本次增量触发了复读截断
func (d *RepetitionDetector) Feed(text string) bool {
	if d.stopped {
		return true
	}
	if text == "" {
		return false
	}
	d.buf = append(d.buf, []rune(text)...)
	// 只保留窗口内字符，避免无限增长
	if len(d.buf) > d.cfg.Window {
		d.buf = d.buf[len(d.buf)-d.cfg.Window:]
	}
	if DetectRepetitionWith(string(d.buf), d.cfg) {
		d.stopped = true
		return true
	}
	return false
}

// DetectRepetition 用默认参数检测（保留给不关心配置的调用方）
func DetectRepetition(window string) bool {
	return DetectRepetitionWith(window, DefaultRepetitionConfig())
}

// DetectRepetitionWith 用指定参数检测窗口末尾是否由某个短句连续重复构成
//
// 对每个候选单元长度 L，取末尾 L 个字符作为单元，向前数连续重复次数，
// 达到 cfg.Trigger 即判定复读。
func DetectRepetitionWith(window string, cfg RepetitionConfig) bool {
	if cfg.Window <= 0 || cfg.Trigger <= 0 {
		cfg = DefaultRepetitionConfig()
	}
	r := []rune(window)
	n := len(r)
	if n < cfg.UnitMin*cfg.Trigger {
		return false
	}
	for L := cfg.UnitMin; L <= cfg.UnitMax; L++ {
		if L*cfg.Trigger > n {
			break
		}
		unit := r[n-L:]
		// 从末尾向前数连续重复次数
		count := 1
		pos := n - L
		for pos >= L {
			prev := r[pos-L : pos]
			if !runesEqual(prev, unit) {
				break
			}
			count++
			pos -= L
		}
		if count >= cfg.Trigger {
			return true
		}
	}
	return false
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

// StreamTextDelta 从 chat SSE 文本里提取正文增量（choices[0].delta.content）
//
// 只关心模型吐出的正文：reasoning_content 不算——思考内容本来就可能高度重复
// （"让我想想……让我想想……"），把它算进复读判定会误伤思考型模型。
//
// 输入可以是多帧拼在一起的文本（一次 chunk 里可能有多帧）。
func StreamTextDelta(chunk string) string {
	var out strings.Builder
	for _, line := range strings.Split(chunk, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" || data == "[DONE]" {
			continue
		}
		var j map[string]any
		if json.Unmarshal([]byte(data), &j) != nil {
			continue
		}
		ch := firstChoice(j)
		if ch == nil {
			continue
		}
		delta, ok := ch["delta"].(map[string]any)
		if !ok {
			continue
		}
		if c, ok := delta["content"].(string); ok && c != "" {
			out.WriteString(c)
		}
	}
	return out.String()
}

// RepDetectEnabled 该密钥是否开启了复读熔断
//
// 默认关闭：未设置或非 "1" 一律视为关闭。
func RepDetectEnabled(key map[string]any) bool {
	if key == nil {
		return false
	}
	return intOf(key, "rep_detect") == 1
}
