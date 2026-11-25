// 本文件由 probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ProbeModels 获取上游模型列表（同时解析能力）
//
// 只信上游权威字段：supported_features（reasoning/tools/json_mode）与
// input_modalities（含 image = 视觉），绝不按模型名猜测。
func (a *App) ProbeModels(src map[string]any) ProbeResult {
	// 反代协议先分派：它们各有专属目录来源，一律去打 /models 会 404
	if res, handled := a.probeRelayModels(src); handled {
		// 统一收口：反代分支无论走哪条路径，只要探测结果带能力字段，
		// 就在这里自动落库（2026-11-24）。
		//
		// 为什么放在这里而不是每个 case 里各写一遍：反代协议有 8 个分支，
		// 逐个写容易漏（此前 workbuddy/trae 就是各自写、其它协议完全没接）。
		// 放在统一出口，新增协议只要返回 Caps 就自动生效。
		a.autoFillFromProbeResult(src, res)
		return res
	}

	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}
	}
	base := strings.TrimRight(strOf(src, "base_url"), "/")
	// 把 /chat/completions 或 /responses 换成 /models
	mURL := base
	for _, suffix := range []string{"/chat/completions", "/responses"} {
		if strings.HasSuffix(mURL, suffix) {
			mURL = strings.TrimSuffix(mURL, suffix)
			break
		}
	}
	if !strings.HasSuffix(mURL, "/models") {
		mURL = strings.TrimRight(mURL, "/") + "/models"
	}

	headers := []HeaderKV{
		{"Accept", "application/json"},
		{"Authorization", "Bearer " + key},
	}
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	res := a.probeHTTP(http.MethodGet, mURL, headers, nil, 20*time.Second)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error(), URL: mURL}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		msg := fmt.Sprintf("上游 HTTP %d", res.HTTP)
		if res.HTTP >= 300 && res.HTTP < 400 && res.Location != "" {
			msg += "（要求跳转到 " + res.Location + "）"
		}
		return ProbeResult{Message: msg, URL: mURL}
	}
	var j struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(res.Body, &j); err != nil {
		return ProbeResult{Message: "响应无 data 数组", URL: mURL}
	}
	models := make([]string, 0, len(j.Data))
	caps := map[string]ModelCaps{}
	for _, m := range j.Data {
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		models = append(models, id)
		// 用通用解析器：兼容 OpenRouter 风格 / 聚合器风格 / 顶层布尔三种声明格式
		// （旧实现只认 supported_features + input_modalities 一种，其余全丢）。
		decl := ParseModelDecl(m)
		caps[id] = ModelCaps{
			Reasoning: boolVal(decl.Reasoning),
			Tools:     boolVal(decl.Tools),
			JSONMode:  boolVal(decl.JSONMode),
			Vision:    boolVal(decl.Vision),
			// 长度信息一并带上（2026-11-24）：上游声明了就用于自动填
			// model_meta，省掉管理员手工录入；未声明则为 0，调用方跳过。
			ContextLength:   decl.ContextLength,
			MaxOutputLength: decl.MaxOutputLength,
		}
		// 自动落库上下文窗口 / 最大输出（仅在管理员还没手工配过时）
		//
		// 为什么只写「未配置」的：管理员手工填的值可能来自实测（比如某个
		// 上游声明 128k 但实际只收 32k），不能被声明值覆盖掉。
		if decl.ContextLength > 0 || decl.MaxOutputLength > 0 {
			a.AutoFillModelLength(intOf(src, "id"), id, decl.ContextLength, decl.MaxOutputLength)
		}
		// 声明里若带思考字段形态线索，直接记下来——省掉一次行为探测。
		if cap, ok := ThinkCapabilityFromDecl(decl); ok {
			a.SaveThinkCapability(intOf(src, "id"), id, cap)
		}
	}
	return ProbeResult{OK: true, Models: models, Caps: caps, URL: mURL}
}

// ProbeSpeed 单模型测速（写 model_meta.speed_ms）
func (a *App) ProbeSpeed(src map[string]any, model string) ProbeResult {
	key := a.probeKey(src)
	if key == "" {
		return ProbeResult{Message: "该源没有可用的上游密钥"}
	}
	up, err := a.BuildRequest(src, key, map[string]any{
		"model":      SourceMapModel(src, model),
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		"max_tokens": 16,
	}, false)
	if err != nil {
		return ProbeResult{Message: err.Error()}
	}
	res := a.ForwardOnce(src, up, false)
	if res.Err != nil {
		return ProbeResult{Message: res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return ProbeResult{Message: fmt.Sprintf("上游 HTTP %d", res.HTTP)}
	}
	return ProbeResult{OK: true, MS: int(res.Duration.Milliseconds())}
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// toStringList 任意值 → []string（字符串或字符串数组都接受）
func toStringList(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	}
	return nil
}
