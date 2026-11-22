// 价格组的数据层回归测试（直接打真实数据库）。
//
// 守三条会造成资损或数据错乱的语义：
//  1. 改一组的价，**只影响本组范围的模型**，绝不动其它范围（全站 vs 源专属）
//  2. 从组里取消勾选某模型 → 该模型的规则被删掉（回到默认价），而不是留在原价
//  3. 套用已有定价 = 整份复制价格与峰谷，不是只复制主价（否则谷时价丢了）
//
// 测试全部用「临时模型名 + 独一无二的价位」，结束后只清理自己造的模型。
//
// 关键纪律（踩过坑）：价格组按「范围+三项主价+三项谷价」识别成员。
// 如果测试用 1/2/0.1 这种线上真实存在的常见价位，PriceGroupSave 会把
// 同价位的**线上真实规则**当成「本组成员」按差集删掉——2026-11-22 因此
// 误删过 10 条线上定价。所以这里的价位一律用 testPrice* 常量（极小且唯一），
// 确保永远不可能与线上任何价格组重合。
package app

import (
	"fmt"
	"testing"
	"time"
)

// 测试专用价位：刻意取不可能出现在线上配置里的极小值，
// 使这些测试永远不会命中线上任何真实价格组（见文件头「关键纪律」）。
const (
	testPriceIn     = 77.700001
	testPriceOut    = 88.800002
	testPriceCached = 99.900003
)

// uniqueModel 生成一个不会被线上数据撞到的模型名
func uniqueModel(prefix string) string {
	return fmt.Sprintf("__test_%s_%d", prefix, time.Now().UnixNano())
}

// cleanupPriceRules 删掉本测试造出来的规则
func cleanupPriceRules(t *testing.T, a *App, models ...string) {
	t.Helper()
	for _, m := range models {
		a.DB.Exec("DELETE FROM price_rules WHERE model = ?", m)
	}
}

// TestPriceGroupSave_IsolatesScope 改全站组不得影响源专属价
func TestPriceGroupSave_IsolatesScope(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	globalModel := uniqueModel("global")
	srcModel := uniqueModel("srconly")
	defer cleanupPriceRules(t, a, globalModel, srcModel)

	// 造一条源专属价（源 id 用一个肯定不存在的值即可，价格组不校验源存在性）
	const srcID = 999999
	if err := a.PriceGroupSave(srcID, []string{srcModel}, testPriceIn*2, testPriceOut*2, testPriceCached*2, nil, nil, nil, 1, "源专属"); err != "" {
		t.Fatalf("建源专属价失败：%s", err)
	}

	// 再建全站组（不同模型），改全站价
	if err := a.PriceGroupSave(nil, []string{globalModel}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, "全站"); err != "" {
		t.Fatalf("建全站价失败：%s", err)
	}

	// 源专属价必须原封不动
	row, err := a.DB.QueryRow("SELECT input_price, output_price FROM price_rules WHERE model = ?", srcModel)
	if err != nil || row == nil {
		t.Fatalf("源专属规则应存在（err=%v）", err)
	}
	if floatOf(row, "input_price") != testPriceIn*2 || floatOf(row, "output_price") != testPriceOut*2 {
		t.Errorf("全站改价不应动到源专属价，实际 %v/%v",
			row["input_price"], row["output_price"])
	}
}

// TestPriceGroupSave_RemovesUnchecked 取消勾选的模型必须被移出该组
func TestPriceGroupSave_RemovesUnchecked(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	m1 := uniqueModel("keep")
	m2 := uniqueModel("drop")
	defer cleanupPriceRules(t, a, m1, m2)

	// 两个模型同组
	if err := a.PriceGroupSave(nil, []string{m1, m2}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("建组失败：%s", err)
	}
	// 只保留 m1
	if err := a.PriceGroupSave(nil, []string{m1}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("改组失败：%s", err)
	}
	row, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", m2)
	if row != nil {
		t.Error("取消勾选的模型 m2 规则应被删除（回到默认价）")
	}
	row2, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", m1)
	if row2 == nil {
		t.Error("保留的模型 m1 规则不应被删")
	}
}

