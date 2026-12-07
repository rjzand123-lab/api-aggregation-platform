// 本文件由 relaystate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
)

// RelayStateSaveCredits 缓存积分结果（失败时只写错误，不覆盖上次成功值）
func (a *App) RelayStateSaveCredits(sourceID int, accountKey string, credits map[string]any, errMsg string) error {
	fields := map[string]any{
		"credits_at":    a.Now().Unix(),
		"credits_error": TruncRunes(errMsg, 255),
	}
	// 只有拿到真实数值才写：nil 不能进 SQL（会被拼成 '<nil>'，
	// MySQL 报 Incorrect decimal value 1366，整条积分更新因此失败）。
	// 指针类型（*float64）要先解引用，驱动不会自动处理。
	if errMsg == "" {
		if f, ok := toFloatPtr(credits["remain"]); ok {
			fields["credits_remain"] = f
		}
		if f, ok := toFloatPtr(credits["total"]); ok {
			fields["credits_total"] = f
		}
		if f, ok := toFloatPtr(credits["consumed"]); ok {
			fields["credits_consumed"] = f
		}
		if f, ok := toFloatPtr(credits["ratio"]); ok {
			fields["credits_ratio"] = f
		}
		// 套餐明细：有就存 JSON，没有则不动旧值（换协议/上游临时不返回明细时，
		// 不该把上次查到的套餐清空——那会让界面突然「查不到套餐」）
		if pkgs, ok := credits["packages"]; ok && pkgs != nil {
			if b, err := json.Marshal(pkgs); err == nil {
				fields["credits_packages"] = TruncRunes(string(b), 8000)
			}
		}
	}
	return a.RelayStateUpsert(sourceID, accountKey, fields)
}

// toFloatPtr 把 any 解成 float64；指针/ nil 都能正确处理
//
// 存在的意义：积分结果里 remain 是 float64，total/consumed/ratio 是 *float64，
// 混在 map 里直接写库会让 NULL 变成 '<nil>' 字符串导致 SQL 报错。
func toFloatPtr(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case float64:
		return x, true
	case *float64:
		if x == nil {
			return 0, false
		}
		return *x, true
	}
	return 0, false
}
