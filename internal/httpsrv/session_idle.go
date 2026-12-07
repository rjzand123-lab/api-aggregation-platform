// 会话空闲超时的口径（2026-12-07 审查修复）。
//
// 从 session.go 拆出（按职责：session.go 是「会话怎么存/怎么发 Cookie」，
// 这里是「多久算过期」这一条策略，且默认值的来龙去脉需要单独写清楚）。
package httpsrv

// sessionIdleDefaultMin 会话空闲超时的默认值（分钟）
//
// 改前默认 0，而 touch 的判据是「timeoutMin > 0 才判过期」，于是**默认永不空闲
// 过期**，只剩 gcLoop 的 24 小时兜底——连「点一下 csrf 拿到的预登录会话」都能
// 活满 24h，管理员被盗号后改密也挡不住旧会话。
//
// 120 分钟是折中：白天连续工作不断线，离开两小时后才要求重新登录；会话 Cookie
// 本身关浏览器即失效，剩下的风险窗只有「标签页一直开着」。
//
// 管理员可用 settings.session_idle_timeout 覆盖（分钟）。0/负数**不再表示永久**，
// 而是非法值 → 回退本默认，避免「配置手滑 0」把全站会话变成永不失效。
const sessionIdleDefaultMin = 120

// sessionIdleTimeoutMin 当前生效的空闲超时（分钟；恒 > 0）
//
// 0 与负数按非法值处理并回退默认值，**不是**「永久」。这条约束必须留在读侧：
// 写侧（adminSettingsSessionSet）已拒绝 <1，但库里可能存有历史配置或人工改的 0。
func (s *Server) sessionIdleTimeoutMin() int {
	n := s.App.SettingInt("session_idle_timeout", sessionIdleDefaultMin)
	if n <= 0 {
		return sessionIdleDefaultMin
	}
	return n
}