// TestPriceGroupAssign_CopiesOffpeak 套用定价必须连峰谷价一起复制
func TestPriceGroupAssign_CopiesOffpeak(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	srcModel := uniqueModel("src")
	dstModel := uniqueModel("dst")
	defer cleanupPriceRules(t, a, srcModel, dstModel)

	// 源规则带峰谷价
	if err := a.PriceGroupSave(nil, []string{srcModel}, testPriceIn*5, testPriceOut*5, testPriceCached*5, testPriceIn, testPriceOut, testPriceCached, 1, "峰谷"); err != "" {
		t.Fatalf("建峰谷价失败：%s", err)
	}
	row, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", srcModel)
	if row == nil {
		t.Fatal("源规则未建立")
	}
	srcID := intOf(row, "id")

	// 套用到 dst
	if err := a.PriceGroupAssign(nil, []string{dstModel}, srcID); err != "" {
		t.Fatalf("套用失败：%s", err)
	}
	dst, _ := a.DB.QueryRow(
		"SELECT input_price, output_price, cached_price, input_price_offpeak, output_price_offpeak, cached_price_offpeak "+
			"FROM price_rules WHERE model = ?", dstModel)
	if dst == nil {
		t.Fatal("套用后目标规则不存在")
	}
	checks := []struct {
		col  string
		want float64
	}{
		{"input_price", testPriceIn * 5}, {"output_price", testPriceOut * 5}, {"cached_price", testPriceCached * 5},
		// 峰谷价漏拷 = 空闲时段按高峰价收费，属于多扣钱
		{"input_price_offpeak", testPriceIn}, {"output_price_offpeak", testPriceOut}, {"cached_price_offpeak", testPriceCached},
	}
	for _, c := range checks {
		if got := floatOf(dst, c.col); got != c.want {
			t.Errorf("%s 应复制为 %v，实际 %v", c.col, c.want, got)
		}
	}
}

// TestPriceGroupDelete_KeepsWildcard 删组不得删掉通配兜底规则
func TestPriceGroupDelete_KeepsWildcard(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	m := uniqueModel("delme")
	defer cleanupPriceRules(t, a, m)

	// 线上必须有 * 规则（全站默认价）；先确认再测，避免依赖特定数据
	before, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = '*' AND source_id IS NULL LIMIT 1")
	if before == nil {
		t.Skip("库里没有全站 * 兜底规则，跳过")
	}

	if err := a.PriceGroupSave(nil, []string{m}, testPriceIn*6, testPriceOut*6, testPriceCached*6, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("建组失败：%s", err)
	}
	// 尝试把 * 混进删除列表：normalizePriceModels 会把它过滤掉
	if err := a.PriceGroupDelete(nil, []string{m, "*"}); err != "" {
		t.Fatalf("删除失败：%s", err)
	}
	after, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = '*' AND source_id IS NULL LIMIT 1")
	if after == nil {
		t.Error("通配 * 兜底规则不能被价格组删除（否则未配价模型全部不计费）")
	}
	if r, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", m); r != nil {
		t.Error("指定模型的规则应被删除")
	}
}

// TestValidatePriceInput 录入校验必须拦住非法值（尤其是把非数字当成 0 元白送）
func TestValidatePriceInput(t *testing.T) {
	bad := []map[string]any{
		{"input_price": -1},
		{"output_price": 100001},
		{"cached_price": "abc"},
	}
	for _, b := range bad {
		if msg := ValidatePriceInput(b); msg == "" {
			t.Errorf("非法输入 %v 应被拒", b)
		}
	}
	ok := []map[string]any{
		{"input_price": 0},
		{"input_price": 1.5, "output_price": 2},
		{"input_price_offpeak": ""}, // 空 = 不分峰谷，合法
		{"input_price_offpeak": nil},
	}
	for _, o := range ok {
		if msg := ValidatePriceInput(o); msg != "" {
			t.Errorf("合法输入 %v 被误拒：%s", o, msg)
		}
	}
}

