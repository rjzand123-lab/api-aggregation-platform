// Responses 内容块 → chat 内容（文本 / 多模态分片），以及「转换不了」的显式上报。
//
// 从 responses.go 拆出（原文件的 responsesContentText 只认 part.text）。
//
// ## 修的是什么（审查 06 🟡1）
//
// 改造前 responsesContentText 只读 part["text"]，input_image / input_file /
// refusal 三类块**直接跳过**，没有任何日志或标记：
//
//	· 客户端按 Responses 协议发带图请求，上游只收到文字（模型「看不见图」），
//	  200 正常回话；
//	· 计费按实际（缩水的）prompt tokens 算 —— 用户拿到错答案且无法从响应
//	  里发现，平台照收钱。
//
// 现在的口径：
//   - input_image → chat 的 {"type":"image_url"} 分片（转成上游能吃的形态，
//     源是否支持视觉由上游/能力筛选决定，不再由这里静默丢弃）；
//   - input_file / 其它未知块 → **不出转换结果**，由调用方在入口明确拒绝
//     （见 ResponsesUnsupportedParts 与 chat_preflight.go 的 400）；
//   - refusal → 当文本回填（它是模型产出过的话，丢了同样是静默降级）。
package app

import "strings"

// responsesTextPartTypes 按文本处理的内容块类型
//
// 空的 type 也算文本：部分 SDK 会把 {"text": "..."} 直接塞进 content 数组。
var responsesTextPartTypes = map[string]bool{
	"": true, "input_text": true, "output_text": true, "text": true, "summary_text": true,
}

// responsesContentValue 把 Responses 消息的 content 归一成 chat 能吃的形态
//
// 返回：
//   - value：string（纯文本，保持改造前的形状，不改变既有上游行为）或
//     []any（含图片时的 chat content 分片）
//   - unsupported：无法转换的块类型（去重），调用方据此拒绝请求
func responsesContentValue(content any) (any, []string) {
	switch c := content.(type) {
	case string:
		return c, nil
	case []any:
		texts := make([]string, 0, len(c))
		parts := make([]any, 0, len(c))
		var unsupported []string
		hasImage := false
		addText := func(t string) {
			if t == "" {
				return
			}
			texts = append(texts, t)
			parts = append(parts, map[string]any{"type": "text", "text": t})
		}
		for _, raw := range c {
			pm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ := lowerTrim(strOf(pm, "type"))
			switch {
			case responsesTextPartTypes[typ]:
				addText(strOf(pm, "text"))
			case typ == "refusal":
				addText(firstNonEmpty(strOf(pm, "refusal"), strOf(pm, "text")))
			case typ == "input_image" || typ == "image_url":
				url := responsesImageURL(pm)
				if url == "" {
					// 只有 file_id / 解析不出地址：无法内联，必须报不支持的块
					unsupported = appendUnique(unsupported, typ+"(file_id)")
					continue
				}
				hasImage = true
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": url},
				})
			default:
				unsupported = appendUnique(unsupported, typ)
			}
		}
		if !hasImage {
			// 纯文本：保持 string 形状（改造前就是这么发给上游的）
			return strings.Join(texts, "\n"), unsupported
		}
		return parts, unsupported
	}
	return "", nil
}

// responsesImageURL 取图片地址（Responses 的 input_image.image_url 是字符串，
// chat 的 image_url 是对象 {"url": ...}；两种都收）
func responsesImageURL(pm map[string]any) string {
	if s, ok := pm["image_url"].(string); ok {
		if u := strings.TrimSpace(s); u != "" {
			return u
		}
	}
	if m, ok := pm["image_url"].(map[string]any); ok {
		if u := strings.TrimSpace(strOf(m, "url")); u != "" {
			return u
		}
	}
	return strings.TrimSpace(strOf(pm, "url"))
}

// ResponsesUnsupportedParts 扫描 /v1/responses 请求体，列出无法转换的内容块类型
//
// 返回空表示请求可安全转换。非空时调用方必须拒绝该请求（400）：
// 绝不能「丢掉内容还照收钱」。检查发生在转换**之前**，因此不存在
// 「先静默丢、事后才报」的中间态。
func ResponsesUnsupportedParts(body map[string]any) []string {
	var out []string
	scan := func(content any) {
		_, unsupported := responsesContentValue(content)
		for _, t := range unsupported {
			out = appendUnique(out, t)
		}
	}
	switch v := body["input"].(type) {
	case map[string]any:
		if c, ok := v["content"]; ok {
			scan(c)
		}
	case []any:
		for _, item := range v {
			if it, ok := item.(map[string]any); ok {
				if c, ok := it["content"]; ok {
					scan(c)
				}
			}
		}
	}
	// 兼容误用 messages 字段的客户端（见 ResponsesToChatRequest 的分支）
	if msgs, ok := body["messages"].([]any); ok {
		for _, item := range msgs {
			if it, ok := item.(map[string]any); ok {
				if c, ok := it["content"]; ok {
					scan(c)
				}
			}
		}
	}
	return out
}

// responsesContentEmpty 转换后的 content 是否为空（空 assistant 消息要丢弃）
func responsesContentEmpty(v any) bool {
	switch c := v.(type) {
	case nil:
		return true
	case string:
		return c == ""
	case []any:
		return len(c) == 0
	}
	return false
}

// appendUnique 去重追加（保持首次出现的顺序：错误文案要稳定可读）
func appendUnique(list []string, v string) []string {
	if v == "" {
		return list
	}
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
