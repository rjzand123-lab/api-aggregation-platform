// 普通源「单密钥」可用性测试
//
// 与 probe_part2.go 的 ProbeSource 的区别：
//   ProbeSource 测的是**整个源**——内部用 probeKey(src) 取第一个可用密钥，
//   所以多密钥的源里，第 2 把 Key 是否可用它根本测不出来。
//
// 本文件按「传入哪把 Key 就测哪把」工作，供编辑弹窗里每行密钥旁的「测试」
// 按钮使用。普通源没有余额接口可查（多数上游不提供），真跑一次最小对话
// 是唯一能判断「这把 Key 还能不能用」的办法。
package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SourceKeyTestResult 单密钥测试结果
type SourceKeyTestResult struct {
	OK       bool
	Model    string
	MS       int64
	Reply    string
	Reason   string
	HTTPCode int
}

// TestSourceKey 用指定密钥与模型真实测一次对话
//
// src 用于取 base_url / 协议 / 映射规则；key 为本行输入框里的明文密钥
// （未保存的新行也能测）；model 为空时回退到源的第一个模型。
func (a *App) TestSourceKey(src map[string]any, key, model string) SourceKeyTestResult {
	res := SourceKeyTestResult{}
	key = strings.TrimSpace(key)
	if key == "" {
		res.Reason = "该行还没有填写上游密钥"
		return res
	}
	if src == nil {
		res.Reason = "源信息缺失，无法测试"
		return res
	}

	// 模型：优先用传入的（弹窗里勾选的那个），否则退回源的第一个模型
	model = strings.TrimSpace(model)
	if model == "" {
		for _, m := range jsonStrings(strOf(src, "models")) {
			if m != "*" && m != "" {
				model = m
				break
			}
		}
	}
	if model == "" {
		res.Reason = "该源没有配置模型列表：请先添加模型再测试"
		return res
	}
	res.Model = model

	body := map[string]any{
		"model":      SourceMapModel(src, model),
		"messages":   []any{map[string]any{"role": "user", "content": "你好"}},
		"max_tokens": 16,
	}
	up, err := a.BuildRequest(src, key, body, false)
	if err != nil {
		res.Reason = "构造请求失败：" + err.Error()
		return res
	}
	out := a.ForwardOnce(src, up, false)
	res.MS = int64(out.Duration.Milliseconds())
	if out.Err != nil {
		res.Reason = "请求失败：" + out.Err.Error()
		return res
	}
	res.HTTPCode = out.HTTP
	if out.HTTP < 200 || out.HTTP >= 300 {
		msg := fmt.Sprintf("上游 HTTP %d", out.HTTP)
		if d := sourceTestSnippet(out.Body); d != "" {
			msg += "：" + d
		}
		res.Reason = msg
		return res
	}

	// 解析 OpenAI 兼容响应，取出正文或工具调用
	parsed := parseJSONMap(out.Body)
	if parsed == nil {
		res.Reason = "响应不是 JSON：" + sourceTestSnippet(out.Body)
		return res
	}
	// 有的上游用 HTTP 200 + error 体表示失败
	if e, ok := parsed["error"].(map[string]any); ok {
		msg := strOf(e, "message")
		if msg == "" {
			msg = strOf(e, "type")
		}
		res.Reason = "上游返回错误：" + msg
		return res
	}
	choices, _ := parsed["choices"].([]any)
	if len(choices) == 0 {
		res.Reason = "上游没有返回任何结果"
		return res
	}
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	text := strings.TrimSpace(strOf(msg, "content"))
	hasTool := false
	if tcs, ok := msg["tool_calls"].([]any); ok && len(tcs) > 0 {
		hasTool = true
	}
	if text == "" && !hasTool {
		res.Reason = "上游返回了空内容（该 Key 可能被限流或无权使用此模型）"
		return res
	}
	res.OK = true
	if text == "" {
		text = "（模型返回了工具调用，无正文）"
	}
	res.Reply = sourceTestClip(text, 120)
	return res
}

// parseJSONMap 解析 JSON 对象，失败返回 nil
func parseJSONMap(b []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// sourceTestClip 按 rune 截断，避免切坏多字节字符
func sourceTestClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// sourceTestSnippet 错误体压成一行短串
func sourceTestSnippet(b []byte) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(string(b))), " ")
	if s == "" {
		return ""
	}
	return sourceTestClip(s, 200)
}
