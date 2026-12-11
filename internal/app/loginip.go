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
	"net"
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

// LoginIPChanged 本次登录 IP 与上一次是否**换了地方**（用于异地登录提示）
//
// 判据是「网段」而不是「单个地址」（2026-12-11 修）：
//
//	初版写成 last != prev，即两个地址不同就报警。这在真实网络里等于天天报警：
//	家宽、手机流量的出口 IP 是按段分配的，重启光猫、切换基站、运营商重新
//	拨号都会换一个同段内的地址（如 61.170.77.45 → 61.170.77.102）。
//	把这种正常漂移报成「异地登录」，用户两天就学会无视这条警告——
//	而警告的全部价值就是让他注意到，无视等于没有。
//
// 所以比的是段：IPv4 取 /24（同一片 256 个地址，通常同一个小区/同一台
// 机房出口），IPv6 取 /64（一个用户通常拿到一整个 /64 前缀）。
// 跨段才提示，同段内换地址不提示。
//
// 判空口径：任意一侧为空时返回 false——首次登录没有「上一次」可比，
// 此时提示「你从新地点登录」只会让新用户困惑。
func LoginIPChanged(user map[string]any) bool {
	last := strOf(user, "last_login_ip")
	prev := strOf(user, "prev_login_ip")
	if last == "" || prev == "" {
		return false
	}
	return !SameIPSegment(last, prev)
}

// SameIPSegment 两个 IP 是否属于同一网段（IPv4 /24、IPv6 /64）
//
// 为什么段长写死而不是做成设置项：这条判据只服务于「要不要给用户弹一条
// 提示」，调粗调细的收益都很小，而多一个设置项就多一处「改了不生效」的
// 可能。真正需要按段做严格限制的是限速（见 rpm.go），那里的段长才值得可配。
//
// 解析失败时按「不同段」处理：宁可多提示一次，也不要因为脏数据
// 把真正的异地登录静默吞掉。
func SameIPSegment(a, b string) bool {
	na := IPNormalize(a)
	nb := IPNormalize(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	pa := net.ParseIP(na)
	pb := net.ParseIP(nb)
	if pa == nil || pb == nil {
		return false
	}
	// 一个 IPv4 一个 IPv6：不可能是同一段
	if (pa.To4() != nil) != (pb.To4() != nil) {
		return false
	}
	bits := 64
	if pa.To4() != nil {
		bits = 24
	}
	// 用前缀掩码比较而不是切字符串：IPv6 有压缩写法（::1 与 0:0:0:0:0:0:0:1
	// 是同一个地址），字符串前缀比对会漏判。
	_, netA, err := net.ParseCIDR(na + maskSuffix(bits))
	if err != nil {
		return false
	}
	return netA.Contains(pb)
}

// maskSuffix 拼出 CIDR 后缀（24 → "/24"）
//
// 单独成函数只为让上面那段读起来是「取 /24」而不是一串字符串拼接。
func maskSuffix(bits int) string {
	return "/" + Itoa(bits)
}
