// 统一会话身份解析器（第一阶段：纯计算层，**不接入任何调用点**）。
//
// 对应设计：docs/session-identity-20261209/00-统一会话身份识别设计.md §2、§3.1。
//
// 本文件只做「从一次请求推导会话身份」的纯计算，不读 Redis、不写绑定、
// 不发上游、不改变任何现有选源行为。接入由后续阶段单独提交。
//
// ## 第一阶段的占位声明（必须看）
//
//   - Continuity 本轮**固定返回 "unknown"**：连续性判定需要「代际存储」
//     （设计 §2.4 / §4.1 的 session_anchor），本轮还没有存储层，任何
//     猜测都是编造结论。
//   - AllowInherit 本轮**一律 false**：没有代际存储就无法证明「本次历史
//     延续上一轮」，设计 §2.4 明确「数据不足 → 不继承」。因此本函数现在
//     只是「能算出身份」，还不是「能用身份去粘」。
//   - GenerationID 本轮恒为空，同上。
//   - HistoryHMAC / TailHMAC **只计算、不判定**，留给后续连续性判定使用。
//
// ## 与 v1 的关系
//
// v1（sessionfingerprint*.go）原样保留、不改：它仍然是当前唯一生效的
// 身份来源。v2 是并行的第二套算法，二者互不调用。
//
// 豁免：200 行（恰在目标线）。原因：ResolveSessionIdentity 是设计 §3.1 规定的
// 唯一入口，判定顺序（原生 ID → 锚点 → 历史特征）写在一处才好对照设计读；
// 字段表与锚点计算已拆到 sessionidentity_native.go / _anchor.go。
package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// 身份算法的域与版本。
//
// 域分离标签参与密钥派生（见 sessionIdentityKey）：同一把站点根密钥
// 在「字段加密」与「会话身份」两个用途上派生出两把互不相干的子密钥，
// 一个用途的泄漏不会牵连另一个。
const (
	sessionIdentityVersion = "v2"
	sessionIdentityDomain  = "aiapigo:session-identity:v2"
)

// 身份类型（设计 §3.1 的 Type）
const (
	identityTypeNone   = "none"
	identityTypeNative = "native"
	identityTypeAnchor = "anchor"
)

// identityContinuityUnknown 第一阶段固定值（见文件头占位声明）
const identityContinuityUnknown = "unknown"

// IdentityInput 解析器的输入。
//
// 字段按设计 §3.1 定义。RawBody 是**协议转换前**的原始 body（/v1/messages
// 转换后 conversation_id 之类会丢失，见设计 §1.8），ChatBody 是归一成
// messages 形状之后的 body。
//
// SiteKey 是**测试/依赖注入用**的可选字段：
//
//	非 nil  → 直接拿它当站点根密钥（空切片表示「无密钥」，用于测降级路径）
//	nil     → 从 encKey() 取
//
// 生产调用点一律留空（nil），不要传空切片。
// 之所以按「非 nil」而不是「长度 > 0」判，是为了让测试能确定性地模拟
// 「.keys/enc.key 缺失」——否则测试结果会取决于进程里有没有别的用例
// 先把全局 App 初始化起来。
type IdentityInput struct {
	Endpoint    string
	Headers     map[string]string
	RawBody     map[string]any
	ChatBody    map[string]any
	ClientKeyID int
	SiteKey     []byte
}

// IdentityResult 解析器的输出（设计 §3.1）。
//
// 任何异常路径都返回 Type=none / AllowInherit=false，**绝不返回 error**：
// 身份识别失败不得导致请求失败（设计 §7）。
type IdentityResult struct {
	Identity     string // 参与键计算的身份（已 HMAC）
	Type         string // native | anchor | none
	RootSession  string // 根会话身份（本阶段与 Identity 相同）
	AgentExec    string // 执行者（本阶段恒为空：未接入子代理识别）
	GenerationID string // 命中/新建的代际（本阶段恒为空：无存储）
	Continuity   string // match | restart | ambiguous | unknown（本阶段恒 unknown）
	AllowInherit bool   // 唯一闸门：是否允许读取旧绑定（本阶段恒 false）
	MsgCount     int
	HistoryHMAC  string
	TailHMAC     string
	Conflict     bool
}

