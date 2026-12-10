// dsh 会话头强制：认不出会话的 dsh 请求默认拒绝，除非用户明确接受随机分配。
//
// ## 为什么需要它
//
// dsh（DeepSeek Harness）每个请求都带 `User-Agent: deepseek-harness/x.y.z`，
// 但默认**不发** X-Session-Id。网关只能退回「system + 首条 user」的内容指纹，
// 而长对话里首条 user 会被裁剪或改写，指纹随之漂移 → 同一段对话在多个账号间
// 来回跳。反代渠道本来就禁止第三方转发，多账号切换是最明显的风控特征，
// 触发后表现为限流、冷却、回答质量波动。
//
// 因此：能认出是 dsh、且这次没带会话头时，默认**拒绝**并明确告知怎么修，
// 而不是静默接受一个注定漂移的会话。
//
// ## 为什么不用 trim_accept 那个开关
//
// 那个开关的语义是「超长时允许裁剪历史」，与「允许随机分配账号」是两件事，
// 共用会让用户勾一个开关改变两个行为，属于隐式耦合。这里独立成列。
//
// ## 三态（与 client_keys.dsh_session_accept 一致）
//
//	-1 → 跟随全局 settings.dsh_session_enforce（默认，存量密钥不变）
//	 0 → 明确拒绝随机分配（没带会话头就报错）
//	 1 → 接受随机分配（放行，走内容指纹兜底）
package app

import "strings"

// SettingDSHSessionEnforce 全局默认：没带会话头的 dsh 请求是否拒绝（默认 1）
//
// 默认开启的理由：不带会话头的 dsh 请求对上游就是「同一账号池随机转发」，
// 风控压力与账号损耗是确定的；而修复成本只是一条命令或一个开关。
const SettingDSHSessionEnforce = "dsh_session_enforce"

// CodeDSHSessionRequired 对外错误码：需要会话标识
const CodeDSHSessionRequired = "session_id_required"

// dshUserAgentMarker dsh 每个请求都带的 UA 产品名（无法关闭）
const dshUserAgentMarker = "deepseek-harness"

// IsDSHClient 是否 dsh 客户端发出的请求
//
// 判据用 UA 产品名而不是整串：版本号与后缀都会变，产品名由 dsh 强制写入，
// 且其文档明确「nothing can suppress attribution entirely」。
func IsDSHClient(ua string) bool {
	return strings.Contains(strings.ToLower(ua), dshUserAgentMarker)
}

// DSHSessionEnforced 全局是否强制要求 dsh 带会话标识
func (a *App) DSHSessionEnforced() bool {
	return a.SettingInt(SettingDSHSessionEnforce, 1) != 0
}

// DSHSessionAccepted 该密钥是否接受「随机分配账号」
//
// 三态：密钥显式 0/1 优先，-1 或缺省跟随全局 dsh_session_enforce。
func (a *App) DSHSessionAccepted(key map[string]any) bool {
	if key != nil {
		if v, ok := key["dsh_session_accept"]; ok && v != nil {
			switch intOf(key, "dsh_session_accept") {
			case 1:
				return true
			case 0:
				return false
			}
		}
	}
	return !a.DSHSessionEnforced()
}

// DSHSessionKeyRefuses 该密钥是否显式拒绝随机分配（0）
//
// 与 DSHSessionAccepted 的区别：这里只回答「用户有没有明确说不」。
// 全局开关关掉时，密钥显式 0 仍然要拦——用户的明确选择优先于全局默认，
// 否则「关全局」会把已经表态拒绝的用户一起放开，等于替他改了主意。
func DSHSessionKeyRefuses(key map[string]any) bool {
	if key == nil {
		return false
	}
	v, ok := key["dsh_session_accept"]
	if !ok || v == nil {
		return false
	}
	return intOf(key, "dsh_session_accept") == 0
}

// NeedSessionIDForSource 针对某个已选渠道判断是否要求会话标识。
//
// 前置条件是该渠道**开了会话粘性**：粘性关闭的渠道本来就随机选号，
// 带不带会话头都不会改变账号调度，拦用户纯属打扰。
// 源级三态覆盖优先，其次全局 key_session_affinity。
func (a *App) NeedSessionIDForSource(src map[string]any, ua string, headers map[string]string, key map[string]any) bool {
	if !a.SessionAffinityEnabled(src) {
		return false
	}
	return a.NeedSessionID(ua, headers, key)
}

// NeedSessionID 本次请求是否应因「dsh 且无会话标识」被拒绝
//
// 三个条件同时成立才拒绝：是 dsh、没带显式会话头、密钥未接受随机分配。
// 内容指纹不参与判断——它总是能算出来，但正是它会漂移。
func (a *App) NeedSessionID(ua string, headers map[string]string, key map[string]any) bool {
	if !IsDSHClient(ua) {
		return false
	}
	if HasExplicitSessionHeader(headers) {
		return false
	}
	if DSHSessionKeyRefuses(key) {
		return true
	}
	return !a.DSHSessionAccepted(key)
}

// HasExplicitSessionHeader 客户端是否显式带了会话头
func HasExplicitSessionHeader(headers map[string]string) bool {
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if strings.TrimSpace(headers[k]) != "" {
			return true
		}
	}
	return false
}
