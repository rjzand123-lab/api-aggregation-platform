// 豆包请求构造入口（从 doubao_body.go 拆出）。
//
// 本文件只做三件事：凭据校验、压平 prompt、量字节上限。
// 具体 body 组装见 doubao_body_option.go，压平见 doubao_body_prompt.go，
// 模型档位映射见 doubao_body_model.go。
package app

import (
	"fmt"
	"strings"
)

// DoubaoBuildRequest 构造豆包对话请求
//
// stream 参数不参与 body：豆包上游**恒为流式帧**，非流式由
// response_normalize 的 SSE 聚合兜底（见 doubao_stream.go）。
func DoubaoBuildRequest(src map[string]any, cred *DoubaoCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if cred == nil {
		return nil, fmt.Errorf("豆包渠道凭据不可用：缺少浏览器登录 cookie，请重新扫码或粘贴 Cookie 头")
	}
	model := strings.TrimSpace(strOf(body, "model"))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}

	prompt := doubaoFlattenMessages(asSlice(body["messages"]))
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("豆包渠道：请求里没有可发送的文本内容（该协议只支持文本输入）")
	}

	raw, err := encodeJSON(doubaoBuildBody(model, prompt, body))
	if err != nil {
		return nil, err
	}
	// 硬上限 262144 UTF-8 字节。必须本地先量：超限时上游回 710020202，
	// 与「会话失效」同一个码，事后无法区分是哪一种。
	if len(raw) > DoubaoMaxBodyBytes {
		return nil, fmt.Errorf("豆包渠道：请求体 %d 字节，超过上游上限 %d 字节（约 %d 个汉字），请精简上下文",
			len(raw), DoubaoMaxBodyBytes, DoubaoMaxBodyBytes/3)
	}

	headers := doubaoHeaders(cred)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: doubaoBuildURL(cred), Headers: headers, Payload: raw}, nil
}
