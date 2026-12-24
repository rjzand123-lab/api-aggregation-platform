// 用户能否「创建自己的反代渠道源」，以及被授权哪些协议。
//
// 详细决策记录已移入知识库与提交说明。
package app

import "strings"

// UserCanCreateRelaySource 该用户能否**创建自己的反代渠道源**（2026-11-26 新增）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) UserCanCreateRelaySource(userID int) bool {
	return len(a.UserRelayProtocols(userID)) > 0
}

// UserRelayProtocols 该用户可创建的反代协议白名单
//
// 2026-12-24：按需求把平台反代能力全部开放给用户，不再依赖管理员逐用户开通
// （users.relay_enabled / relay_protocols 仍保留在库中，但不再作为建源门槛）。
func (a *App) UserRelayProtocols(userID int) []string {
	if userID <= 0 {
		return nil
	}
	return RelayProtocolList()
}

// UserCanCreateRelayProtocol 该用户能否创建指定协议的反代源
//
// 建源时的精确校验入口（用户端 source_save 调用）。
// protocol 非法或不在白名单内一律拒绝。
func (a *App) UserCanCreateRelayProtocol(userID int, protocol string) bool {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		return false
	}
	for _, p := range a.UserRelayProtocols(userID) {
		if p == protocol {
			return true
		}
	}
	return false
}

// RelayProtocolList 可**新增**的反代协议 id（顺序固定，便于前端稳定渲染）
//
// 详细决策记录已移入知识库与提交说明。
func RelayProtocolList() []string {
	return []string{"workbuddy", "trae", "qoder", "doubao"}
}
