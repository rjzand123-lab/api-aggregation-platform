// 当前用户可见源的**计数**（从 sources.go 拆出，见文件头性能说明）。
//
// /v1/models 的 X-Sources 诊断头只需要一个计数。旧实现为了一个计数调用
// SourcesForUser（会把全部源过一遍并构造 own/global 两个切片），纯属浪费。
// 这里只计数、零分配（审查 07 中项 20）。
package app

// CountSourcesForUser 当前用户可见源的数量（**只计数，零分配**）
//
// /v1/models 的 X-Sources 诊断头只需要一个计数，不必为它把整份源列表
// 过一遍再构造 own/global 两个切片（SourcesForUser 会做这些）。
// 与 SourcesForUser 的可见性口径完全一致：userID 为 nil 只数全局源，

// 否则数「自有源 + 全局源」。
func (a *App) CountSourcesForUser(userID *int) int {
	return countVisibleSources(a.SourcesEnabled(), userID, a.UseUserSourcesEnabled())
}

// countVisibleSources 纯函数：按 SourcesForUser 的口径数可见源。
func countVisibleSources(all []map[string]any, userID *int, useUser bool) int {
	n := 0
	for _, s := range all {
		suid := IntPtrOf(s, "user_id")
		if userID == nil {
			if suid == nil || useUser {
				n++
			}
			continue
		}
		if (suid != nil && *suid == *userID) || suid == nil || useUser {
			n++
		}
	}
	return n
}
