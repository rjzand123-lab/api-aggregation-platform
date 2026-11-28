// 额外额度与 app 包的桥接层（多批次版，2026-11-25 改造）。
//
// 为什么需要这一层：usergrant 包刻意不 import app（否则 app → usergrant →
// app 循环引用），它只依赖 mydb.Pool 与最小缓存接口。本文件负责把 App 的
// DB / L1 / Redis 注入进去，并对外提供 app 风格的便捷方法。
//
// 改造要点：一个用户可以有**多份**额度（每份独立到期）。
// 所有「该用户能用什么、还剩多少」的判断都收敛到 UserGrantSet 上，
// 单份的 UserGrant 保留为「有效批次的聚合视图」，让既有调用点零改动。
//
// 关联：
//   - internal/app/usergrant/grant.go      单份判定（过期、用尽、折扣）
//   - internal/app/usergrant/grantset.go   多份集合（并集、FIFO、聚合）
//   - internal/app/usergrant/store.go      读写与缓存
//   - internal/app/auth.go                 Client 挂载快照
//   - internal/httpsrv/userapi.go          建密钥时掩码并集
//   - internal/app/logging.go              BillingCharge 扣费系数与用量累加
package app

import (
	"strings"
	"aiapigo/internal/app/usergrant"
)

// grantStore 构造额外额度存储（每次调用都新建，内部无状态，代价可忽略）
//
// 不缓存 Store 实例：它只持有指针，重复构造不产生分配压力，
// 而缓存实例会在 App 的 DB/Redis 被替换（如测试注入）后指向旧对象。
func (a *App) grantStore() *usergrant.Store {
	return &usergrant.Store{
		DB:      a.DB,
		L1Cache: l1Adapter{a.l1},
		Redis:   redisAdapter{a.Redis},
		Now:     a.Now,
	}
}

// UserGrantSet 读取某用户的**全部**额度批次（含已失效的）
//
// 返回的集合永远非 nil（无额度时是空集合），调用方不必判 nil。
// 要看「当前有效哪些档、还剩多少」用集合上的 TierMask/RemainingTokens。
func (a *App) UserGrantSet(userID int) *usergrant.GrantSet {
	return a.grantStore().GetSet(userID)
}

// UserGrant 读取某用户的**有效额度聚合视图**（无有效额度返回 nil）
//
// 语义与改造前完全一致（改造前：无记录 → nil），因此既有 20+ 处调用点
// 不需要任何修改就能继续工作。聚合口径：
//
//	TokenLimit  各有效批次上限之和（任一不限量 → 0 = 不限量）
//	TokenUsed   各有效批次已用之和
//	TierMask    各有效批次档位并集
//	ExpireAt    最晚到期时间（空 = 永不过期）
//	DeductMode  最优惠的扣费模式
//
// 注意：返回的是**只读聚合**，不要拿它去 Save/UpdateBatch（会写出假批次）。
func (a *App) UserGrant(userID int) *usergrant.Grant {
	return a.grantStore().Get(userID)
}

// UserExtraTierMask 某用户当前**有效**的额外档位掩码（各批并集）
//
// 已停用/已过期/已用尽一律返回 0 —— 这是「自动回落」的对外唯一入口。
// 调用方拿到 0 就等于「该用户没有额外权限」，不需要自己再判一次状态，
// 避免各处漏判过期条件导致额度过期后仍能调用。
//
// 多批次语义：**任一**批次有效就贡献它的档位（并集），
// 不是「全部有效才算」—— 旧批到期不该让新批的权限一起消失。
func (a *App) UserExtraTierMask(userID int) int {
	if userID <= 0 {
		return 0
	}
	return a.UserGrantSet(userID).TierMask(a.Now())
}

// TierRelayBit 额外额度里「反代」这一项在掩码中的位
//
// **2026-11-27 变更：bit4 → bit3（= 最高档位）**
//
// 需求原话：「最高已经等于反代了」。反代渠道在权限与倍率上都等同最高档
// （见 tiers.go 的 TierEffective），所以额度里再留一个独立的「反代」位
// 就是重复授权——发一份最高档额度本该同时解锁反代渠道。
//
// bit4 现在属于**专享档**（TierExclusiveBit）：专享由贡献者身份派生，
// 与额度包无关，额度里不允许出现这一位。
const TierRelayBit = 1 << 3 // 8

// GrantMaskAll 额外额度允许勾选的全部位（bit0-3 四档，其中 bit3 = 最高/反代）
//
// **不再包含 bit4**：bit4 是专享，只能由贡献者身份派生。
// 允许管理员在这里发 bit4 等于手工给某人发「专享」，与
// 「专享是给他们贡献的，而且是自动绑定」的口径冲突。
const GrantMaskAll = TierMaskUserEditable // 15

