// 会话相关的小工具导出（2026-11-30 整改）
//
// httpsrv 层需要「从请求体算消息数」来做新会话判定，
// 而实现已在 sessionbind_part2.go 的 countMsgList。
// 这里只做导出包装，不复制逻辑，避免两处口径漂移。
package app

// MessageCountOf 从请求体取 messages 条数（取不到返回 0）
func MessageCountOf(body map[string]any) int {
	if body == nil {
		return 0
	}
	return countMsgList(body["messages"])
}
