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

import (
	"encoding/json"
	"strconv"
	"strings"
)

// SettingDSHSessionEnforce 全局默认：没带会话头的 dsh 请求是否拒绝（默认 1）
//
// 默认开启的理由：不带会话头的 dsh 请求对上游就是「同一账号池随机转发」，
// 风控压力与账号损耗是确定的；而修复成本只是一条命令或一个开关。
const SettingDSHSessionEnforce = "dsh_session_enforce"

// SettingRandomAssignScope 全局配置：上游账号随机分配适用渠道/档位范围
// JSON {"protocols":[...],"tiers":["0",...]}；空/缺失或数组为空 = 不限
const SettingRandomAssignScope = "random_assign_scope"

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

// randomAssignScope 解析后的随机分配范围（空维度 = 不限）
type randomAssignScope struct {
	protocols map[string]bool
	tiers     map[string]bool
}

// randomAssignScopeOf 读取全局 random_assign_scope；空或解析失败按「不限」处理
func (a *App) randomAssignScopeOf() randomAssignScope {
	raw := strings.TrimSpace(a.SettingGet(SettingRandomAssignScope, ""))
	if raw == "" {
		return randomAssignScope{}
	}
	var doc struct {
		Protocols []string `json:"protocols"`
		Tiers     []string `json:"tiers"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return randomAssignScope{}
	}
	sc := randomAssignScope{protocols: map[string]bool{}, tiers: map[string]bool{}}
	for _, p := range doc.Protocols {
		if s := strings.ToLower(strings.TrimSpace(p)); s != "" {
			sc.protocols[s] = true
		}
	}
	for _, t := range doc.Tiers {
		if s := strings.TrimSpace(t); s != "" {
			sc.tiers[s] = true
		}
	}
	return sc
}

// allows 所选源是否落在随机分配允许的 protocol/tier 范围内
func (sc randomAssignScope) allows(src map[string]any) bool {
	if len(sc.protocols) == 0 && len(sc.tiers) == 0 {
		return true
	}
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if protocol == "" {
		protocol = "openai"
	}
	if len(sc.protocols) > 0 && !sc.protocols[protocol] {
		return false
	}
	if len(sc.tiers) > 0 {
		tier := intOf(src, "tier")
		if !sc.tiers[strconv.Itoa(tier)] && !sc.tiers[strconv.Itoa(TierEffective(tier))] {
			return false
		}
	}
	return true
}

// NeedSessionIDForSource 针对某个已选渠道判断是否要求会话标识。
//
// 前置条件是该渠道**开了会话粘性**：粘性关闭的渠道本来就随机选号，
// 带不带会话头都不会改变账号调度，拦用户纯属打扰。
// 源级三态覆盖优先，其次全局 key_session_affinity。
// 该入口只按请求头推导会话身份；数据面闸门用 NeedSessionIDForSourceSess 传入完整 SessionIdentity。
func (a *App) NeedSessionIDForSource(src map[string]any, ua string, headers map[string]string, key map[string]any) bool {
	return a.NeedSessionIDForSourceSess(src, ua, key, SessionIdentityOf(headers, nil))
}

// NeedSessionIDForSourceSess 按已解析的会话身份判断该源是否要求会话标识。
//
// 会话身份非空（客户端显式来源或平台生成）即视为已携带，直接放行。
// 未携带时：密钥显式拒绝随机分配 → 拒绝；密钥接受随机分配 → 还必须所选源在
// random_assign_scope 允许范围内，否则视为不可随机分配 → 拒绝。
func (a *App) NeedSessionIDForSourceSess(src map[string]any, ua string, key map[string]any, sess SessionIdentity) bool {
	if !a.SessionAffinityEnabled(src) {
		return false
	}
	if !IsDSHClient(ua) {
		return false
	}
	if strings.TrimSpace(sess.SessionID) != "" {
		return false
	}
	if DSHSessionKeyRefuses(key) {
		return true
	}
	if a.DSHSessionAccepted(key) {
		// 随机分配范围限制：不在允许范围则不可随机分配，等价于未接受随机分配
		return !a.randomAssignScopeOf().allows(src)
	}
	return true
}

// NeedSessionID 本次请求是否应因「dsh 且无会话标识」被拒绝
//
// 三个条件同时成立才拒绝：是 dsh、没带会话标识、密钥未接受随机分配。
// 内容指纹不参与判断——它总是能算出来，但正是它会漂移。
// 兼容入口：只按请求头推导会话身份；数据面应使用 NeedSessionIDForSourceSess。
func (a *App) NeedSessionID(ua string, headers map[string]string, key map[string]any) bool {
	return a.NeedSessionIDWith(ua, key, SessionIdentityOf(headers, nil))
}

// NeedSessionIDWith 按已解析的会话身份判断是否要求会话标识（不区分渠道）
func (a *App) NeedSessionIDWith(ua string, key map[string]any, sess SessionIdentity) bool {
	if !IsDSHClient(ua) {
		return false
	}
	if strings.TrimSpace(sess.SessionID) != "" {
		return false
	}
	if DSHSessionKeyRefuses(key) {
		return true
	}
	return !a.DSHSessionAccepted(key)
}

// HasExplicitSessionHeader 客户端是否显式带了会话头（全部已支持别名，大小写不敏感）
func HasExplicitSessionHeader(headers map[string]string) bool {
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id",
		"X-Claude-Code-Session-Id", "X-Session-Affinity", "Session-Id", "Session_Id", "X-Thread-Id"} {
		if strings.TrimSpace(headerOf(headers, k)) != "" {
			return true
		}
	}
	return false
}