// UserExtraRelayAllowed 该用户是否持有「有效且未用尽」的额外反代额度
//
// 与 UserExtraTierMask 同一套回落语义：停用/过期/用尽任一成立即不算。
// 多批次：任一批次带 bit4 且有效即放行。
func (a *App) UserExtraRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	return a.UserGrantSet(userID).HasRelay(a.Now())
}

// UserRelayAllowed 该用户当前能否使用反代渠道（等级达最高 或 持有有效反代额度）
//
// 这是 httpsrv 层判断「能不能建反代密钥」的唯一口径，替代原先散落的
// `level < 4` 硬编码——否则额度授予的反代权限在建密钥环节会被拦下。
//
// 2026-11-27 等级压缩后：门槛从 `level >= 4`（原「特权」）改为
// `level >= LevelMax`（=3「最高」）。原 level=4 的历史数据已由
// migrate_levels.go 迁移到 level=3，语义等价。
func (a *App) UserRelayAllowed(userID int) bool {
	if userID <= 0 {
		return false
	}
	if u, err := a.UserByID(userID); err == nil && u != nil {
		if intOf(u, "level") >= LevelMax {
			return true
		}
	}
	return a.UserExtraRelayAllowed(userID)
}

// UserCanCreateRelaySource 该用户能否**创建自己的反代渠道源**（2026-11-26 新增）
//
// 与 UserRelayAllowed 的区别（两个不同语义，别混用）：
//
//	UserRelayAllowed        → 「能用反代**密钥**调用」反代渠道（消费侧）
//	UserCanCreateRelaySource → 「能建自己的反代**源**」（供给侧，本函数）
//
// 为什么必须分开：建反代源意味着用户要自己持有上游账号凭据（Trae/WorkBuddy
// 等），并让本站代其登录/签到/查积分——这比「用反代密钥消费」重得多，
// 涉及凭据托管与上游风控。等级够高只代表能消费，不代表被授权托管凭据。
//
// 开通方式：users.relay_enabled = 1，由管理员逐用户勾选（该列早已存在，
// 注释即「是否允许创建反代类型密钥，管理员逐用户启用」，此前无代码读取）。
//
// 后续演进（需求：以后做成付费功能）：把本函数换成「查订单/套餐是否含该权益」，
// 调用点（用户端建源、前端按钮可见性）一行都不用改——这正是把它收口成
// 单一函数的原因。
func (a *App) UserCanCreateRelaySource(userID int) bool {
	return len(a.UserRelayProtocols(userID)) > 0
}

