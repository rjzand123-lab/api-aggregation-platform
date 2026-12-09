// 批量库存调整的测试（需本机 MySQL，连不上则跳过）。
//
// 所有正向用例都必须把操作范围限定为 newTestProduct 创建的临时商品，
// 不得对真实商品执行无 WHERE id 的全表加减，也不再快照/还原全表。
//
// 2026-12-09 事故：旧实现直接改全表，再按测试开始时的快照逐条还原。
// 多个测试进程并发时，后结束者会把先结束者的中间值写回，正式货架因此
// 出现大量 0 和异常高库存。临时商品由 newTestProduct 在用例结束时删除，
// 从根上消除了测试与真实商品共享数据的问题。
//
// 覆盖点：指定范围补货/扣减、下界夹取、售罄判定、合计与非法参数。
package app

import "testing"

// TestProductRestockAll 指定商品补货，范围外商品不动。
func TestProductRestockByIDs(t *testing.T) {
	a := newProductTestApp(t)
	id := newTestProduct(t, a, 0)
	bystander := newTestProduct(t, a, 3)

	if _, err := a.ProductRestockByIDs(7, id); err != nil {
		t.Fatalf("批量补货失败: %v", err)
	}
	p, err := a.ProductByID(id)
	if err != nil || p == nil {
		t.Fatalf("读回商品失败: %v", err)
	}
	if p.Stock != 7 {
		t.Fatalf("补货后库存应为 7，实际 %d", p.Stock)
	}
	// sold 不该被补货影响（它是「占用中」的份数）。
	if p.Sold != 0 {
		t.Fatalf("补货不应改动 sold，实际 %d", p.Sold)
	}
	if stock, _ := productRow(t, a, bystander); stock != 3 {
		t.Fatalf("范围外商品库存被改动：期望 3，实际 %d", stock)
	}
}

// TestProductDeductAllClampsAtZero 扣减不足时归零，不出现负库存。
//
// 负库存会让用户端显示「剩余 -7 份」，数字本身就是错的，
// 即使下单判定仍然会拒单，也必须在管理操作里夹住下界。
func TestProductDeductByIDsClampsAtZero(t *testing.T) {
	a := newProductTestApp(t)
	lowID := newTestProduct(t, a, 3)   // 库存 3
	highID := newTestProduct(t, a, 20) // 库存 20
	bystander := newTestProduct(t, a, 8)

	if _, err := a.ProductDeductByIDs(10, lowID, highID); err != nil {
		t.Fatalf("批量扣减失败: %v", err)
	}

	low, _ := a.ProductByID(lowID)
	if low == nil {
		t.Fatal("读回低库存商品失败")
	}
	if low.Stock != 0 {
		t.Fatalf("库存 3 扣 10 应归零，实际 %d（负数即未夹住下界）", low.Stock)
	}

	high, _ := a.ProductByID(highID)
	if high == nil {
		t.Fatal("读回高库存商品失败")
	}
	if high.Stock != 10 {
		t.Fatalf("库存 20 扣 10 应为 10，实际 %d", high.Stock)
	}
	if stock, _ := productRow(t, a, bystander); stock != 8 {
		t.Fatalf("范围外商品库存被改动：期望 8，实际 %d", stock)
	}
}

// TestProductDeductAllThenSoldOut 扣到 0 后，下单必须判定售罄。
func TestProductDeductByIDsThenSoldOut(t *testing.T) {
	a := newProductTestApp(t)
	id := newTestProduct(t, a, 5)

	if _, err := a.ProductDeductByIDs(5, id); err != nil {
		t.Fatalf("批量扣减失败: %v", err)
	}
	affected, err := a.ProductTakeStock(id)
	if err != nil {
		t.Fatalf("扣库存报错: %v", err)
	}
	if affected != 0 {
		t.Fatalf("库存已归零，下单应影响 0 行，实际 %d", affected)
	}
}

// TestProductStockBulkRejectsNonPositive 非正数入参必须被拒。
func TestProductStockBulkRejectsNonPositive(t *testing.T) {
	a := newProductTestApp(t)
	if _, err := a.ProductRestockAll(0); err == nil {
		t.Fatal("批量补货 0 应被拒")
	}
	if _, err := a.ProductDeductAll(-5); err == nil {
		t.Fatal("负数批量扣减应被拒（等于偷偷加库存）")
	}
	if _, err := a.ProductRestockByIDs(7); err == nil {
		t.Fatal("指定范围补货缺少 id 时必须拒绝，不能退化为全表")
	}
	if _, err := a.ProductDeductByIDs(7); err == nil {
		t.Fatal("指定范围扣减缺少 id 时必须拒绝，不能退化为全表")
	}
}

// TestProductStockSum 只统计调用方指定的商品。
func TestProductStockSumByIDs(t *testing.T) {
	a := newProductTestApp(t)
	id := newTestProduct(t, a, 4)
	other := newTestProduct(t, a, 6)

	if got := a.ProductStockSumByIDs(id, other); got != 10 {
		t.Fatalf("指定范围合计应为 10，实际 %d", got)
	}
	if got := a.ProductStockSumByIDs(id); got != 4 {
		t.Fatalf("单个商品合计应为 4，实际 %d", got)
	}
}