// TestPriceGroupSave_DoesNotWipeOtherGroups 保存一组不得删掉同范围内其它价格组
//
// 这是 2026-11-22 线上事故的回归测试：
// 早期实现把「本范围内不在本次勾选里的模型」全删了，于是保存「全站默认价」这组
// 时，把 deepseek-flash / glm-5.3-flash 等 10 条其它价位的规则一并清空，
// 这些模型静默掉回默认价 → 资损。
func TestPriceGroupSave_DoesNotWipeOtherGroups(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	cheap := uniqueModel("cheap")
	pricey := uniqueModel("pricey")
	defer cleanupPriceRules(t, a, cheap, pricey)

	// 建两个不同价位的全站组
	if err := a.PriceGroupSave(nil, []string{cheap}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, "便宜组"); err != "" {
		t.Fatalf("建便宜组失败：%s", err)
	}
	if err := a.PriceGroupSave(nil, []string{pricey}, testPriceIn*3, testPriceOut*3, testPriceCached*3, nil, nil, nil, 1, "贵组"); err != "" {
		t.Fatalf("建贵组失败：%s", err)
	}

	// 现在只保存「便宜组」（勾选里没有 pricey）——
	// pricey 属于另一个价位，必须原封不动
	if err := a.PriceGroupSave(nil, []string{cheap}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, "便宜组"); err != "" {
		t.Fatalf("再次保存便宜组失败：%s", err)
	}

	row, _ := a.DB.QueryRow(
		"SELECT input_price, output_price FROM price_rules WHERE model = ? AND source_id IS NULL", pricey)
	if row == nil {
		t.Fatal("BUG（线上事故同款）：保存一个价格组把另一个价格组的模型规则删掉了")
	}
	if floatOf(row, "input_price") != testPriceIn*3 || floatOf(row, "output_price") != testPriceOut*3 {
		t.Errorf("另一个价格组的价格被改动：%v/%v，应为 9/27",
			row["input_price"], row["output_price"])
	}
}

// TestPriceGroupSave_RemovesOnlyOwnMembers 同一价位内取消勾选仍要能删掉（别改过头）
func TestPriceGroupSave_RemovesOnlyOwnMembers(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	m1 := uniqueModel("same1")
	m2 := uniqueModel("same2")
	other := uniqueModel("other")
	defer cleanupPriceRules(t, a, m1, m2, other)

	// m1、m2 同价同组；other 另一个价
	if err := a.PriceGroupSave(nil, []string{m1, m2}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("建组失败：%s", err)
	}
	if err := a.PriceGroupSave(nil, []string{other}, testPriceIn*4, testPriceOut*4, testPriceCached*4, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("建 other 失败：%s", err)
	}

	// 本组只留 m1 → m2 应被删（同价位成员），other 不受影响
	if err := a.PriceGroupSave(nil, []string{m1}, testPriceIn, testPriceOut, testPriceCached, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("改组失败：%s", err)
	}
	if r, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", m2); r != nil {
		t.Error("同价位内取消勾选的模型应被移出本组")
	}
	if r, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", other); r == nil {
		t.Error("另一个价位的模型不应被牵连删除")
	}
	if r, _ := a.DB.QueryRow("SELECT id FROM price_rules WHERE model = ?", m1); r == nil {
		t.Error("保留的模型不应被删")
	}
}

// TestPriceGroupRename 改名（存 remark）不得影响价格与组成员
//
// 价格表名字存在 remark 列（同组各行同值）。改名走的是同一个
// price_group_save 接口，所以必须保证「只改标签、不动金额、不掉成员」——
// 否则用户改个名字就把价格或模型搞坏了。
func TestPriceGroupRename(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	m1 := uniqueModel("rn_a")
	m2 := uniqueModel("rn_b")
	defer cleanupPriceRules(t, a, m1, m2)

	// 建组（无名）
	if err := a.PriceGroupSave(nil, []string{m1, m2},
		testPriceIn*7, testPriceOut*7, testPriceCached*7, nil, nil, nil, 1, ""); err != "" {
		t.Fatalf("建组失败：%s", err)
	}
	// 只改名
	if err := a.PriceGroupSave(nil, []string{m1, m2},
		testPriceIn*7, testPriceOut*7, testPriceCached*7, nil, nil, nil, 1, "我的价格表"); err != "" {
		t.Fatalf("改名失败：%s", err)
	}
	for _, m := range []string{m1, m2} {
		row, _ := a.DB.QueryRow(
			"SELECT input_price, output_price, remark FROM price_rules WHERE model = ?", m)
		if row == nil {
			t.Errorf("改名后成员 %s 丢失", m)
			continue
		}
		if floatOf(row, "input_price") != testPriceIn*7 {
			t.Errorf("%s 价格被改名影响：%v", m, row["input_price"])
		}
		if strOf(row, "remark") != "我的价格表" {
			t.Errorf("%s 名称未写入，实际 %q", m, strOf(row, "remark"))
		}
	}
}
