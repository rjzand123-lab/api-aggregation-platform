// 分项包的「用尽」判定口径（2026-12-06）。
//
// 单独成文件的原因：这是本包唯一带**产品取舍**的判定，改它等于改产品
// 规则，不该和「分项额度怎么算」混在一个文件里被顺手改掉。
// 另一层考虑是行数：grant_parts.go 加入策略后到了 290 行，超 240 死线。
//
// ## 2026-12-06 补充：口径从「改代码的包级开关」变成「可运营配置」
//
// 原先它只能改源码重编译。需求方要求「可运营、可观测、可回退」，于是：
//
//	配置来源  settings.part_exhaust_policy（0=任一项满 / 1=等价总量）
//	热更新    由 app 层同步进本文件的原子变量（见 app/partexhaust_policy.go）
//	并发安全  判定侧 atomic.Load，写入侧 atomic.Swap
//
// 为什么必须换成原子变量而不是普通 int：改配置是**运行期**动作，而
// Exhausted() 在 Active() 里对每个批次调一次、一次请求能调到几十次。
// 用普通 int 就是数据竞争（go test -race 直接报红），加一把锁又会让这条
// 热路径多一次互斥。atomic.Int32 在 amd64 上就是一条普通 load，代价可忽略。
package usergrant

import (
	"strings"
	"sync/atomic"
)

// PartExhaustPolicy 分项包的「用尽」判定口径（2026-12-06 可切换）
//
// ## 两种口径的取舍（务必读，选错了是客诉或资损）
//
// 三项额度彼此**不能顶替**（命中额度付不了输出），但用户的实际用法是
// 严重偏科的，所以「哪个分项先耗尽」完全取决于他怎么用：
//
//	初级包 10 元 = 命中 45,226,130 / 未命中 4,271,357 / 输出 753,769
//
//	纯生成代码（几乎不读长上下文）→ 输出 75 万先耗尽，
//	    而命中 4522 万、未命中 427 万一点没用
//	项目实测画像（命中 96.4% / 未命中 3.5% / 输出 0.5%）→ 命中先耗尽
//	    （命中用量 9640 万 = 额度的 213%）
//
// 于是：
//
//	PolicyAnyPart（当前生产默认）
//	    任一项满即算用尽。**安全**：不会出现「某分项早已为 0 却还在放行」
//	    的窗口，每一次调用都能被三项额度真实覆盖。代价是偏科用户极早停摆
//	    （只输出 75 万就没了），且用户看到「买了 5025 万 token」无法理解。
//	    与产品规则 3.3「三项中任一项不足即视为包用尽」逐字一致。
//
//	PolicyTotal
//	    三项折算成等价总量，总量扣完才算用尽。三项因此可以互相「顶替」，
//	    偏科用户不会极早停摆，体感与「买了 5025 万 token」一致。
//	    代价是存在一个窗口：输出额度为 0 后仍会放行，此时该次调用的输出量
//	    扣不进任何批次 → 落进 Leftover → 由上层决定白送还是转余额。
//	    这个窗口的规模 = min(等价总量余量, 已耗尽分项的实际用量)，
//	    对偏科用户可能很大（纯输出用户能一直跑到总量耗尽）。
//
// 默认保持 PolicyAnyPart：出错方向是少放行（用户可感知、可反馈），
// 而 PolicyTotal 的窗口是无声的（用户不知道自己在用别项额度付输出）。
// 切换由需求方决定，不要在代码里单方面改默认。
type PartExhaustPolicy int

const (
	// PolicyAnyPart 任一分项满即算用尽（默认，安全优先）
	PolicyAnyPart PartExhaustPolicy = 0
	// PolicyTotal 三项折算等价总量，总量扣完才算用尽（友好优先）
	PolicyTotal PartExhaustPolicy = 1
)

// DefaultPartExhaustPolicy 生产默认口径
//
// 保持 PolicyAnyPart：见 PartExhaustPolicy 的取舍说明，
// 改这个值等于改产品规则，必须由需求方确认后再动。
const DefaultPartExhaustPolicy = PolicyAnyPart

// SettingKeyPartExhaustPolicy settings 表里保存口径的键名
//
// 放在本包而不是 app 包：它是**本包判定语义**的配置项，键名与取值域
// 应该跟着判定走；app 层只负责「把库里的字符串搬过来」，不解释它。
// 好处是将来若把判定搬进别的包，配置项不会留在旧包变成孤儿。
const SettingKeyPartExhaustPolicy = "part_exhaust_policy"

