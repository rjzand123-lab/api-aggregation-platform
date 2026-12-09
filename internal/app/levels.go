// 档位、运行期调试开关与用户额度（对齐 PHP common/levels.php）。
//
// 含：档位判定、调试开关读写（settings 表 + runtime/debug.on 双写）、
// 以及管理员手动调额（BalanceAdjust）。
//
// 关联：tiers.go（档位常量）、settings.go（配置读写）、httpsrv/debug.go（开关生效点）。
package app

import "os"

func osWriteFile(p string, b []byte, m os.FileMode) error { return os.WriteFile(p, b, m) }

func osRemove(p string) error { return os.Remove(p) }

// LevelName 用户等级名（与前端 KeyTiers.LEVELS 逐位一致）
//
// **两级**（2026-12-04 压缩）：0 免费 / 1 付费。
//
// 历史沿革（务必读，否则会误以为数据错乱）：
//   - 原为五级「初级/中级/高级/赞助/特权」，2026-11-27 压成四级
//     （初级/中级/高级/最高），本次再压成两级。
//   - 为什么能压成两级：等级**本来就不授予档位权限**（权限只来自
//     密钥勾选 + 额度包，见 auth_part2.go 的 2026-11-27 口径修正），
//     它历史上只剩两个用途——跨档倍率的起点、限速档位。
//   - 跨档倍率本次一并取消（见 crosstier.go），限速改按两级取值
//     （见 rpmtier.go），于是「中级/高级/最高」三个中间档没有任何
//     行为差异，留着只会让用户困惑「中级和高级到底差在哪」。
//
// 越界值一律回落「免费」：宁可少给权限，也不让脏数据意外提权。
func LevelName(level int) string {
	if level >= LevelPaid {
		return "付费"
	}
	return "免费"
}

// 两级等级取值
//
// 付费只有一个值，不再分「中级/高级/最高」：用户要区分「能用哪些模型、
// 有多少量」靠的是**额度包的档位与额度**，而不是等级。等级只回答
// 一个二选一问题：这个人有没有付过钱。
const (
	// LevelFree 免费用户：只能调免费模型，每天有免费 token 额度
	LevelFree = 0
	// LevelPaid 付费用户：可调全档位模型，走余额或 Token Plan
	LevelPaid = 1
)

// LevelMax 最高等级值（两级体系的顶格）
//
// 反代权限、跨档倍率等「顶格特权」判定统一引用本常量，
// 禁止再散落写死数字。
const LevelMax = LevelPaid

// UserAllowedTierMask 某用户可创建的档位掩码
//
// ## 2026-12-08：参数语义从「用户等级」改成「用户可建密钥档位」
//
// 需求方原话：「我们现在把用户的等级恒定为一，他无论如何都没办法去
// 修改用户等级了，像特权那些就在管理员后台另加字段就好了」。
//
// 等级恒定为一后，本函数若仍读 users.level，所有人都会走 `>= LevelPaid`
// 分支拿到全档位 15——于是所有人的密钥都是最高档，**跨档加价恒为 ×1.0**，
// 按量付费的跨档收入一次性归零。那与「跨档这些还存在」正好相反。
//
// 所以「能建多高的密钥」改由 users.key_tier_level 承载
// （见 migrate_usertier.go），参数就是那个 0..3 的档位序号：
//
//	0 初级 → 仅 bit0（调高档模型照常 ×1.3 / ×1.6 / ×2.0）
//	1 中级 → bit0-1
//	2 高级 → bit0-2
//	3 最高 → 全档位 15（不再有跨档加价）
//
// 为什么初级也给 bit0 而不是 0：档位掩码是「能调哪些源」的白名单，
// 给 0 会让用户连免费模型都调不到。bit0 的源里既有免费模型也有
// 收费模型，收费的那些由「余额/额度包」在计费侧拦住，不在权限侧拦。
//
// 越界值一律回落初级：这是**会直接决定加价倍率**的输入，
// 脏数据方向必须是「多收」而不是「少收」。
func UserAllowedTierMask(tierLevel int) int {
	if tierLevel >= TierMax {
		return 15
	}
	if tierLevel <= 0 {
		return 1
	}
	// 0..2 档：低 (tierLevel+1) 位全开
	return (1 << uint(tierLevel+1)) - 1
}

