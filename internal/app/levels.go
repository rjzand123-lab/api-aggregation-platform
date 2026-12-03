// 档位、运行期调试开关与用户额度（对齐 PHP common/levels.php）。
//
// 含：档位判定、调试开关读写（settings 表 + runtime/debug.on 双写）、
// 以及管理员手动调额（BalanceAdjust）。
//
// 关联：tiers.go（档位常量）、settings.go（配置读写）、httpsrv/debug.go（开关生效点）。
package app

import (
	"os"
	"path/filepath"
)

func osWriteFile(p string, b []byte, m os.FileMode) error { return os.WriteFile(p, b, m) }

func osRemove(p string) error { return os.Remove(p) }

// LevelName 用户等级名（与前端 KeyTiers.LEVELS 逐位一致）
//
// **四级**（2026-11-27 压缩）：0 初级 / 1 中级 / 2 高级 / 3 最高。
//
// 历史沿革（务必读，否则会误以为数据错乱）：
//   - 原为五级「初级/中级/高级/赞助/特权」，其中 level=3「赞助」在代码里
//     只影响折扣系数（0.7），没有任何独立权限，属于空档；
//   - 「特权」（原 level=4）是反代权限的唯一门槛，现改为**独立 flag**
//     users.is_contributor（贡献者），不再占用等级位；
//   - 故 level=3 由「赞助」升为「最高」，原 level=4 的历史数据迁移到
//     level=3（见 migrate_levels.go 的 levelCompact 迁移）。
//
// 越界值一律回落「初级」：宁可少给权限，也不让脏数据意外提权。
func LevelName(level int) string {
	switch level {
	case 0:
		return "初级"
	case 1:
		return "中级"
	case 2:
		return "高级"
	case 3:
		return "最高"
	default:
		return "初级"
	}
}

// LevelMax 最高等级值（四级体系的顶格）
//
// 反代权限、跨档倍率等「顶格特权」判定统一引用本常量，
// 禁止再散落写死数字 3 或历史遗留的 4。
const LevelMax = 3

// UserAllowedTierMask 某等级用户可创建的档位掩码
//
// 四级体系（2026-11-27 起）：
//
//	0=初级 → 仅初级档(bit0)
//	1=中级 → 初级+中级(bit0,1)
//	2=高级 → 初级+中级+高级(bit0,1,2)
//	3=最高 → 全档位(15)，含专享档(bit3)
//
// 注意：原实现里 level>=2 就给全 15（含 bit3 付费档），那是五级体系下
// 「高级=原最高」的遗留口径。四级体系必须逐级递进，否则「初级调最高 ×2」
// 的跨档倍率永远触发不到——用户本来就有全档位权限了。
func UserAllowedTierMask(level int) int {
	switch {
	case level >= LevelMax:
		return 15
	case level == 2:
		return 7
	case level == 1:
		return 3
	default:
		return 1
	}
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

// BalanceAdjust 管理端手工调整余额（正=入账 负=扣减）
//
// 已无调用点（当前管理端走 BalanceAdjustPart，因为调整弹窗需要
// 「其中多少计入赠送」的能力）。保留为对外语义完整的入口，但**改为委托**
// 给 BalanceAdjustPart——否则将来有人从这里调额，会绕过审计账本与赠送批次，
// 出现「钱变了但账本没记」的静默缺口。
func (a *App) BalanceAdjust(userID int, delta float64, remark, operator string) {
	a.BalanceAdjustPart(userID, delta, 0, 0, remark, operator)
}

// BalanceAdjustPart 管理端调整余额，可指定「其中多少计入赠送额度」与赠送有效期
//
// 与 BalanceAdjust 的区别：后者无法表达「赠送」语义（grant_part 恒为 0），
// 而后台调整弹窗有 recharge/grant/reduce 三种动作，必须能分别落到
// 普通余额与赠送余额两个口袋，否则「赠送」会变成普通充值。
//
// delta      带符号的总额变动（正=入账，负=扣减）
// grantPart  入账中计入赠送余额的部分（仅 delta>0 时有意义）
// expireDays 赠送有效期天数，0 = 永久
func (a *App) BalanceAdjustPart(userID int, delta, grantPart float64, expireDays int, remark, operator string) {
	if remark == "" {
		remark = "管理员调整"
	}
	// 审计快照在入账前读（入账后 before 就等于 after 了）
	before := a.SnapshotOf(userID)
	a.billingApply(userID, delta, "adjust", remark, operator, billingMeta{
		GrantPart:  grantPart,
		ExpireDays: expireDays,
	}, false)
	// 只有管理员主动调整才进账本；余额互转由 BalanceConvert 自己记。
	a.AuditWriteAfter(userID, AuditTypeAdjust, delta, before,
		remark, operator, "adjust", "")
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

// RuntimeDebugOn 运行期调试开关是否开启
//
// 双写任一为真即视为开启（与 SetRuntimeDebug 的写入方式对称）：
//  1. settings 表的 debug_runtime（后台按钮的主存储）
//  2. runtime/debug.on 标记文件（运维可直接 touch/rm 切换，无需进后台）
//
// 为什么必须读文件：早期实现只写不读，文件成了永久无人读取的死代码——
// 运维按注释「touch runtime/debug.on 即可开启调试」操作后毫无效果，
// 排查时还会误判「开关坏了」。这里补上读取，让写入的两处都真正生效。
func (a *App) RuntimeDebugOn() bool {
	if row, err := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey = 'debug_runtime' LIMIT 1"); err == nil && row != nil {
		if strOf(row, "svalue") == "1" {
			return true
		}
	}
	return a.debugFileOn()
}

// debugFileOn runtime/debug.on 标记文件是否存在（运维手动开关通道）
func (a *App) debugFileOn() bool {
	if a.Cfg.RuntimeDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(a.Cfg.RuntimeDir, "debug.on"))
	return err == nil
}

// SetRuntimeDebug 切换运行期调试开关
//
// 与 PHP 一致：落 settings 表 + runtime/debug.on 文件双写，任一为真即 DEBUG。
func (a *App) SetRuntimeDebug(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := a.SettingPut("debug_runtime", v); err != nil {
		return err
	}
	path := filepath.Join(a.Cfg.RuntimeDir, "debug.on")
	if on {
		// 目录不存在时先建：RuntimeDir 是按二进制位置推导的，换个部署路径
		// （或二进制被放到别处调试）就可能还没建好，直接写会「保存失败」。
		if err := os.MkdirAll(a.Cfg.RuntimeDir, 0755); err != nil {
			return err
		}
		return osWriteFile(path, []byte("1\n"), 0644)
	}
	_ = osRemove(path)
	return nil
}
