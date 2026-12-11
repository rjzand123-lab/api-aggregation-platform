// 用户能否「创建自己的反代渠道源」，以及被授权哪些协议。
//
// 从 grantbridge.go 拆出（原文件超 200 行目标线，已到 240 死线边缘）。
// 职责独立：本文件回答「谁能建反代源、能建哪些协议」，
// 与 grantbridge.go 的「额度批次读写与消耗记账」是两件事。
//
// 判据只有一条：users.relay_enabled = 1（管理员逐用户开启）。
// 与「能不能调用反代渠道」（UserRelayAllowed，看等级/额度）不是同一回事——
// 调用权限广，创建权限窄，不要混用。
package app

import (
	"strings"
)

// UserCanCreateRelaySource 该用户能否**创建自己的反代渠道源**（2026-11-26 新增）
//
// 与 UserRelayAllowed 的区别（两个不同语义，别混用）：
//
//	UserRelayAllowed        → 「能用反代**密钥**调用」反代渠道（消费侧）
//	UserCanCreateRelaySource → 「能建自己的反代**源**」（供给侧，本函数）
//
// 为什么必须分开：建反代源意味着用户要自己持有上游账号凭据（Trae/WorkBuddy
// 等），并让本站代其登录/签到/查积分——这比「用反代密钥消费」重得多，
// 涉及凭据托管与上游风控。等级够高只代表能消费，不代表被授权托管凭据。
//
// 开通方式：users.relay_enabled = 1，由管理员逐用户勾选（该列早已存在，
// 注释即「是否允许创建反代类型密钥，管理员逐用户启用」，此前无代码读取）。
//
// 后续演进（需求：以后做成付费功能）：把本函数换成「查订单/套餐是否含该权益」，
// 调用点（用户端建源、前端按钮可见性）一行都不用改——这正是把它收口成
// 单一函数的原因。
func (a *App) UserCanCreateRelaySource(userID int) bool {
	return len(a.UserRelayProtocols(userID)) > 0
}

// UserRelayProtocols 该用户被授权可创建的反代协议白名单（2026-11-26）
//
// 返回空切片 = 未授权任何渠道（最小权限默认）。
//
// 两列的组合语义（保持向后兼容）：
//
//	relay_enabled = 0                    → 空（总开关关着，忽略白名单）
//	relay_enabled = 1 且 relay_protocols 为空 → 返回**全部协议**
//	                                        （兼容「只勾了总开关、还没选具体渠道」
//	                                         的历史数据与早期版本行为）
//	relay_enabled = 1 且有白名单        → 只返回白名单里的协议
//
// 为什么「开关开 + 白名单空」要退化为全部：早期版本（本文件上一版）
// 只判断 relay_enabled，管理员当时勾了开关就表示「全部允许」。
// 升级后如果把它解释成「一个都不允许」，会静默收回所有已开通用户的权限。
func (a *App) UserRelayProtocols(userID int) []string {
	if userID <= 0 {
		return nil
	}
	u, err := a.UserByID(userID)
	if err != nil || u == nil {
		return nil
	}
	if intOf(u, "relay_enabled") != 1 {
		return nil
	}
	raw := strings.TrimSpace(strOf(u, "relay_protocols"))
	if raw == "" {
		// 兼容：只开了总开关、未指定白名单 → 视为全部渠道
		return RelayProtocolList()
	}
	out := make([]string, 0, 8)
	seen := map[string]bool{}
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		// 白名单必须再校验一遍协议合法性：库里可能有历史脏数据或
		// 已被下线的协议，直接透传会让前端渲染出不存在的选项
		if p == "" || seen[p] || !RelayProtocols()[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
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
// 与 httpsrv 层的 relayProtocols 元数据表保持同一集合；本函数只给 id，
// 因为 app 层不该依赖 httpsrv 的展示字段（默认 URL / 凭据说明等）。
//
// 2026-12-11：只保留 workbuddy / qoder / trae / doubao 四套在营渠道。
// kiro、qwen-code、iflow、gemini-cli 从「可新增/可授权」清单移除——它们
// 线上零配置，且 kiro 缺响应侧实现、qwen-code 上游 WAF 拦截。
// **注意**：这里只决定「能不能新建/授权」，不决定「能不能运行」。
// tiers.go 的 RelayProtocols() 仍保留全部协议，否则存量源在保存时会被
// 归一成 openai（见 sourcemanage_normalize.go），等于把历史渠道改坏。
func RelayProtocolList() []string {
	return []string{"workbuddy", "trae", "qoder", "doubao"}
}