// UserRelayProtocols 该用户被授权可创建的反代协议白名单（2026-11-26）
//
// 返回空切片 = 未授权任何渠道（最小权限默认）。
//
// 两列的组合语义（保持向后兼容）：
//
//	relay_enabled = 0                    → 空（总开关关着，忽略白名单）
//	relay_enabled = 1 且 relay_protocols 为空 → 返回**全部协议**
//	                                        （兼容「只勾了总开关、还没选具体渠道」
//	                                         的历史数据与早期版本行为）
//	relay_enabled = 1 且有白名单        → 只返回白名单里的协议
//
// 为什么「开关开 + 白名单空」要退化为全部：早期版本（本文件上一版）
// 只判断 relay_enabled，管理员当时勾了开关就表示「全部允许」。
// 升级后如果把它解释成「一个都不允许」，会静默收回所有已开通用户的权限。
func (a *App) UserRelayProtocols(userID int) []string {
	if userID <= 0 {
		return nil
	}
	u, err := a.UserByID(userID)
	if err != nil || u == nil {
		return nil
	}
	if intOf(u, "relay_enabled") != 1 {
		return nil
	}
	raw := strings.TrimSpace(strOf(u, "relay_protocols"))
	if raw == "" {
		// 兼容：只开了总开关、未指定白名单 → 视为全部渠道
		return RelayProtocolList()
	}
	out := make([]string, 0, 8)
	seen := map[string]bool{}
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		// 白名单必须再校验一遍协议合法性：库里可能有历史脏数据或
		// 已被下线的协议，直接透传会让前端渲染出不存在的选项
		if p == "" || seen[p] || !RelayProtocols()[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// UserCanCreateRelayProtocol 该用户能否创建指定协议的反代源
//
// 建源时的精确校验入口（用户端 source_save 调用）。
// protocol 非法或不在白名单内一律拒绝。
func (a *App) UserCanCreateRelayProtocol(userID int, protocol string) bool {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		return false
	}
	for _, p := range a.UserRelayProtocols(userID) {
		if p == protocol {
			return true
		}
	}
	return false
}

// RelayProtocolList 全部反代协议 id（顺序固定，便于前端稳定渲染）
//
// 与 httpsrv 层的 relayProtocols 元数据表保持同一集合；本函数只给 id，
// 因为 app 层不该依赖 httpsrv 的展示字段（默认 URL / 凭据说明等）。
func RelayProtocolList() []string {
	return []string{"workbuddy", "trae", "kiro", "qoder", "qwen-code", "iflow", "gemini-cli", "doubao"}
}

// EffectiveUserTierMaskFor 某用户等级 + 额外额度合并后的档位掩码
//
// 这是建密钥/改密钥时「允许勾选哪些档位」的唯一口径：
//
//	原等级掩码 | 有效额外档位（各批并集）
//
// 只做并集、绝不缩小：即使额外额度配置有误（如给了比原等级更低的档），
// 也不会把用户原有权限收走。
//
// 为什么不复用 UserAllowedTierMask：那个是「纯等级」口径，语义上不该被
// 额外额度污染（超级密钥、后台建密钥等场景仍需要纯等级值）。
func (a *App) EffectiveUserTierMaskFor(userID, level int) int {
	return UserAllowedTierMask(level) | a.UserExtraTierMask(userID)
}

// GrantConsume 记录一次「使用了额外额度」的 token 消耗
//
// 按 FIFO 扣到各批次（先到期的先扣），见 usergrant.Store.AddUsed。
//
// 只累加用量，不判断是否超额 —— 超额由下一次请求的 EffectiveTierMask 拦截。
// 这样做的原因：本次请求已经成功发出去了，无法「取消」，只能记账；
// 让超额在下次请求时生效，才不会出现「用户正在用的流式响应被中途打断」。
func (a *App) GrantConsume(userID int, tokens int64) {
	if userID <= 0 || tokens <= 0 {
		return
	}
	// 只有确实存在有效批次时才写库，避免给没有额度的用户白跑一次 UPDATE
	if a.UserGrantSet(userID).Len() == 0 {
		return
	}
	_ = a.grantStore().AddUsed(userID, tokens)
}

// UsedExtraTier 本次调用是否「用到了额外额度」
//
// 判定依据是**最终实际使用的源**的档位，而不是请求里写的模型名：
//
//	源 tier 落在 BaseTierMask（原等级）内        → 没用到额外额度
//	源 tier 超出 BaseTierMask 但在 TierMask 内   → 用到了额外额度
//
// 为什么必须看实际源：同一模型名可能同时存在于多个档位的源上（family 模式），
// 只看模型名无法判断这次到底花的是哪一档的配额。看实际源则精确到「这次
// 真的调了高级档的上游」，计价与记账才对得上。
//
// 反代档（tier=4）不参与档位折扣：它走的是另一套权限体系
// （密钥类型而非档位掩码），硬套档位会得出错误结论。
//
// **2026-11-26 修正**：不再按「反代协议」判反代，只看 tier=4。
// 反代协议渠道若把模型分类设成 0..3，它就是一个普通档位的源，
// 该不该扣额度要按它自己的档位算——否则「高级档额度 + 高级档反代渠道」
// 会被误判成反代额度消费（记账、折扣全错）。
func (a *App) UsedExtraTier(c *Client, sourceID int) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	// 用户没有额外额度时，任何调用都不可能是「用额外额度」
	if c.ExtraTierMask == 0 {
		return false
	}
	if sourceID <= 0 {
		return false
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return false
	}
	if intOf(src, "tier") == TierRelay {
		// 反代档：本次是否「靠额度才被允许」
		//
		// **2026-11-27 口径变更**：反代渠道已等同最高档（见 tiers.go 的
		// TierEffective），权限由「最高档位掩码」（bit3）决定，不再依赖
		// key_type=6 或等级顶格。因此「是否消耗额度」也应按 bit3 判定，
		// 与普通最高档完全一致：
		//
		//	初级用户（base 无 bit3）+ 额度授予 bit3 → 本次消耗额度
		//	最高级用户（base 已含 bit3）           → 不消耗额度
		//
		// 旧实现用 `c.RelayAllowed && !c.RelayOwned`（反代权限体系），
		// 在「勾了最高就能调反代」之后会判错：初级用户靠密钥勾选（而非额度）
		// 调反代时 RelayOwned=false、RelayAllowed 也可能为 false，
		// 结果是「用了额度却不扣额度」→ 额度永远用不尽。
		return usergrant.GrantsExtraTier(c.BaseTierMask, c.ExtraOnlyTierMask()|c.BaseTierMask, 3)
	}
	tier := intOf(src, "tier")
	// 用「额度解锁位」而不是密钥声明的 TierMask 判定（2026-11-24 修）：
	//
	// 原实现传 c.TierMask（密钥 key_tiers 原值），当密钥勾的档位超出用户
	// 原等级时，即使额度已用尽（EffectiveTierMask 已裁掉该位），
	// 这里仍会因为 TierMask 含该位而误判「用到了额度」→ 继续扣额度、
	// 继续给折扣，形成「额度用完了还在花」的错误。
	// ExtraOnlyTierMask = EffectiveTierMask &^ BaseTierMask 已经含回落语义。
	return usergrant.GrantsExtraTier(c.BaseTierMask, c.ExtraOnlyTierMask()|c.BaseTierMask, tier)
}
