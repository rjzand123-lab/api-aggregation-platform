// 后台发放额度包时选版本 → 峰时约束生效的测试（纯函数，不依赖数据库）。
//
// 这条链路的关键：版本不是数据库列，它写进批次备注；峰时约束靠备注判定。
// 所以「发放时选了谷价版」与「这份额度峰时扣不了」必须是同一件事——
// 中间任何一步口径不一致，都会变成「管理员以为发的是高峰版」。
package app

import (
	"strings"
	"testing"

	"aiapigo/internal/app/usergrant"
)

// TestGrantVersionControlsPeakMode 三个版本 → 三种峰时约束
func TestGrantVersionControlsPeakMode(t *testing.T) {
	cases := []struct {
		version string
		want    usergrant.PeakMode
	}{
		{"100", usergrant.PeakUnlimited}, // 高峰版：全天可用
		{"50", usergrant.PeakHalf},       // 均衡版：峰时最多一半
		{"0", usergrant.PeakNone},        // 谷价版：峰时完全不能用
		{"", usergrant.PeakUnlimited},    // 老前端不传：按高峰版
	}
	for _, c := range cases {
		g := &usergrant.Grant{
			TokenLimit: 1000,
			Remark:     ApplyPlanVersionToRemark(c.version, "管理员发放"),
		}
		if got := g.PeakMode(); got != c.want {
			t.Errorf("version=%q 的批次 PeakMode=%v，期望 %v（备注 %q）",
				c.version, got, c.want, g.Remark)
		}
	}
}

// TestGrantVersionKeepsAdminRemark 选版本不能吃掉管理员写的备注
func TestGrantVersionKeepsAdminRemark(t *testing.T) {
	for _, v := range []string{"100", "50", "0"} {
		got := ApplyPlanVersionToRemark(v, "客服补偿·工单 1234")
		if !strings.Contains(got, "客服补偿·工单 1234") {
			t.Fatalf("version=%q 时管理员备注丢了：%q", v, got)
		}
	}
}
