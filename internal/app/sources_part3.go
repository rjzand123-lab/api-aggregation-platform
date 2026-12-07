// 本文件由 sources.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"math/rand"
	"sort"
)

// SourceCandidatesSort 候选源排序（2026-12-07 重写，需求方口径）
//
// ## 排序口径
//
//	① 额度包解锁的档位整体排在「密钥绑定档位」之前
//	② 额度包组内：档位高的先（先消耗高档包）
//	③ 密钥绑定组内：档位低的先（正常只有一档；多档只出现在超级密钥上）
//	④ 同档内：priority 升序
//	⑤ priority 相同：**随机**（等概率分摊，不再看免费标记与测速）
//
// ## 为什么删掉「免费优先 / 测速快优先」
//
// 旧顺序是 免费 → 测速 → priority → id。需求方 2026-12-07 明确：
// 「每一个等级里面按各自的优先级去调用，假如多个源同为同一个优先级，
// 就在这几个源之间随机调用」。免费标记与测速结果是「这个源好不好」的
// 判断，而优先级是管理员**主动表达**的偏好——两者并存时管理员的意思
// 被覆盖，改了 priority 也不生效，排查时完全看不出原因。
//
// 所以本函数只认 priority。免费/测速仍保留在 model_meta 里供展示与
// 计费使用（is_free 决定单价），只是不再影响选源。
//
// ## 随机怎么实现（为什么先 shuffle 再稳定排序）
//
// 先整体随机打乱，再做 SliceStable：稳定排序会保留同键元素的相对顺序，
// 于是「priority 相同」的那一组保持打乱后的随机次序，取 cands[0] 即等概率。
//
// 不在这里直接挑一个返回，是因为调用方（失败转移）要依次取 cands[0]、
// cands[1]…，随机次序正好让「同优先级轮询」与「逐个排除重试」共用一份结果。
//
// extraMask 是「仅因额外额度才解锁」的档位掩码（0 = 无额度，全部归入绑定组）。
//
// 额度优先的理由不变（2026-11-24）：用户被赠送高级档额度时，若同一模型在
// 免费档与高级档都有源，按「绑定档优先」永远选不到额度档，额度一个 token
// 都消耗不到，用户体感是「它根本没用我的赠送额度」。
//
// 反代位（2026-11-25 / 2026-11-27 两次修正的结论保持不变）：这里只按 tier
// 判定，不按协议判反代；反代档（历史值 4）由 TierEffective 归一到 3。
func (a *App) SourceCandidatesSort(cands []map[string]any, model string, extraMask int) []map[string]any {
	// 先打乱：同优先级的相对次序由此决定（见文件头「随机怎么实现」）
	rand.Shuffle(len(cands), func(i, j int) {
		cands[i], cands[j] = cands[j], cands[i]
	})

	// groupOf 返回 (分组, 归一键后的档位)。分组 0 = 额度包解锁，1 = 密钥绑定。
	groupOf := func(src map[string]any) (int, int) {
		tier := TierEffective(intOf(src, "tier"))
		if extraMask != 0 && tier >= 0 && tier <= TierMax && extraMask&(1<<uint(tier)) != 0 {
			return 0, tier
		}
		return 1, tier
	}

	sort.SliceStable(cands, func(i, j int) bool {
		gi, ti := groupOf(cands[i])
		gj, tj := groupOf(cands[j])
		if gi != gj {
			return gi < gj // 额度包组整体在前
		}
		if ti != tj {
			if gi == 0 {
				return ti > tj // 额度包：档位高的先消耗
			}
			return ti < tj // 绑定档：低档先（超级密钥多档时的兜底，保持旧行为）
		}
		return intOf(cands[i], "priority") < intOf(cands[j], "priority")
	})
	return cands
}
