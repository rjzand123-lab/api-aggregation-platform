// 策略类拒绝（上游按内容/渠道策略拒绝整条请求）的识别。
//
// ## 为什么单独一类
//
// 400 之前被一律当「客户端参数错」处理（isClientFaultCode），于是**立即短路、
// 不换号也不换源**。但上游的 400 有一半是策略拒绝：
//
//   - WorkBuddy 11-128 渠道校验（提示词指纹）
//   - 同一业务码的另外两道门（缺会话 id / 首条不是 system）
//
// 这些拒绝的判据是**请求内容与客户端形态**，与账号无关——同一源换号必然同样
// 被拒（实测：同一份 prompt 在 796/793 两个账号上都是 400），**但换一家上游
// 大概率能过**（协议不同、没有这道门）。所以正确处置是「停掉本源剩余账号，
// 交给外层换源」，而不是把 400 直接抛给用户。
//
// ## 判据为什么是白名单而不是黑名单
//
// 「不像参数错就重试」听着通用，实际会让**真正写错的请求**在 3 个源上各撞一次、
// 每个源还试到多把 key，延迟翻几倍、额度白烧。所以只对**认得出的策略错误**
// 动手；认不出的 400 保持原样（与改造前逐字节一致）。
//
// 白名单可在后台 settings 表扩展（见 policyRejectSignaturesKey），加词条不需要
// 改代码、不需要重启（settings 有 5s 进程内缓存，写完本实例立即失效）。
package app

import (
	"encoding/json"
	"strings"
)

// policyRejectSignaturesKey settings 表里的键：额外的策略拒绝签名（JSON 字符串数组）
//
// 例：["this model is not available in your region","account suspended by policy"]
// 小写子串匹配，与默认清单**并集**生效。
const policyRejectSignaturesKey = "gateway.policy_reject_signatures"

// defaultPolicyRejectSignatures 默认签名（全部来自实测原文，小写）
//
// WorkBuddy 三个 11-128 门共用同一业务码，displayTips 文案也完全一样，
// 只能靠 msg 区分；三者都在这里，因为三者都不是「参数结构错」。
var defaultPolicyRejectSignatures = []string{
	"unapproved channel",
	"illegal api invocation",
	"conversation id missing",
	"first message is not system prompt",
}

// parsePolicyRejectSignatures 解析设置里的额外签名（纯函数，便于单测）
//
// 非法 JSON / 非字符串元素 / 空串一律跳过：配置写坏了要退化成默认清单，
// 绝不能让一处手滑把整条换源逻辑关掉。
func parsePolicyRejectSignatures(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var items []string
	if json.Unmarshal([]byte(raw), &items) != nil {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s := strings.ToLower(strings.TrimSpace(item)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// policyRejectSignatures 生效的签名清单 = 默认 ∪ 设置里的额外项
func (a *App) policyRejectSignatures() []string {
	extra := parsePolicyRejectSignatures(a.SettingGet(policyRejectSignaturesKey, ""))
	out := make([]string, 0, len(defaultPolicyRejectSignatures)+len(extra))
	out = append(out, defaultPolicyRejectSignatures...)
	out = append(out, extra...)
	return out
}

// handle400 400 的分流
//
//   - 策略拒绝 → 交回 outcomeSourceReject：停本源剩余账号、外层换源
//     （判据是内容/客户端形态，与账号无关；实测同一份 prompt 在 796/793
//     两个账号上都是 400，换一家上游却能过）
//   - 其余 → 沿用原路径：降级重试后短路给客户端（参数结构错，换源只是白烧）
//
// 单列成函数是为了让数据面热路径（failover_attempt.go）保持原行数，
// 判据与理由都留在本文件里。
func (a *App) handle400(src, sk map[string]any, at *AttemptResult,
	clientModel string, stream bool) (*AttemptResult, keyAttemptOutcome) {

	if a.isPolicyRejectBody(at.Body) {
		return at, outcomeSourceReject
	}
	return a.shortCircuitOn400(src, sk, at, clientModel, stream), outcomeClientFault
}

// isPolicyRejectBody 这次 400 是否属于策略拒绝（而不是参数结构错）
func (a *App) isPolicyRejectBody(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	low := strings.ToLower(string(body))
	for _, sig := range a.policyRejectSignatures() {
		if strings.Contains(low, sig) {
			return true
		}
	}
	return false
}