// RoundTo 四舍五入到指定小数位
func RoundTo(v float64, dec int) float64 { return roundTo(v, dec) }

// MaxInt 两数取大
func MaxInt(a, b int) int { return maxInt(a, b) }

// ThrottleFail 记录一次失败并返回窗口内累计次数
func (a *App) ThrottleFail(key string) int {
	a.RateHit(key, "win")
	row, err := a.DB.QueryRow("SELECT count FROM rate_counters WHERE ckey = ? AND period = ?", key, "win")
	if err != nil {
		return 0
	}
	return intOf(row, "count")
}

// RegisterValidatePassword 注册/建号密码校验（与 PHP register_validate_password 一致）
// 返回空串表示通过，否则返回可展示的错误文案。
func RegisterValidatePassword(password string) string {
	if len(password) < 8 || len(password) > 72 {
		return "密码须为 8-72 个字符"
	}
	hasLetter, hasDigit := false, false
	for i := 0; i < len(password); i++ {
		c := password[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			hasLetter = true
		}
		if c >= '0' && c <= '9' {
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return "密码必须同时包含字母和数字"
	}
	return ""
}

// AtoiSafe 宽松整型解析（导出给 http 层用）
func AtoiSafe(s string) int { return atoiSafe(s) }

// BalanceAdjustPart 管理端调整余额，可指定「其中多少计入赠送额度」与赠送有效期
//
// 与 BalanceAdjust 的区别：后者无法表达「赠送」语义（grant_part 恒为 0），
// 而后台调整弹窗有 recharge/grant/reduce 三种动作，必须能分别落到
// 普通余额与赠送余额两个口袋，否则「赠送」会变成普通充值。
//
// delta      带符号的总额变动（正=入账，负=扣减）
// grantPart  入账中计入赠送余额的部分（仅 delta>0 时有意义）
// expireDays 赠送有效期天数，0 = 永久
//
// 返回 error（2026-12-09 起）：此前直接丢弃 billingApply 的返回值，于是
// uid 指向不存在的用户 / 入账 SQL 失败时，管理端仍收到 ok:true、changed:0，
// 管理员看到「成功」而实际一分未动。错误时不再写审计账本（没发生的事不记）。
func (a *App) BalanceAdjustPart(userID int, delta, grantPart float64, expireDays int, remark, operator string) error {
	if remark == "" {
		remark = "管理员调整"
	}
	// 审计快照在入账前读（入账后 before 就等于 after 了）
	before := a.SnapshotOf(userID)
	if err := a.billingApply(userID, delta, "adjust", remark, operator, billingMeta{
		GrantPart:  grantPart,
		ExpireDays: expireDays,
	}, false); err != nil {
		return err
	}
	// 只有管理员主动调整才进账本；余额互转由 BalanceConvert 自己记。
	a.AuditWriteAfter(userID, AuditTypeAdjust, delta, before,
		remark, operator, "adjust", "")
	return nil
}

// UserBalance 读用户当前余额（用户不存在或读失败返回 0）
//
// 供调用方在调整前后取值算「本次变动了多少」，避免依赖前端自己加减。
func (a *App) UserBalance(userID int) float64 {
	if userID <= 0 {
		return 0
	}
	row, err := a.DB.QueryRow("SELECT balance FROM users WHERE id = ? LIMIT 1", userID)
	if err != nil || row == nil {
		return 0
	}
	return floatOf(row, "balance")
}

// RuntimeDebugOn / SetRuntimeDebug 等调试开关已拆到 runtimedebug.go
// （它们与用户等级无关，只是历史上同源于 PHP 的 common/levels.php）。
