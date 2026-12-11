// 登录来源 IP 的记录与对比（2026-12-11 需求：登录 IP 要能看到）。
//
// ## 为什么登录 IP 不能只记「本次」
//
// 单独一个 IP 是没法判读的：用户看到「203.0.113.7」既不知道自己是不是被
// 盗号，也不知道该不该在意。只有把「本次」与「上一次」并排，才能回答
// 「这次登录是不是换了个地方」——这正是异地登录提醒的全部意义。
//
// 所以写入时做一次滚动：
//
//	prev_login_ip ← last_login_ip（上一次的）
//	last_login_ip ← 本次
//	last_login_at ← 本次时间
//
// ## 为什么用「成功才写」
//
// 写入点在登录**校验通过之后**。失败尝试不写这一列：否则攻击者用别人的
// 账号连错五次密码，就能把「上一次登录 IP」冲成自己的地址，掩盖真实痕迹。
// 失败尝试的留痕在 rate_counters 里（见 adminloginguard.go），两者职责不同。
//
// ## 为什么 IP 长度用 varchar(45)
//
// IPv6 最长 45 字符（含 IPv4 映射形式）。IPNormalize 已去掉端口与方括号，
// 所以 45 足够；写库前再按 45 截一次，防止异常输入把列写爆（MySQL 非严格
// 模式下超长会被静默截断，截断后的 IP 看起来仍然合法，比报错更难发现）。
package app

import (
	"log"
)

// RecordLoginIP 记录一次成功登录的来源 IP（滚动 prev ← last）
//
// 失败只写日志、不返回错误：登录已经成功，来源留痕失败不该让用户登不进来。
func (a *App) RecordLoginIP(userID int, ip string) {
	if userID <= 0 {
		return
	}
	clean := TruncRunes(IPNormalize(ip), 45)
	// 单条 UPDATE 里完成滚动：先读旧值再写两条语句会产生「读到旧值后被并发
	// 登录插队」的窗口，而 MySQL 的赋值在单条语句内是左到右顺序求值的
	// ——先写 prev = last_login_ip 时读到的仍是旧值，随后 last_login_ip 才被覆盖。
	if _, _, err := a.DB.Exec(
		`UPDATE users
		    SET prev_login_ip = last_login_ip,
		        last_login_ip = ?,
		        last_login_at = NOW()
		  WHERE id = ?`, clean, userID); err != nil {
		log.Printf("[login-ip] 记录登录来源失败（不影响登录本身）user=%d ip=%s: %v", userID, clean, err)
	}
}

// LoginIPChanged 本次登录 IP 与上一次是否不同（用于前端「异地登录」提示）
//
// 判空口径：任意一侧为空时返回 false——首次登录没有「上一次」可比，
// 此时提示「你从新地点登录」只会让新用户困惑。
func LoginIPChanged(user map[string]any) bool {
	last := strOf(user, "last_login_ip")
	prev := strOf(user, "prev_login_ip")
	if last == "" || prev == "" {
		return false
	}
	return last != prev
}
