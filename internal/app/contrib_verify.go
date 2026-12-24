// 贡献链路底层操作：密钥实测校验 + 源匹配 + 密钥绑定，复用 ProbeSource 的
// BuildRequest/ForwardOnce 路径（覆盖各协议签名与代理），但密钥与模型由调用方指定。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"fmt"
	"strings"
)

// ProbeWithKey 用指定密钥测试某源是否可调用（不读库存密钥）
//
// model 为空时取该源 models 列表里第一个有效模型。
func (a *App) ProbeWithKey(src map[string]any, key, model string) ProbeResult {
	if src == nil {
		return ProbeResult{Message: "源不存在"}
	}
	if strings.TrimSpace(key) == "" {
		return ProbeResult{Message: "上游密钥为空"}
	}
	if strings.TrimSpace(model) == "" {
		for _, m := range jsonStrings(strOf(src, "models")) {
			if m != "*" && m != "" {
				model = m
				break
			}
		}
	}
	if strings.TrimSpace(model) == "" {
		return ProbeResult{Message: "该源没有配置模型列表，无法实测"}
	}

	body := map[string]any{
		"model":    a.UpstreamModelFor(src, model),
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}
	up, err := a.BuildRequest(src, key, body, false)
	if err != nil {
		return ProbeResult{Message: err.Error()}
	}
	res := a.ForwardOnce(src, up, false)
	if res.Err != nil {
		return ProbeResult{Message: "请求失败：" + res.Err.Error()}
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		detail := strings.TrimSpace(string(res.Body))
		if len(detail) > 200 {
			detail = detail[:200]
		}
		msg := fmt.Sprintf("上游 HTTP %d", res.HTTP)
		if detail != "" {
			msg += "：" + detail
		}
		return ProbeResult{Message: msg}
	}
	return ProbeResult{OK: true, Message: "连接正常", Model: model}
}

// VerifyContributionSource 已有源路径的实测校验：返回空串表示通过；
// 仅匹配到已有源的路径调用（全新源由管理员导入模型后审核）。
func (a *App) VerifyContributionSource(sourceID int, key string) string {
	src := a.SourceByID(sourceID)
	if src == nil {
		return "匹配到的源已不存在，请联系管理员"
	}
	res := a.ProbeWithKey(src, key, "")
	if res.OK {
		return ""
	}
	msg := strings.TrimSpace(res.Message)
	if msg == "" {
		msg = "实测未通过"
	}
	// 带上可操作信息：用户能据此判断是密钥错了还是地址错了
	return "该密钥在现有上游上实测未通过：" + msg
} // matchSourceByURL 按 base_url 精确匹配已有源（0 = 未匹配）
// 匹配全局源与任意用户源（禁用源不参与）；地址去空格并大小写不敏感，
// 避免同一源因大小写/尾随空格差异被判成两个。
func (a *App) matchSourceByURL(url string) int {
	if url == "" {
		return 0
	}
	row, err := a.DB.QueryRow(
		"SELECT id FROM api_sources WHERE status = 1 AND LOWER(TRIM(base_url)) = LOWER(?) LIMIT 1",
		strings.TrimSpace(url))
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "id")
}

// bindContributionKey 把用户贡献的密钥写入 source_keys 并建立归属；
// 同一用户对同一源不能重复绑定，同一密钥不能被两个用户认领（唯一索引兜底）。
func (a *App) bindContributionKey(sourceID, userID int, keyValue string, rewardPlan int) (int, string) {
	enc, err := a.KeyEncrypt(keyValue)
	if err != nil {
		return 0, "密钥加密失败"
	}
	// 该用户在本源是否已有贡献密钥：有则拒绝重复提交
	// （需求：「千万不要出问题」——重复提交会重复发额度包）
	if row, err := a.DB.QueryRow(
		"SELECT id FROM source_key_owners WHERE source_id = ? AND owner_user_id = ? AND status = 1 LIMIT 1",
		sourceID, userID); err == nil && row != nil {
		return 0, "你在该上游已有贡献记录，无需重复提交"
	}

	_, lastID, err := a.DB.Exec(
		"INSERT INTO source_keys (source_id, note, key_value, enabled) VALUES (?, ?, ?, 1)",
		sourceID, "贡献者 "+Itoa(userID), enc)
	if err != nil {
		return 0, "保存密钥失败"
	}
	keyID := int(lastID)
	if err := a.UpsertKeyOwner(sourceID, keyID, userID, rewardPlan); err != nil {
		return 0, "建立归属失败"
	}
	return keyID, ""
}
