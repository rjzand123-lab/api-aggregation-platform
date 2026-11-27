// 贡献链路的底层操作：密钥实测校验 + 源匹配 + 密钥绑定。
//
// 实测部分：用「用户提交的密钥 + 已存在源 + 该源已勾选的模型」真发一次
// 最小请求，跑通才算这条贡献可用。
//
// matchSourceByURL / bindContributionKey 原在 contrib.go，因该文件超过
// 200 行硬上限而迁到此处（职责同属「贡献的底层操作」，不是实测专属）。
//
// 为什么必须实测（2026-11-27 需求）：
//
//	贡献只做「地址 + 密钥格式」校验是不够的——密钥可能无效、可能没有该模型
//	的权限、可能额度已耗尽。这些在写库那一刻全都看不出来，等管理员点「通过」
//	才发现不能用，用户已经拿到回报，只能反过来追回。
//
// 为什么复用 ProbeSource 的请求构造而不是另写一套：
//	BuildRequest + ForwardOnce 已经覆盖了各协议（含反代）的签名、头部、
//	路径拼接与代理设置。另写一套必然与真实转发路径漂移，测出来的结论不可信。
//
// 与 ProbeSource 的唯一区别：密钥与模型由调用方指定，不读库存。
// 贡献者是「还没入库的新密钥」，读库存永远读不到它。
//
// 关联：contrib.go（SubmitContribution 的已有源分支调用本函数）、
// probe_part2.go（ProbeSource 原版）、upstream_part2.go（BuildRequest）。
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
		"model":    SourceMapModel(src, model),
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

// VerifyContributionSource 已有源路径的实测校验
//
// 返回空串表示通过；否则为可直接展示给用户的失败原因。
//
// 只在「匹配到已有源」这条路径调用：那种情况源已有勾选的模型列表，
// 才有东西可测。全新源此刻还没有模型清单，实测会在管理员导入模型后
// 由审核环节负责（见 adminContribApprove）。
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
}// matchSourceByURL 按 base_url 精确匹配已有源（0 = 未匹配）
//
// 只匹配全局源（user_id IS NULL）与任意用户源——用户贡献的是「上游」，
// 与源归属无关。禁用源不参与匹配：绑到一个已停用的源上等于白绑。
//
// 为什么用 TRIM 与大小写不敏感：用户手填地址常有大小写/尾随空格差异，
// 严格字节比较会把同一个源判成两个。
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

// bindContributionKey 把用户贡献的密钥写入 source_keys 并建立归属
//
// 返回 (source_key_id, 错误文案)。
//
// 校验：
//   - 同一用户对同一源不能重复提交同一把密钥（避免重复绑定刷额度包）
//   - 同一把密钥不能被两个用户同时认领（唯一索引 uk_source_key 兜底）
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
		sourceID, "贡献者 "+itoaSafe(userID), enc)
	if err != nil {
		return 0, "保存密钥失败"
	}
	keyID := int(lastID)
	if err := a.UpsertKeyOwner(sourceID, keyID, userID, rewardPlan); err != nil {
		return 0, "建立归属失败"
	}
	return keyID, ""
}
