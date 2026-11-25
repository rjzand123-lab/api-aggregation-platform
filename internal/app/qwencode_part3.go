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

// QwenCatalogModels 固定模型表
//
// 上游没有 /models 接口给 OAuth 凭据，官方 CLI 也是把模型写死在
// QWEN_OAUTH_MODELS 里，故这里不联网。
func QwenCatalogModels() []map[string]any {
	return []map[string]any{
		{"id": "coder-model", "name": "coder-model", "vision": true, "reasoning": false,
			"note": "Qwen Code 默认编码模型（官方目录里同时标注了视觉能力）"},
		{"id": "vision-model", "name": "vision-model", "vision": true, "reasoning": false,
			"note": "视觉理解（图片输入）"},
		{"id": "qwen3-coder-plus", "name": "qwen3-coder-plus", "vision": false, "reasoning": false,
			"note": "通义千问 3 编码增强版"},
		{"id": "qwen3-coder-flash", "name": "qwen3-coder-flash", "vision": false, "reasoning": false,
			"note": "通义千问 3 编码轻量版（低延迟）"},
	}
}

// QwenProbeModels 「从 API 获取模型」入口
//
// 目录静态，但仍校验凭据：凭据坏了要立刻在后台报错，而不是等转发时 401。
func (a *App) QwenProbeModels(src map[string]any, key string, keyID int) IFlowProbeResult {
	base := strings.TrimSpace(strOf(src, "base_url"))
	if base == "" {
		base = QwenDefaultChatURL()
	}
	c := a.QwenResolveCredential(key, keyID)
	if c == nil || c.AccessToken == "" {
		return IFlowProbeResult{URL: base, Error: "凭据无法解析（缺少 accessToken），请重新做设备码登录"}
	}
	models := QwenCatalogModels()
	return IFlowProbeResult{OK: true, Models: models, URL: base, Count: len(models), Source: "static"}
}

// ---------------------------------------------------------------- 设备码登录

// qwenVerifierKey settings 键：device_code 只出现在哈希里，不落明文键名
//
// 必须用 sha1（与 PHP common/qwencode-device.php 一致）：
//   - settings.skey 是 varchar(64)，sha256 的十六进制串有 64 字符，
//     加上前缀 9 字符共 73 字符会被 MySQL 截断/报错，导致 verifier 根本存不进去
//   - 用 sha1 还保证 PHP↔Go 切换时未过期的一次性 verifier 仍能复用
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
