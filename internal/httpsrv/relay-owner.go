// 反代渠道接口的「源归属」校验（2026-11-26 新增）。
//
// 背景：这些接口（签到 / 积分 / 探测 / 登录）原本只服务管理端，内部一律写
// `WHERE id = ? AND user_id IS NULL` —— 只认全局源，用户自有源（user_id=N）
// 永远匹配不到，因此「不可能越权」但也「不可能给用户用」。

//
// 现在要开放给用户端（用户可建自己的反代渠道），`user_id IS NULL` 这个
// 条件就必须放宽成「全局源 或 当前登录用户自己的源」；管理端（userID == 0）
// 可查看并管理所有源（含用户自建源）。**这是唯一的越权关卡**：
//

//	放宽成 `id = ?`            → 🔴 用户 A 传 B 的 source_id 就能读/改 B 的凭据
//	放宽成 `user_id IS NULL OR user_id = ?`（本文件） → ✅ 用户端只能碰自己的源
//
// 为什么收口成一个函数而不是各处手写 SQL：这类接口有十余个（签到、积分刷新、
// 积分设置、探测、Trae 登录轮询、模型导入…），逐个手写必然漏改，

// 而漏改一处就是水平越权。调用方只传 sid 与当前用户，判定逻辑只在这里。
package httpsrv

import "aiapigo/internal/app"

// relaySourceOwner 反代源归属判定结果
type relaySourceOwner struct {
	// Exists 源是否存在（不存在或已删除 → false）
	Exists bool
	// Global 是否为管理端全局源（api_sources.user_id IS NULL）
	Global bool
	// Owned 是否为该用户自己的源
	Owned bool
	// Protocol 源协议（用于后续「该协议是否支持该操作」的判断）
	Protocol string
	// Name 源名称（错误提示里给出可读标识）
	Name string
}

// relaySourceFor 取源并判定归属
//
// userID 传 0 / 负数表示「只允许全局源」（管理端调用方的语义不变，
// 因此管理端所有调用点可以原样迁移到本函数而不改变行为）。
//

// 安全说明：本函数只做**读**判定，不修改任何数据；调用方必须在真正执行
// 操作前先拿到 ok=true，否则一律按 404 处理（不区分「不存在」与「无权」，
// 避免通过错误差异探测他人源 ID 是否存在）。
func (s *Server) relaySourceFor(sourceID, userID int) (relaySourceOwner, bool) {
	var out relaySourceOwner
	if sourceID <= 0 {
		return out, false
	}
	row, err := s.App.DB.QueryRow(
		"SELECT id, user_id, protocol, name FROM api_sources WHERE id = ?", sourceID)
	if err != nil || row == nil {
		return out, false
	}
	out.Exists = true
	out.Protocol = strOf(row, "protocol")
	out.Name = strOf(row, "name")

	// user_id 为 NULL（或历史遗留的 0）＝ 管理端全局源
	//
	// **只有管理端（userID == 0）可以操作全局源。**
	//
	// 这里曾经写成「无条件 return true」，而所有 handler 都调本函数，

	// 等于**用户端也能操作管理员的全局渠道**——用户传一个全局源 ID
	// （如 Trae/WorkBuddy 的 source_id）就能让管理员的账号被签到、被刷新积分，
	// 更严重的是 relayCredential 会解密并返回**管理员的上游凭据**。
	// 这是本次改动里最危险的一处，现已按 ownerUID 区分。
	owner := app.IntPtrOf(row, "user_id")
	if owner == nil || *owner == 0 {
		if userID != 0 {
			// 用户端碰全局源：一律按「不存在」处理，不泄露该源存在
			return out, false
		}
		out.Global = true
		return out, true
	}
	// 用户自有源：管理员（userID == 0）可查看并管理；用户端只能操作本人源
	if userID == 0 {
		return out, true
	}
	if *owner == userID {
		out.Owned = true
		return out, true
	}
	// 存在但属于别人 → 调用方按 404 处理（不泄露「这个源存在」）
	return out, false
}

// relayErrNotFound 统一的「源不存在或无权操作」错误
//
// 刻意把「不存在」与「别人的源」合并成同一句话与同一个状态码：
// 若前者返回「不存在」、后者返回「无权」，攻击者就能靠差异枚举出
// 别人有哪些 source_id，进而探测系统规模。
func relayErrNotFound() (string, int) {
	return "渠道不存在或无权操作", 404
}
