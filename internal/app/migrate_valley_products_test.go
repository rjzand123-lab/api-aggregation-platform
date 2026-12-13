// 谷价版商品补全与版本合并的纯函数测试（不依赖数据库）。
package app

import "testing"

// TestInsertVersionIntoName 商品名插入版本段
func TestInsertVersionIntoName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"初级包·9.80元", "初级包·谷价版·9.80元"},
		{"最高包·600.00元", "最高包·谷价版·600.00元"},
		{"没有分隔符的包", "没有分隔符的包谷价版"},
	}
	for _, c := range cases {
		if got := insertVersionIntoName(c.in, valleyProductNameSuffix); got != c.want {
			t.Errorf("insertVersionIntoName(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

// TestValleyRemarkOf 母版备注 → 谷价版备注（版本词必须能被统一判据认出来）
func TestValleyRemarkOf(t *testing.T) {
	got := valleyRemarkOf("全峰版·初级经济渠道·包倍率0.4·单一合计池")
	if PlanVersionOfRemark(got) != PlanVersionValley {
		t.Fatalf("谷价版备注 %q 未被判成谷价版，实际 %q", got, PlanVersionOfRemark(got))
	}
	if got == "全峰版·初级经济渠道·包倍率0.4·单一合计池" {
		t.Fatal("备注没有被改写，版本词仍指向全峰版")
	}
	// 空备注也要带上版本词，否则补出来的商品会被当成高峰版
	if PlanVersionOfRemark(valleyRemarkOf("")) != PlanVersionValley {
		t.Fatal("空备注生成的谷价版备注没有被判成谷价版")
	}
}

// TestApplyPlanVersionToRemark 后台发放时的版本合并
func TestApplyPlanVersionToRemark(t *testing.T) {
	cases := []struct {
		version, remark, wantVersion string
	}{
		// 高峰版：不写任何版本标记
		{"100", "活动赠送", PlanVersionFull},
		// 均衡版
		{"50", "活动赠送", PlanVersionBalanced},
		// 谷价版
		{"0", "活动赠送", PlanVersionValley},
		// 空版本按高峰版处理（老前端不带这个字段）
		{"", "活动赠送", PlanVersionFull},
		// 非法值按高峰版处理
		{"999", "活动赠送", PlanVersionFull},
	}
	for _, c := range cases {
		got := ApplyPlanVersionToRemark(c.version, c.remark)
		if PlanVersionOfRemark(got) != c.wantVersion {
			t.Errorf("version=%q remark=%q → %q 被判成 %q，期望 %q",
				c.version, c.remark, got, PlanVersionOfRemark(got), c.wantVersion)
		}
		// 管理员原文必须保留（不能被版本词吃掉）
		if c.remark != "" && got == "" {
			t.Errorf("version=%q remark=%q 的原文被清空了", c.version, c.remark)
		}
	}
}

// TestApplyPlanVersionToRemarkSwitches 改版本时不能留下两个版本词
//
// 备注里同时含「峰谷各半版」与「谷价版」时，谷价版优先会判成峰时完全不能用。
// 管理员点的是均衡版却得到一个谷价包，行为与选择不符，必须清掉旧标记。
func TestApplyPlanVersionToRemarkSwitches(t *testing.T) {
	valley := ApplyPlanVersionToRemark("0", "活动赠送")
	switched := ApplyPlanVersionToRemark("50", valley)
	if PlanVersionOfRemark(switched) != PlanVersionBalanced {
		t.Fatalf("从谷价版改成均衡版后仍被判成 %q（备注 %q）", PlanVersionOfRemark(switched), switched)
	}
	back := ApplyPlanVersionToRemark("0", switched)
	if PlanVersionOfRemark(back) != PlanVersionValley {
		t.Fatalf("从均衡版改回谷价版后仍被判成 %q（备注 %q）", PlanVersionOfRemark(back), back)
	}
}

// TestPlanVersionNameOfRemark 后台批次列表的版本名
func TestPlanVersionNameOfRemark(t *testing.T) {
	if got := PlanVersionNameOfRemark(""); got != "高峰版" {
		t.Errorf("空备注版本名 = %q，期望 高峰版", got)
	}
	if got := PlanVersionNameOfRemark("峰谷各半版·x"); got != "均衡版" {
		t.Errorf("均衡版版本名 = %q", got)
	}
	if got := PlanVersionNameOfRemark("谷价版·x"); got != "谷价版" {
		t.Errorf("谷价版版本名 = %q", got)
	}
}
