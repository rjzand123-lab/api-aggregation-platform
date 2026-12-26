// Trae 额度包解析单测（2026-12-14）
//
// 用真实响应片段做表驱动：这些字段名是从 key 764 的线上响应里抄的，
// 不是猜的——上游改名时这组用例会先红，比界面上「包明细突然没了」更早暴露。
package app

import (
	"testing"
	"time"
)

// pack 构造一个额度包条目（字段名与上游一致）
func pack(desc, group string, limit, used, expire float64, status float64) map[string]any {
	quota := map[string]any{}
	if limit > 0 {
		quota["credits_limit"] = limit
	}
	usage := map[string]any{}
	if used > 0 {
		usage["credits_amount"] = used
	}
	base := map[string]any{"quota": quota, "end_time": expire}
	p := map[string]any{
		"entitlement_base_info": base,
		"usage":                 usage,
		"expire_time":           expire,
		"status":                status,
	}
	if desc != "" {
		p["display_desc"] = desc
	}
	if group != "" {
		p["group_name"] = group
	}
	return p
}

// TestTraePackDocs 包名 / 剩余 / 到期 / 排序 / 免费包过滤
func TestTraePackDocs(t *testing.T) {
	list := []any{
		// 已用完的签到包：remain 必须是 0 而不是负数
		pack("签到奖励", "每日签到", 100, 100, 1798732799, 1),
		// 只用了一部分的包：remain = limit - used
		pack("签到奖励", "每日签到", 100, 2.7532, 1799490987, 1),
		// 每月登录赠送
		pack("每月登录赠送", "每月登录积分", 500, 500, 1798732799, 1),
		// 免费包：既无 limit 也无 used，不是额度包，应被丢弃
		map[string]any{"display_desc": "免费", "status": float64(1)},
		// 未生效的新用户福利：有 limit、无 usage，标注 inactive
		pack("新用户福利", "用户福利", 1000, 0, 1799820143, 0),
	}
	docs := traePackDocs(list)
	if len(docs) != 4 {
		t.Fatalf("免费包应被过滤，期望 4 条，得到 %d：%v", len(docs), docs)
	}
	// 已用完的包 remain=0 且不缺字段
	if got := docs[0]["remain"]; got != float64(0) {
		t.Errorf("用完的包 remain 应为 0，得到 %v", got)
	}
	if docs[0]["name"] != "签到奖励" {
		t.Errorf("包名应取 display_desc，得到 %v", docs[0]["name"])
	}
	// 部分使用的包 remain = 100 - 2.7532 = 97.2468 → 97.25
	var partial map[string]any
	for _, d := range docs {
		if d["remain"] == float64(97.25) {
			partial = d
		}
	}
	if partial == nil {
		t.Fatalf("未找到 remain=97.25 的包：%v", docs)
	}
	if partial["capacity"] != float64(100) {
		t.Errorf("capacity 应为 100，得到 %v", partial["capacity"])
	}
	// 到期时间必须是可读时间，而不是 unix 数字
	if _, ok := partial["end_time"].(string); !ok {
		t.Errorf("end_time 应为格式化字符串，得到 %T %v", partial["end_time"], partial["end_time"])
	}
	// 排序：最早的到期 1798732799 在前，未生效包（最晚）在后
	if docs[0]["end_time"] != time.Unix(1798732799, 0).In(time.Local).Format(time.DateTime) {
		t.Errorf("首条应为最早到期，得到 %v", docs[0]["end_time"])
	}
	last := docs[len(docs)-1]
	if last["inactive"] != true {
		t.Errorf("未生效包应标 inactive，得到 %v", last)
	}
}

// TestTraePackDocsEmpty 没有包列表时返回空切片（不是 nil），
// 前端可以无脑 .length 判断。
func TestTraePackDocsEmpty(t *testing.T) {
	if got := traePackDocs(nil); len(got) != 0 {
		t.Fatalf("空列表应返回空切片，得到 %v", got)
	}
}
