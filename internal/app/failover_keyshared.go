// 源内账号的「共享号优先」排序（2026-12-11）。
//
// 从 failover_keys.go 拆出（那个文件已 214 行，宽容区上限内但已到临界；
// 本函数是纯函数、可单独测试，放这里不增加那边的行数）。
//
// ## 需求原话
//
// 「我刚才去接码平台弄了一堆号过来，但是那个号的话它是属于共享号，
// 所以需要提前消耗那个账号。之后再消耗我自己的固定账号。」
//
// ## 与会话粘性的关系（2026-12-11 定稿：共享号优先于粘性）
//
// 只在洗牌后排序还不够：粘性一旦命中就把候选砍成单把（orderKeysBySession），
// 此后任何排序都不再生效。而线上大部分请求来自已有对话——如果保留粘性，
// 管理员会看到「共享号一个都没被先用，固定账号还在跑」，本需求等于没做。
//
// 所以规则是：
//
//	绑定的是普通账号 + 候选里还有共享号 → **本轮不锁定**，按共享号优先的
//	顺序试；某个共享号成功后，会话改绑到它，之后固定在它上面
//	（同一对话仍然稳定，只是换了一次账号）。
//	绑定的就是共享号 → 正常锁定，直到它额度/积分/限流不可用再解绑。
//	共享号全部不可用（冷却/降级/额度）→ 逐个跳过，自然落到普通账号。
//
// 代价：共享号存在期间，每个老对话会换一次账号。这是「先烧掉共享号」
// 必须付的一次性代价；之后不再反复横跳。
//
// ## 与「贡献者自有账号优先」的关系
//
// prioritizeOwnKeys 在本函数**之后**调用，所以贡献者自己的账号仍排最前。
// 这是刻意的：用自己的账号是用户花钱换来的权益，不能被「管理员买了
// 一堆临时号」这件事覆盖。若将来要反过来（共享号压过贡献者），
// 把本函数的调用点移到 prioritizeOwnKeys 之后即可，两处都有注释。
package app

// prioritizeSharedKeys 把共享号提到队首，其余保持原顺序
//
// 用两趟遍历而不是排序函数：稳定分组，保证两组内部各自的相对顺序
// （已经洗过牌）完全不变。再排一次会破坏随机性，同优先级账号会退化成
// 「永远先用 id 最小的那个」。
//
// 没有任何共享号时原样返回：避免每次请求都白分配一个新切片
// （源内账号可能十几个，这是热路径）。
func prioritizeSharedKeys(keys []map[string]any) []map[string]any {
	if len(keys) < 2 {
		return keys
	}
	nShared := 0
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			nShared++
		}
	}
	// 全是共享号或没有共享号：次序不变，直接返回原切片
	if nShared == 0 || nShared == len(keys) {
		return keys
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			out = append(out, k)
		}
	}
	for _, k := range keys {
		if intOf(k, "shared") != 1 {
			out = append(out, k)
		}
	}
	return out
}

// deferSessionLockToShared 是否应为了先消耗共享号而放弃本轮的粘性锁定
//
// 三个条件同时成立才让步：
//  1. 存在有效的绑定账号（boundKeyID > 0）
//  2. 候选里至少还有一个共享号
//  3. 绑定的那个账号是普通号（它本身就是共享号时继续锁定，保持对话稳定）
//
// 绑定账号不在候选里（被停用/删除）时返回 false：本来就锁不上，
// 交给后面的 orderKeysBySession 返回 nil 走重新挑选。
//
// 纯函数：不查 Redis、不读库，便于测试钉住「什么时候会换号」。
func deferSessionLockToShared(keys []map[string]any, boundKeyID int) bool {
	if boundKeyID <= 0 || !hasSharedKey(keys) {
		return false
	}
	for _, k := range keys {
		if intOf(k, "id") == boundKeyID {
			return intOf(k, "shared") != 1
		}
	}
	return false
}

// hasSharedKey 候选里是否有共享号
func hasSharedKey(keys []map[string]any) bool {
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			return true
		}
	}
	return false
}
