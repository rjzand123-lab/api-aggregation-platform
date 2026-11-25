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

// GeminiCatalogModels 静态模型表（顺序与参考实现一致，首项为缺省模型）
//
// 上游没有可用的模型列表接口（Code Assist 是私有平面），参考实现也是硬编码。
// 所有模型均为多模态文本模型，可接受图片输入，故 vision=true（与上游能力一致）。
func GeminiCatalogModels() []map[string]any {
	rows := [][2]string{
		{"gemini-3-flash-preview", "Gemini 3 Flash 预览版（参考实现的缺省模型）"},
		{"gemini-2.5-flash", "Gemini 2.5 Flash（稳定，低延迟）"},
		{"gemini-2.5-flash-lite", "Gemini 2.5 Flash Lite（最省额度）"},
		{"gemini-2.5-pro", "Gemini 2.5 Pro"},
		{"gemini-3-pro-preview", "Gemini 3 Pro 预览版"},
		{"gemini-3.1-pro-preview", "Gemini 3.1 Pro 预览版"},
		{"gemini-3.1-flash-lite-preview", "Gemini 3.1 Flash Lite 预览版"},
		{"gemini-3.5-flash", "Gemini 3.5 Flash"},
		{"gemini-3.6-flash", "Gemini 3.6 Flash"},
		{"gemini-3.7-flash", "Gemini 3.7 Flash"},
		{"gemini-3.8-flash", "Gemini 3.8 Flash"},
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{"id": r[0], "name": r[0], "note": r[1], "vision": true})
	}
	return out
}

// GeminiProbeModels 「从 API 获取模型」入口
//
// 先续期 + 项目发现（真实连通性校验），再返回静态目录。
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
	models := GeminiCatalogModels()
	return IFlowProbeResult{OK: true, Models: models, URL: url, Count: len(models), Source: "static"}
}
