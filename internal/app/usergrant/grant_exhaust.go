// 分项包的「用尽」判定口径（2026-12-06）。
//
// 单独成文件的原因：这是本包唯一带**产品取舍**的判定，改它等于改产品
// 规则，不该和「分项额度怎么算」混在一个文件里被顺手改掉。
// 另一层考虑是行数：grant_parts.go 加入策略后到了 290 行，超 240 死线。
package usergrant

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

// partPolicy 当前生效口径（包级开关，测试可临时改写）
//
// 用包级变量而不是 Grant 字段：口径是**产品决策**，不该随每行数据漂移
// ——若存在库里，管理员改一行数据就能改变整包的停摆语义，事后无从追溯。
var partPolicy = DefaultPartExhaustPolicy

// SetPartExhaustPolicy 设置用尽判定口径（返回旧值，便于测试还原）
func SetPartExhaustPolicy(p PartExhaustPolicy) PartExhaustPolicy {
	old := partPolicy
	partPolicy = p
	return old
}

// Exhausted 额度是否已用尽（分项包按 partPolicy 口径判定）
//
// ## 为什么历史包与分项包必须分开判
//
// 历史包只有单列 token_limit，没有「三项」的概念，任何分项口径对它
// 都不适用；硬套会让存量包的可用量突变（见 app/migrate_grant_parts.go）。
//
// ## PolicyAnyPart 为什么不是「三项全满」
//
// 三项各自独立扣，任一项耗尽后该分项就再也扣不动了。若要求三项全满
// 才算用尽，会出现：输出额度早已耗尽、命中额度还剩 80% 的包继续放行，
// 输出那部分全部落进「未覆盖量」，而用户看到的包还剩一大截。
func (g *Grant) Exhausted() bool {
	if g == nil {
		return true
	}
	if g.HasParts() {
		switch partPolicy {
		case PolicyTotal:
			return g.partTotalRemain() <= 0
		default:
			rem := g.PartRemain()
			return rem.Hit <= 0 || rem.Miss <= 0 || rem.Out <= 0
		}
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
