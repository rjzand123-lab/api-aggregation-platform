// 本文件由 geminicli.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"fmt"
	"strings"
)

// GeminiBuildRequest 构造 Code Assist 请求
func GeminiBuildRequest(src map[string]any, c *GeminiCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	model := strings.TrimSpace(strOf(body, "model"))
	project := strings.TrimSpace(c.ProjectID)
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	if project == "" {
		return nil, fmt.Errorf("Gemini CLI 渠道缺少项目号：loadCodeAssist 未能发现 cloudaicompanionProject")
	}
	msgs, _ := body["messages"].([]any)
	conv := GeminiMessagesToContents(msgs)
	if len(conv.Contents) == 0 {
		return nil, fmt.Errorf("Gemini CLI 渠道请求缺少可用消息内容")
	}
	request := map[string]any{"contents": conv.Contents}
	if conv.SystemInstruction != nil {
		request["systemInstruction"] = conv.SystemInstruction
	}
	if cfg := geminicliGenerationConfig(body); len(cfg) > 0 {
		request["generationConfig"] = cfg
	}
	if tools := GeminiToolDeclarations(body["tools"]); tools != nil {
		request["tools"] = tools
	}
	raw, err := encodeJSON(map[string]any{"model": model, "project": project, "request": request})
	if err != nil {
		return nil, err
	}
	headers := geminicliAPIHeaders(c, model)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: geminicliEndpoint(src, stream), Headers: headers, Payload: raw}, nil
}

// GeminiPrepareRequest 反代分派入口：解析凭据（必要时续期）→ 发现项目号 → 构造请求
func (a *App) GeminiPrepareRequest(src map[string]any, plainKey string, body map[string]any, stream bool) (*UpstreamRequest, error) {
	keyID := intOf(src, "_key_id")
	c := a.GeminiResolveCredential(plainKey, keyID)
	if c == nil || c.AccessToken == "" {
		return nil, fmt.Errorf("Gemini CLI 渠道凭据不可用：缺少 access_token，请重新粘贴 oauth_creds.json")
	}
	project, errMsg := a.GeminiEnsureProject(c, keyID)
	if errMsg != "" {
		return nil, fmt.Errorf("Gemini CLI 渠道%s", errMsg)
	}
	c.ProjectID = project
	return GeminiBuildRequest(src, c, body, stream)
}

// ---------------------------------------------------------------- 模型目录

// GeminiProbeModels 「从 API 获取模型」入口
//
// Code Assist 是私有平面，不提供模型列表接口；这里只做真实连通性校验
// （续期 + 项目发现），不返回任何内置假名单。
func (a *App) GeminiProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	url := GeminiCodeAssist + "/" + GeminiAPIVersion + ":loadCodeAssist"
	c := a.GeminiResolveCredential(key, keyID)
	if c == nil {
		return IFlowProbeResult{URL: url, Error: "凭据无法解析：请粘贴 ~/.gemini/oauth_creds.json 的完整内容" +
			"（需含 access_token / refresh_token）"}
	}
	if _, errMsg := a.GeminiEnsureProject(c, keyID); errMsg != "" {
		return IFlowProbeResult{URL: url, Error: errMsg}
	}
	return IFlowProbeResult{URL: url, Count: 0,
		Error: "Gemini Code Assist 不提供模型目录接口，请在上方手动填写可用模型名"}
}
