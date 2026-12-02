// 流式复读检测器：同时盯正文（content）与思维链（reasoning_content）。
//
// ## 为什么必须分别检测（2026-12-02）
//
// 真实故障：思维链里反复输出「好，这么做。好，这么做。……」，一直烧到
// max_tokens 耗尽，正文一个字都没生成。用户看到的是「思考区刷了一大堆
// 同样的内容，然后回答空白」。
//
// 旧实现只读 delta.content，思维链（delta.reasoning_content）一个字都不看，
// 所以这类死循环**完全不会被拦**——开关开了也没用。实测验证：
// reasoning_content 里重复 6 次时，旧检测器收到的字符串是空的。
//
// ## 为什么两套参数分开
//
// 思维链天然比正文啰嗦：「让我想想」「好，那这样」这类口头禅在正常思考里
// 会反复出现。若与正文共用同一阈值，正常思考会被误伤。
//
// 分开之后两边的阈值都取「连续重复 300 字符」：
//   · 正常思考的连续重复实测恒为 0 字符
//   · 死循环在累计 300 字符时被抓到
// 所以两边可以用同一个数值，但**参数结构保持独立**——将来要单独放宽或
// 收紧其中一边时，不需要再改签名。
package app

import (
	"encoding/json"
	"strings"
)

// RepeatGuard 单条通道（正文 / 思维链）的流式检测器
//
// 非并发安全：一个流式请求一个实例。
type RepeatGuard struct {
	cfg    RunConfig
	buf    []rune
	hit    RepeatRun
	fired  bool
}

// NewRepeatGuard 创建检测器
//
// 零值 cfg 回落到默认参数，保证调用方漏传时检测仍然生效。
func NewRepeatGuard(cfg RunConfig) *RepeatGuard {
	if cfg.Window <= 0 || cfg.MinRun <= 0 || cfg.UnitMax <= 0 {
		cfg = DefaultRunConfig()
	}
	return &RepeatGuard{cfg: cfg}
}

// Feed 喂入一段增量文本；返回 true 表示本次增量触发了判定
//
// 已触发后不再重复检测（返回 true 保持语义一致，调用方据此停止转发）。
func (g *RepeatGuard) Feed(text string) bool {
	if g.fired {
		return true
	}
	if text == "" {
		return false
	}
	g.buf = append(g.buf, []rune(text)...)
	// 只保留窗口内字符：窗口必须远大于 MinRun，否则死循环累积不到阈值
	if len(g.buf) > g.cfg.Window {
		g.buf = g.buf[len(g.buf)-g.cfg.Window:]
	}
	run := DetectRepeatRun(string(g.buf), g.cfg)
	if run.Length >= g.cfg.MinRun {
		g.fired = true
		g.hit = run
		return true
	}
	return false
}

// Fired 是否已判定死循环
func (g *RepeatGuard) Fired() bool { return g.fired }

// Hit 命中的重复详情（未触发时为零值）
func (g *RepeatGuard) Hit() RepeatRun { return g.hit }

// ---------------------------------------------------------------- 帧解析

// StreamDelta 从 chat SSE 文本里提取正文与思维链增量
//
// 两个字段分别返回，调用方按各自的检测器喂入：
//   - content           正文（用户最终看到的回答）
//   - reasoning_content 思维链（部分上游叫 reasoning）
//
// 输入可以是多帧拼在一起的文本（一次 chunk 里可能有多帧）。
// 解析失败或没有该字段时返回空串，不做任何判定（宁可不报，不误报）。
func StreamDelta(chunk string) (content, reasoning string) {
	var c, r strings.Builder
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
		if s, ok := delta["content"].(string); ok && s != "" {
			c.WriteString(s)
		}
		// 主流是 reasoning_content；部分中转平铺成 reasoning
		if s, ok := delta["reasoning_content"].(string); ok && s != "" {
			r.WriteString(s)
		} else if s, ok := delta["reasoning"].(string); ok && s != "" {
			r.WriteString(s)
		}
	}
	return c.String(), r.String()
}

// RepetitionDetector 同时盯两条通道的复读检测器
//
// 两条通道各自独立累积、独立判定：正文死循环与思维链死循环是两件事，
// 任一命中都应立即停止转发（继续转发只会白烧上游额度）。
type RepetitionDetector struct {
	content   *RepeatGuard
	reasoning *RepeatGuard
	// which 命中通道："" 未命中 / "content" / "reasoning"
	which string
}

// NewRepetitionDetector 创建双通道检测器
func NewRepetitionDetector(cfg RunConfig) *RepetitionDetector {
	return &RepetitionDetector{
		content:   NewRepeatGuard(cfg),
		reasoning: NewRepeatGuard(cfg),
	}
}

// FeedFrame 喂入一帧原始 SSE 文本；返回 true 表示命中复读
func (d *RepetitionDetector) FeedFrame(chunk string) bool {
	if d.which != "" {
		return true
	}
	content, reasoning := StreamDelta(chunk)
	// 思维链先判：思考阶段的死循环更常见，且此时正文通常还是空的
	if reasoning != "" && d.reasoning.Feed(reasoning) {
		d.which = "reasoning"
		return true
	}
	if content != "" && d.content.Feed(content) {
		d.which = "content"
		return true
	}
	return false
}

// HitChannel 命中的通道："" / "content" / "reasoning"
func (d *RepetitionDetector) HitChannel() string { return d.which }

// HitDetail 命中通道的重复详情（未命中时为零值）
func (d *RepetitionDetector) HitDetail() RepeatRun {
	switch d.which {
	case "reasoning":
		return d.reasoning.Hit()
	case "content":
		return d.content.Hit()
	}
	return RepeatRun{}
}

// RepetitionMessage 给客户端的中文说明
//
// 要求（用户 2026-12-02）：「结束本轮回答和思考，并且返回给客户端为什么」。
// 文案必须说清三件事：发生了什么、为什么被中止、怎么办——否则用户只看到
// 半截输出，会以为是自己网络断了或者模型坏了。
func RepetitionMessage(channel string, hit RepeatRun) string {
	area := "回答内容"
	if channel == "reasoning" {
		area = "思考过程"
	}
	return "模型输出陷入循环：" + area + "连续重复了 " + itoa(hit.Length) +
		" 个字符（同一段 " + itoa(hit.Unit) + " 字符的内容重复了 " +
		itoa(hit.Times) + " 次），已被网关中止以避免继续消耗额度。" +
		"这是上游模型本次生成异常，不是你的请求有问题——请重试；" +
		"若反复出现，请换个模型或缩短上下文后再试。"
}
