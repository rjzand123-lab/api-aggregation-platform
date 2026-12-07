// 管理员登录限速：IP 与账号两个维度分别计数（2026-12-07 审查修复）。
//
// 背景：旧实现只按 IP 计（adminapi_part3.go 的 throttleLocked("admin", ip)），
// 管理员账号密码又是长期不变的，于是「换 IP 撞同一个账号」没有任何上限——
// 分布式暴力破解可以无限次尝试。这里改成 IP + username 双计数，
// **任一维度在当前窗口内达到阈值即拒绝**，错误文案保持不变（仍回 429）。
//
// 键长约束：rate_counters.ckey 是 varchar(50)。直接把 IPv6（最长 45）或长用户名
// 拼进去会超过 50，被 MySQL 静默截断——截断后不同主体共用一个计数器，既可能
// 误锁正常管理员，也可能让攻击者利用碰撞绕过。因此两个维度都用
// sha256 的前 8 字节（16 个 hex 字符）做定长摘要，键稳定在 40 字符以内。
//
// 窗口：用 Unix 秒 / 900 得到真正的 15 分钟分桶。旧 throttleKey 用
// Format("2006010215")（只到小时）实际是整点分桶，与本处「15 分钟」文案不符；
// 这条新链路按真实 15 分钟分桶（管理员登录独立计数，不与其它动作混用）。
package httpsrv

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"strconv"
	"strings"
	"time"
)

// adminLoginThreshold 单窗口内允许的失败次数上限。
const adminLoginThreshold = 5

// shortHash 取 sha256 前 8 字节的 hex（16 字符），用于把任意长度的 IP/用户名
// 压成固定长度、无分隔符冲突的键片段。
func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// adminLoginThrottleKeys 返回管理员登录两个维度的限速键：
//
//	thr:admin:ip:<sha256(ip)[:16]>:<unixSec/900>
//	thr:admin:usr:<sha256(lower(trim(username)))[:16]>:<unixSec/900>
func adminLoginThrottleKeys(ip, username string) (ipKey, usrKey string) {
	w := strconv.FormatInt(time.Now().Unix()/900, 10)
	return "thr:admin:ip:" + shortHash(ip) + ":" + w,
		"thr:admin:usr:" + shortHash(strings.ToLower(strings.TrimSpace(username))) + ":" + w
}

// adminLoginLocked 任一维度达到阈值即返回 true（拒绝本次登录）。
//
// **查询失败按「已锁定」处理（fail-closed）** —— 2026-12-07 审查修复。
// 改前 err != nil 就 continue（该维度无计数）：数据库不可用/被占满的那个窗口里，
// 管理员登录爆破完全无拦，而这恰好是最该拦的时候（管理员账号是最高价值目标）。
// 代价：DB 故障时管理员先看到 429 而不是「服务不可用」；但 DB 故障时本来
// 也验不了密码（verifyAdminCredential 直接查库），先挡住是安全的。
// 必须留日志：否则运维只看到 429，不知道根因是 DB。
func (s *Server) adminLoginLocked(ip, username string) bool {
	ipKey, usrKey := adminLoginThrottleKeys(ip, username)
	for _, k := range []string{ipKey, usrKey} {
		row, err := s.App.DB.QueryRow(
			"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?", k, "win")
		if err != nil {
			log.Printf("[admin_login] 查询限速计数失败，按已锁定处理: %v", err)
			return true
		}
		if intOfAny(row, "count") >= adminLoginThreshold {
			return true
		}
	}
	return false
}

// adminLoginFail 两个维度各计一次失败。
func (s *Server) adminLoginFail(ip, username string) {
	ipKey, usrKey := adminLoginThrottleKeys(ip, username)
	s.App.ThrottleFail(ipKey)
	s.App.ThrottleFail(usrKey)
}

// adminLoginClear 登录成功后清掉两个维度的计数（失败计数仍在成功后清零）。
func (s *Server) adminLoginClear(ip, username string) {
	ipKey, usrKey := adminLoginThrottleKeys(ip, username)
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ipKey)
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", usrKey)
}
