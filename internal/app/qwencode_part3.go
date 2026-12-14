// 本文件由 qwencode.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// qwenUpstreamHeaders 上游请求头（不含源自定义头）
func qwenUpstreamHeaders(c *QwenCredential, stream bool) []HeaderKV {
	accept := "application/json"
	if stream {
		accept = "text/event-stream"
	}
	ua := qwenUserAgent()
	return []HeaderKV{
		{"Authorization", "Bearer " + c.AccessToken},
		{"Content-Type", "application/json"},
		{"Accept", accept},
		{"Cache-Control", "no-cache"},
		{"Accept-Encoding", "identity"},
		{"User-Agent", ua},
		{"X-DashScope-CacheControl", "enable"},
		{"X-DashScope-UserAgent", ua},
		{"X-DashScope-AuthType", "qwen-oauth"},
	}
}

// qwenPrepareBody 请求体透传：只按调用方语义对齐 stream 标记，
// 其余字段（tools/temperature/…）原样保留。
func qwenPrepareBody(body map[string]any, stream bool) map[string]any {
	if stream {
		body["stream"] = true
	} else if _, ok := body["stream"]; ok {
		body["stream"] = false
	}
	return body
}

// QwenBuildRequest 构造 Qwen Code 对话请求
func QwenBuildRequest(src map[string]any, c *QwenCredential, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if c == nil || strings.TrimSpace(c.AccessToken) == "" {
		return nil, fmt.Errorf("Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
	}
	if strings.TrimSpace(strOf(body, "model")) == "" {
		return nil, fmt.Errorf("缺少模型名")
	}
	raw, err := encodeJSON(qwenPrepareBody(copyMap(body), stream))
	if err != nil {
		return nil, err
	}
	headers := qwenUpstreamHeaders(c, stream)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	return &UpstreamRequest{URL: qwenEndpoint(src, c), Headers: headers, Payload: raw}, nil
}

// QwenProbeModels 「从 API 获取模型」入口
//
// Qwen Code 的 OAuth 凭据上游没有官方 /models 目录接口，但后台允许配置
// OpenAI 兼容的 base_url：那种上游通常有 /models。因此先真去问一次，
// 拿到就用真实目录；拿不到如实报错，绝不内置假名单。
func (a *App) QwenProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base == "" {
		base = QwenDefaultChatURL()
	}
	c := a.QwenResolveCredential(key, keyID)
	if c == nil || c.AccessToken == "" {
		return IFlowProbeResult{URL: base, Error: "凭据无法解析（缺少 accessToken），请重新做设备码登录"}
	}
	modelsURL := base + "/models"
	if r, ok := a.qwenRemoteModels(modelsURL, c); ok {
		return r
	}
	return IFlowProbeResult{URL: modelsURL, Count: 0,
		Error: "上游没有返回模型目录（" + modelsURL + "）；请在上方手动填写可用模型名"}
}

// qwenRemoteModels 试问上游 /models（OpenAI 兼容形状：data[].id）
//
// 只有 2xx 且能解析出非空 data[] 才算成功；其余（404/401/形状不符）一律返回
// ok=false，由调用方如实报错——不拿内置表冒充。
func (a *App) qwenRemoteModels(modelsURL string, c *QwenCredential) (IFlowProbeResult, bool) {
	res := a.probeHTTP("GET", modelsURL, []HeaderKV{
		{"Authorization", "Bearer " + c.AccessToken},
		{"Accept", "application/json"},
		{"User-Agent", "QwenCode/" + QwenClientVersion},
	}, nil, 15*time.Second)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		return IFlowProbeResult{}, false
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil || j == nil {
		return IFlowProbeResult{}, false
	}
	data, _ := j["data"].([]any)
	models := make([]map[string]any, 0, len(data))
	for _, raw := range data {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(strOf(m, "id"))
		if id == "" {
			continue
		}
		models = append(models, map[string]any{"id": id, "name": id})
	}
	if len(models) == 0 {
		return IFlowProbeResult{}, false
	}
	return IFlowProbeResult{OK: true, Models: models, URL: modelsURL, Count: len(models), Source: "upstream"}, true
}

// ---------------------------------------------------------------- 设备码登录

// qwenVerifierKey settings 键：device_code 只出现在哈希里，不落明文键名。
// 必须用 sha1（与 PHP 一致）：skey 是 varchar(64)，sha256 加前缀会超长被截断；
// 用 sha1 还保证 PHP↔Go 切换时未过期的一次性 verifier 仍能复用。
func qwenVerifierKey(deviceCode string) string {
	sum := sha1.Sum([]byte(deviceCode))
	return "qwen_dev_" + hex.EncodeToString(sum[:])
}

// qwenSaveVerifier 暂存 code_verifier（10 分钟）
//
// 写失败必须让调用方知道：verifier 存不进去，后面的轮询就必然报「设备码已过期」，
// 管理员会以为是自己没及时授权，实际是写库失败。
func (a *App) qwenSaveVerifier(deviceCode, verifier string) error {
	err := a.SettingPut(qwenVerifierKey(deviceCode),
		fmt.Sprintf(`{"v":%q,"e":%d}`, verifier, time.Now().Unix()+QwenVerifierTTL))
	a.qwenPruneVerifiers()
	return err
}

// qwenPruneVerifiers 清理过期的 verifier 映射（只扫本前缀，最多 200 行）
func (a *App) qwenPruneVerifiers() {
	rows, err := a.DB.Query("SELECT skey, svalue FROM settings WHERE LEFT(skey, 9) = 'qwen_dev_' LIMIT 200")
	if err != nil {
		return
	}
	now := time.Now().Unix()
	for _, row := range rows {
		var j struct {
			V string `json:"v"`
			E int64  `json:"e"`
		}
		ok := json.Unmarshal([]byte(strOf(row, "svalue")), &j) == nil
		if !ok || j.E < now {
			a.DB.Exec("DELETE FROM settings WHERE skey = ?", strOf(row, "skey"))
		}
	}
}

// qwenTakeVerifier 取出 code_verifier；不存在/已过期返回空串（轮询是重复动作，不删除）
func (a *App) qwenTakeVerifier(deviceCode string) string {
	raw := a.SettingGet(qwenVerifierKey(deviceCode), "")
	var j struct {
		V string `json:"v"`
		E int64  `json:"e"`
	}
	if json.Unmarshal([]byte(raw), &j) != nil || j.E < time.Now().Unix() {
		return ""
	}
	return j.V
}

// qwenForgetVerifier 删除映射（授权成功 / 设备码作废后）
func (a *App) qwenForgetVerifier(deviceCode string) {
	a.DB.Exec("DELETE FROM settings WHERE skey = ?", qwenVerifierKey(deviceCode))
}