// partPolicy 当前生效口径
//
// 显式初始化成 DefaultPartExhaustPolicy 而不是依赖零值：零值恰好是
// PolicyAnyPart，但那是**巧合**。若哪天默认值改成 PolicyTotal，零值
// 初始化会让「未配置」静默变成 AnyPart —— 一个没人发现的语义漂移。
var partPolicy = func() *atomic.Int32 {
	p := &atomic.Int32{}
	p.Store(int32(DefaultPartExhaustPolicy))
	return p
}()

// CurrentPartExhaustPolicy 当前生效口径（并发安全，热路径可放心调）
func CurrentPartExhaustPolicy() PartExhaustPolicy {
	return PartExhaustPolicy(partPolicy.Load())
}

// SetPartExhaustPolicy 设置用尽判定口径（返回旧值，便于测试还原）
//
// 用 Swap 而不是「先读再写」：两个并发写会丢失其中一个的旧值，
// 而调用方（app 层的配置同步）恰好依赖旧值做「值变了才记日志」的判断。
func SetPartExhaustPolicy(p PartExhaustPolicy) PartExhaustPolicy {
	return PartExhaustPolicy(partPolicy.Swap(int32(p)))
}

// ParsePartExhaustPolicy 解析配置值（ok=false 表示不是合法取值）
//
// ## 只接受 "0" / "1"
//
// 不额外接受 "anypart" / "total" 这类别名：配置只有后台一个写入口
// （下拉框写 0/1），多一种写法就多一种「两个值含义相同但字面不同」的
// 数据，排查时要多问一句「你这儿填的是哪种」。空串按「未配置」处理，
// 由调用方决定回落（见 app/partexhaust_policy.go）——本函数不替它猜。
func ParsePartExhaustPolicy(s string) (PartExhaustPolicy, bool) {
	switch strings.TrimSpace(s) {
	case "0":
		return PolicyAnyPart, true
	case "1":
		return PolicyTotal, true
	}
	return DefaultPartExhaustPolicy, false
}

// PolicyName 口径的展示名（后台下拉与日志用）
func PolicyName(p PartExhaustPolicy) string {
	if p == PolicyTotal {
		return "等价总量用尽（三项可互相顶替）"
	}
	return "任一项满即用尽（安全优先）"
}

// partExhaustAny 任一分项满即算用尽（AnyPart 口径的判据）
//
// 三项全满不算用尽：输出额度耗尽后每次调用都扣不动输出，
// 那部分全部落进「未覆盖量」，而用户看到的包还剩一大截。
func (g *Grant) partExhaustAny() bool {
	if g == nil {
		return true
	}
	rem := g.PartRemain()
	return rem.Hit <= 0 || rem.Miss <= 0 || rem.Out <= 0
}

// partExhaustTotal 三项折算等价总量扣完才算用尽（Total 口径的判据）
func (g *Grant) partExhaustTotal() bool {
	if g == nil {
		return true
	}
	return g.partTotalRemain() <= 0
}

// Exhausted 额度是否已用尽（分项包按当前口径判定）
//
// ## 为什么历史包与分项包必须分开判
//
// 历史包只有单列 token_limit，没有「三项」的概念，任何分项口径对它
// 都不适用；硬套会让存量包的可用量突变（见 app/migrate_grant_parts.go）。
//
// ## 非法口径值为什么回落 AnyPart 而不是报错
//
// 这里读到的是 int32，理论上只可能是 0/1（写入侧 Parse 已拦）。
// 万一有脏值（比如别处直接写了 7），按 AnyPart 处理是**唯一不放大资损**
// 的方向：少放行最多是客诉，多放行是白送。
func (g *Grant) Exhausted() bool {
	if g == nil {
		return true
	}
	if g.HasParts() {
		if CurrentPartExhaustPolicy() == PolicyTotal {
			return g.partExhaustTotal()
		}
		return g.partExhaustAny()
	}
	if g.TokenLimit <= 0 {
		return false
	}
	return g.TokenUsed >= g.TokenLimit
}

// partTotalRemain 三项剩余折成的等价总量（PolicyTotal 口径的判据）
//
// 折成等价总量而不是直接相加：三项单价差 176 倍，直接相加会让
// 「输出剩 1 token」与「命中剩 1 token」等价，总量口径就失去了意义。
// 换算口径见 EquivalentTokens（基准成色下恒等于原始 token 数）。
func (g *Grant) partTotalRemain() int64 {
	return EquivalentTokens(g.PartRemain())
}
