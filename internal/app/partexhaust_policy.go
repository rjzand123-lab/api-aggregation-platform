// 分项包「用尽口径」的配置读取与同步（2026-12-06）。
//
// ## 为什么单独成文件
//
// 它同时碰三样东西：settings 表、usergrant 包的原子变量、后台告警日志。
// 塞进 billingchannel.go 或 planmultiplier_parts.go 会让「计费通道」
// 与「产品口径配置」混在一起，而后者是产品决策，不该被顺手改掉。
//
// ## 为什么不做「每次请求查库」
//
// 口径判定发生在 GrantSet.Active() 里，一次请求能调到几十次（每批次一次，
// 且 Active 在通道选择、余额门、限速、展示层都被调用）。每次查库会把
// 一条纯内存判定变成 N 次 SQL，且 settings 的 5s 缓存本身也要读 L1。
//
// 实际做法分两层：
//
//	① 判定侧（usergrant.Exhausted）  读原子变量，零成本
//	② 同步侧（本文件）              调度器每分钟一次 SettingGet（走 5s 缓存）
//
// 最坏情况下配置改动要 1 分钟生效。这对「口径切换」完全够用：
// 它是一次需要事先看数据的运营动作，不是需要秒级生效的开关。
//
// ## 非法值为什么打告警
//
// 静默回落是这类配置最危险的形态：管理员填错一个值，界面上还显示着
// 他填的内容，而线上行为已经回落到默认。告警日志让他能在切换当天就发现
// 「我改的东西没生效」，而不是等客诉来解释。
package app

import (
	"log"

	"aiapigo/internal/app/usergrant"
)

// SettingKeyPartExhaustPolicy settings 键名（与 usergrant 侧单一来源）
//
// 不在本文件重新声明字面量：两处各写一份 "part_exhaust_policy"，
// 改一个忘一个就会变成「后台写进去、判定读不到」的静默失效。
const SettingKeyPartExhaustPolicy = usergrant.SettingKeyPartExhaustPolicy

// syncPartExhaustPolicy 把 settings 里的口径同步进判定层（幂等）
//
// 返回当前生效口径，便于调用方（后台只读路由/测试）复用同一条路径。
//
// ## 非法值必须回落而不是拒绝
//
// 判定侧不能因为一个配错的字符串就 panic 或阻塞请求。回落 AnyPart 是
// 唯一不放大资损的方向（少放行最多客诉，多放行是白送），但**必须留下
// 证据**：这条 log 就是管理员排查「我切了怎么没生效」的唯一入口。
func (a *App) syncPartExhaustPolicy() usergrant.PartExhaustPolicy {
	raw := a.SettingGet(SettingKeyPartExhaustPolicy, "")
	if raw == "" {
		// 未配置：回落默认，且**不写回库**。
		// 写回会让「从未配置」与「显式配成默认」变得无法区分，
		// 而需求方明确要求先看数据再决定，保留「未配置」这个事实很重要。
		usergrant.SetPartExhaustPolicy(usergrant.DefaultPartExhaustPolicy)
		// 起点仍要补一次：没有起点时累计计数无法解读（见 markPartExhaustSince）
		if a.SettingGet(SettingKeyPartExhaustSince, "") == "" {
			a.markPartExhaustSince()
		}
		return usergrant.DefaultPartExhaustPolicy
	}
	p, ok := usergrant.ParsePartExhaustPolicy(raw)
	if !ok {
		log.Printf("[grant-policy] settings.%s 的值 %q 不是合法取值（只接受 0 或 1），"+
			"本次已回落为默认口径「%s」。请在后台「系统设置 → 额度包用尽口径」重新选择",
			SettingKeyPartExhaustPolicy, raw, usergrant.PolicyName(usergrant.DefaultPartExhaustPolicy))
		usergrant.SetPartExhaustPolicy(usergrant.DefaultPartExhaustPolicy)
		return usergrant.DefaultPartExhaustPolicy
	}
	old := usergrant.SetPartExhaustPolicy(p)
	if old != p {
		// 只在真的变了时记一条：调度器每分钟调一次，按调用记会把日志刷爆，
		// 而「切换发生在哪一刻」恰恰是要留痕的那件事。
		log.Printf("[grant-policy] 额度包用尽口径已切换：%s → %s（影响：三项任一项耗尽后是否立即停）",
			usergrant.PolicyName(old), usergrant.PolicyName(p))
		a.markPartExhaustSince()
	}
	return p
}

// markPartExhaustSince 记录本次口径生效起点（幂等，只在需要时写库）
//
// ## 为什么必须有这个时间戳
//
// 累计分歧计数（settings.part_exhaust_policy_count）是**跨口径**累加的。
// 管理员切到 Total 观察一周、再切回 AnyPart 时，计数里混着两个时期的数，
// 「切换后能多放行多少」这个结论就不再成立。有了起点，至少能回答
// 「这个数是从什么时候开始数的」，读数的人才知道要不要手动清零。
//
// ## 为什么只在「起点为空」或「刚切换」时写
//
// 调度器每分钟调一次本函数所在的同步流程。无条件 SettingPut 会让 settings
// 表每分钟被写一次（无意义的写放大），而这里要表达的只是两个离散事件。
func (a *App) markPartExhaustSince() {
	ts := a.Now().Format("2006-01-02 15:04:05")
	if err := a.SettingPut(SettingKeyPartExhaustSince, ts); err != nil {
		// 写失败不阻断：起点只影响「读数怎么解读」，不影响判定本身
		log.Printf("[grant-policy] 口径生效起点写入失败（不影响判定）: %v", err)
	}
}

// SyncPartExhaustPolicy 立即把 settings 里的口径同步进判定层
//
// 给后台写路由用：管理员点保存后当场生效，不必等调度器下一轮。
// 判定侧是纯内存原子写，成本可忽略，所以「保存即同步」是免费的。
func (a *App) SyncPartExhaustPolicy() usergrant.PartExhaustPolicy {
	return a.syncPartExhaustPolicy()
}

// PartExhaustPolicy 当前生效口径（判定层的实时值）
//
// 后台只读路由与展示层用它回答「线上现在按哪个口径判」——
// 直接读原子变量而不是再查一次 settings：两者可能差一分钟（见文件头），
// 而管理员真正想知道的是**判定此刻用什么**，不是库里存了什么。
func (a *App) PartExhaustPolicy() usergrant.PartExhaustPolicy {
	return usergrant.CurrentPartExhaustPolicy()
}
