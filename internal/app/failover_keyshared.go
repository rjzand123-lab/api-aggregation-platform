// 共享号优先排序（2026-12-11；2026-12-19 恢复共享号与普通号同等的会话粘性）。
// 共享号只是排在队首优先被选中，选中后照常参与会话绑定与密钥独占。
// 共享号全部不可用（冷却/降级/额度）→ keySkippable 逐个跳过，自然落到普通账号。
package app

// prioritizeSharedKeys 把共享号稳定提到队首（两组内部顺序不变，保留洗牌随机性）；
// 无共享号或全是共享号时原样返回同一个切片。
func prioritizeSharedKeys(keys []map[string]any) []map[string]any {
	if len(keys) < 2 {
		return keys
	}
	nShared := 0
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			nShared++
		}
	}
	// 全是共享号或没有共享号：次序不变，直接返回原切片
	if nShared == 0 || nShared == len(keys) {
		return keys
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			out = append(out, k)
		}
	}
	for _, k := range keys {
		if intOf(k, "shared") != 1 {
			out = append(out, k)
		}
	}
	return out
}
