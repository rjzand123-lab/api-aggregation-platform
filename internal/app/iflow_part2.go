// 本文件由 iflow.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// IFlowBuildRequest 构造 iFlow 对话请求
func IFlowBuildRequest(src map[string]any, cred *IFlowCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if cred == nil || !iflowKeyOK(cred.APIKey) {
		return nil, fmt.Errorf("iFlow 渠道凭据不可用：缺少有效 API Key，请在后台重新填写")
	}
	if strings.TrimSpace(strOf(body, "model")) == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	raw, err := encodeJSON(iflowPrepareBody(copyMap(body), stream))
	if err != nil {
		return nil, err
	}
	headers := iflowUpstreamHeaders(cred.APIKey, stream)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: iflowEndpoint(src), Headers: headers, Payload: raw}, nil
}

// IFlowCatalogModel 静态目录条目
type IFlowCatalogModel struct {
	ID        string
	Name      string
	Vision    bool
	Reasoning bool
	Note      string
}

// IFlowCatalogModels 固定模型表（iFlow 没有给 API Key 的稳定 /models 目录）
//
// 能力标注只按模型自身公开定位，不按名称臆测。
func IFlowCatalogModels() []IFlowCatalogModel {
	return []IFlowCatalogModel{
		{"iflow-rome-30ba3b", "iflow-rome-30ba3b", false, false, "iFlow 自有 Rome 模型（默认目录项，能力未实测）"},
		{"qwen3-coder-plus", "qwen3-coder-plus", false, false, "通义千问 3 编码增强版"},
		{"qwen3-max", "qwen3-max", false, true, "通义千问 3 旗舰，支持思考模式（字段待实测）"},
		{"qwen3-vl-plus", "qwen3-vl-plus", true, false, "通义千问 3 视觉增强版（图片输入）"},
		{"glm-4.6", "glm-4.6", false, true, "智谱 GLM-4.6；报告提示需注入 thinking 参数（TODO）"},
		{"deepseek-r1", "deepseek-r1", false, true, "DeepSeek R1 推理模型；报告提示需注入 thinking 参数（TODO）"},
	}
}

// IFlowProbeResult 目录探测结果
type IFlowProbeResult struct {
	OK     bool
	Models []map[string]any
	URL    string
	Error  string
	Count  int
	Source string // static / upstream
}

// iflowStaticResult 静态目录结果（source=static：明确告诉后台这不是上游权威列表）
func iflowStaticResult(note string) IFlowProbeResult {
	models := IFlowCatalogModels()
	out := make([]map[string]any, 0, len(models))
	for _, m := range models {
		out = append(out, map[string]any{
			"id": m.ID, "name": m.Name, "vision": m.Vision,
			"reasoning": m.Reasoning, "note": m.Note,
		})
	}
	return IFlowProbeResult{OK: true, Models: out, URL: IFlowModelsURL, Error: note, Count: len(out), Source: "static"}
}

// IFlowProbeModels 「从 API 获取模型」入口：不联网，只校验凭据。
//
// 仍校验凭据：Key 坏了要立刻在后台报错，而不是等转发时 401。
func IFlowProbeModels(src map[string]any, key string) IFlowProbeResult {
	base := strings.TrimSpace(strOf(src, "base_url"))
	url := IFlowDefaultChatURL
	if base != "" {
		url = base
	}
	if IFlowParseCredential(key) == nil {
		return IFlowProbeResult{
			URL: url, Source: "static", Count: 0,
			Error: "凭据无法解析：请填写 iFlow API Key（裸 Key 或 {\"apiKey\":\"...\"} JSON）",
		}
	}
	res := iflowStaticResult("")
	res.URL = url
	return res
}

// iflowUpstreamError 提取上游错误文案
func iflowUpstreamError(body string, http int) string {
	var j map[string]any
	msg := ""
	if err := json.Unmarshal([]byte(body), &j); err == nil && j != nil {
		if e, ok := j["error"].(map[string]any); ok {
			msg = strOf(e, "message")
		} else if e, ok := j["error"].(string); ok {
			msg = e
		}
		if msg == "" {
			msg = strOf(j, "message")
		}
	}
	if msg == "" {
		trim := strings.TrimSpace(body)
		if trim == "" {
			msg = "上游返回空响应"
		} else {
			msg = truncateString(trim, 200)
		}
	}
	return "iFlow 校验失败（HTTP " + strconv.Itoa(http) + "）：" + msg
}

// iflowNormalizeRemote 归一上游 data[]：只认 id，视觉只信 input_modalities（不按模型名猜）
func iflowNormalizeRemote(list []any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, raw := range list {
		id := ""
		vision := false
		switch m := raw.(type) {
		case map[string]any:
			id = strings.TrimSpace(strOf(m, "id"))
			if mods, ok := m["input_modalities"].([]any); ok {
				for _, v := range mods {
					if s, ok := v.(string); ok && s == "image" {
						vision = true
					}
				}
			}
		case string:
			id = strings.TrimSpace(m)
		}
		if id == "" {
			continue
		}
		out = append(out, map[string]any{"id": id, "name": id, "vision": vision})
	}
	return out
}

// iflowRemotePayload 解析 /v1/models 响应。
//
// 实测上游错误信封是 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}，
// 因此 2xx 也必须先识别信封，否则会把坏 Key 当成成功。
// 返回 (models, errMsg, fallback)
func iflowRemotePayload(raw string) ([]map[string]any, string, bool) {
	var j map[string]any
	if err := json.Unmarshal([]byte(raw), &j); err != nil || j == nil {
		return nil, "上游 /v1/models 响应不是标准 data[]，已回退固定模型列表", true
	}
	if _, hasStatus := j["status"]; hasStatus {
		if _, hasData := j["data"]; !hasData {
			if _, hasMsg := j["msg"]; hasMsg {
				return nil, "iFlow 校验失败（status=" + strOf(j, "status") + "）：" + strOf(j, "msg"), false
			}
		}
	}
	list, ok := j["data"].([]any)
	if !ok {
		return nil, "上游 /v1/models 响应不是标准 data[]，已回退固定模型列表", true
	}
	models := iflowNormalizeRemote(list)
	if len(models) == 0 {
		return nil, "上游 /v1/models 未返回任何模型，已回退固定模型列表", true
	}
	return models, "", false
}
