// 本文件从 trae_probe_part2.go 拆出：解析额度包明细（2026-12-14）。
// 上游 ide_user_ent_usage 的 user_entitlement_pack_list 含包名/额度/已用/到期；
// 早期只读 usage_summary 合计，界面上看不出哪几个包、哪个先到期。
// 映射：quota.credits_limit=总额，usage.credits_amount=已用，unix 秒=到期；
// 包名 display_desc → group_name → package_extra.package_name → 「额度包」。
package app

import (
	"math"
	"sort"
	"time"
)

// traePackDoc 一个额度包 → 前端统一的套餐结构
//
// 键名与 WorkBuddy / 豆包的 packages[] 完全一致（name/capacity/remain/used/end_time），
// 前端才能用同一套渲染，不必按渠道分支。返回值 nil 表示这个条目不是额度包。
func traePackDoc(p map[string]any) map[string]any {
	base, _ := p["entitlement_base_info"].(map[string]any)
	quota, _ := base["quota"].(map[string]any)
	usage, _ := p["usage"].(map[string]any)
	limit := TraeNum(quota["credits_limit"])
	used := TraeNum(usage["credits_amount"])
	if limit == nil || *limit <= 0 {
		// 免费包等没有额度上限的条目不是「额度包」，列出来只是噪音；
		// 但已用额度 > 0 时仍要显示——否则管理员会以为额度凭空消失。
		if used == nil || *used <= 0 {
			return nil
		}
	}
	doc := map[string]any{"name": traePackName(p)}
	if limit != nil && *limit > 0 {
		doc["capacity"] = traeRound2(*limit)
		remain := *limit
		if used != nil {
			remain -= *used
		}
		if remain < 0 {
			remain = 0
		}
		doc["remain"] = traeRound2(remain)
	}
	if used != nil {
		doc["used"] = traeRound2(*used)
	}
	if ts := traePackEndUnix(p, base); ts > 0 {
		doc["end_time"] = time.Unix(ts, 0).Format("2006-01-02 15:04:05")
	}
	if st, ok := p["status"].(float64); ok && st == 0 {
		// 未生效的包（如尚未开始的新用户福利）标注出来，不冒充可用额度
		doc["inactive"] = true
	}
	return doc
}

// traePackName 包名：display_desc → group_name → package_extra.package_name
func traePackName(p map[string]any) string {
	for _, k := range []string{"display_desc", "group_name"} {
		if v := strOf(p, k); v != "" {
			return v
		}
	}
	if base, ok := p["entitlement_base_info"].(map[string]any); ok {
		if extra, ok := base["product_extra"].(map[string]any); ok {
			if pkg, ok := extra["package_extra"].(map[string]any); ok {
				if v := strOf(pkg, "package_name"); v != "" {
					return v
				}
			}
		}
	}
	return "额度包"
}

// traePackEndUnix 到期时间戳：包级 expire_time 优先，回退 base.end_time
func traePackEndUnix(p, base map[string]any) int64 {
	for _, m := range []map[string]any{p, base} {
		if f := TraeNum(m["expire_time"]); f != nil && *f > 0 {
			return int64(*f)
		}
		if f := TraeNum(m["end_time"]); f != nil && *f > 0 {
			return int64(*f)
		}
	}
	return 0
}

// traePackDocs 把 user_entitlement_pack_list 整表转成套餐明细
//
// 顺序按到期时间升序：「先到期先烧」是选包的唯一依据，列表就该照这个顺序给。
func traePackDocs(list []any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, raw := range list {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if doc := traePackDoc(p); doc != nil {
			out = append(out, doc)
		}
	}
	sortPackDocsByEnd(out)
	return out
}

// traeRound2 收敛到两位小数：相减会带浮点毛刺（100-2.7532=97.2468），
// 上游本身就是两位小数的额度，多出来的位数只会在界面上显示成噪音。
func traeRound2(v float64) float64 {
	return math.Round(v*100) / 100
}

// sortPackDocsByEnd 按到期时间升序：没写到期时间的排最后
//
// 「先到期先烧」是额度管理的唯一依据，列表顺序就该照它排——
// 否则管理员得自己在二十多个包里找哪个最先过期。
func sortPackDocsByEnd(docs []map[string]any) {
	sort.SliceStable(docs, func(i, j int) bool {
		ri, rj := strOf(docs[i], "end_time"), strOf(docs[j], "end_time")
		if ri == "" {
			return false
		}
		if rj == "" {
			return true
		}
		return ri < rj
	})
}