// newIdentityResult 零值结果：不继承、无身份、连续性未知
func newIdentityResult() IdentityResult {
	return IdentityResult{
		Type:         identityTypeNone,
		Continuity:   identityContinuityUnknown,
		AllowInherit: false,
	}
}

// ResolveSessionIdentity 解析一次请求的会话身份。
//
// 判定顺序（设计 §2.1）：
//
//	L1 原生 ID（§2.2 字段表，优先级匹配、不拼接）
//	L2 首轮锚点（§2.3 开头连续 system/developer + 首条 user）
//
// 冲突（多个候选值不一致）→ Conflict=true、Type=none、AllowInherit=false。
// 两者都拿不到 → Type=none。
//
// 本函数是纯计算：除了首次读一次站点密钥（进程内缓存）外没有副作用。
func ResolveSessionIdentity(in IdentityInput) (out IdentityResult) {
	out = newIdentityResult()
	// 任何 panic（畸形 body、类型断言意外）都收敛成 none。
	// 身份识别失败不得导致请求失败（设计 §7）。
	defer func() {
		if recover() != nil {
			out = newIdentityResult()
		}
	}()

	msgs, ok := identityMessages(in)
	if !ok {
		// messages 形状异常：算不出锚点与历史特征，但原生 ID 不依赖
		// messages，仍可独立成立（原生 ID 优先级最高）。
		msgs = nil
	}
	out.MsgCount = len(msgs)

	key := sessionIdentityKey(in)
	if len(key) == 0 {
		// 站点密钥不可用（.keys/enc.key 缺失或为空）→ 降级为 none。
		// 不用「无密钥的普通哈希」顶替：那会让身份可被字典反查。
		return out
	}

	// 历史特征只计算，不参与本轮的继承判定。
	if len(msgs) > 0 {
		out.HistoryHMAC, out.TailHMAC = historyFeatures(msgs, key)
	}

	ck := strconv.Itoa(in.ClientKeyID)

	native, source, conflict := resolveNativeID(in)
	if conflict {
		// 多个候选值不一致 → 不猜（设计 §2.2 硬性规则）。
		out.Conflict = true
		return out
	}
	if native != "" {
		out.Identity = hmacHex(key, sessionIdentityVersion+"|native|"+ck+"|"+source+":"+native)
		out.Type = identityTypeNative
		out.RootSession = out.Identity
		return out
	}

	anchor, ok := anchorFromMessages(msgs)
	if !ok {
		return out
	}
	out.Identity = hmacHex(key, sessionIdentityVersion+"|anchor|"+ck+"|"+anchor)
	out.Type = identityTypeAnchor
	out.RootSession = out.Identity
	return out
}

// sessionIdentityKey 派生会话身份专用子密钥。
//
// K_session = HMAC-SHA256(站点根密钥, "aiapigo:session-identity:v2")
//
// 站点根密钥就是 crypt.go 的 encKey()（.keys/enc.key 内容再 sha256），
// 因此不新增任何落盘密钥。代价是轮换 enc.key 会改变全部身份 —— 所以
// 身份里带 identity_version，轮换时按版本并存（设计 §4.4）。
func sessionIdentityKey(in IdentityInput) []byte {
	var root []byte
	if in.SiteKey != nil {
		root = in.SiteKey
	} else if a := Get(); a != nil {
		root = a.encKey()
	}
	if len(root) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, root)
	mac.Write([]byte(sessionIdentityDomain))
	return mac.Sum(nil)
}

// hmacHex HMAC-SHA256，取前 16 字节的十六进制（32 字符）。
//
// 截断到 128 位与 v1 的键长保持一致（Redis 键更短），对「防字典反查」
// 没有实质影响：攻击者要枚举的是 HMAC 输入空间，不是输出空间。
func hmacHex(key []byte, s string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(s))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:16])
}
