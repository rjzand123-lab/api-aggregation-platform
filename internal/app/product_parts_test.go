// 商品分项额度的发货链路测试（2026-12-06）。
//
// ## 这份测试防的三件事
//
//  1. **新买家拿不到分项包**：products 只存单列 token_limit 时，发货写出的
//     批次三项全 0，被 usergrant.HasParts 判成历史包 → 分项扣减、分项展示、
//     跨模型分项倍率全部不生效，而订单、商品、批次三条数据都看不出异常。
//  2. **快照漏分项**：下单时是分项包、付款前管理员把商品改回历史包，
//     发货必须按**下单时**的三项额度发。漏快照就会按改后的配置发，
//     用户按分项价付钱却拿到旧口径的包。
//  3. **存量商品行为漂移**：三列全 0 的老商品发货后必须仍是历史包，
//     扣减口径与改造前逐字一致。
//
// 三条都是「不报错、数字看着也对」的静默错误，只能在测试里钉住。
package app

import (
	"testing"

	"aiapigo/internal/app/usergrant"
)

// partsTestProduct 插一个带分项额度的测试商品
//
// 不复用 newDeliverTestProduct：那个只写单列 token_limit，
// 而本文件要的正是「三项非全 0」的商品。
func partsTestProduct(t *testing.T, a *App, kind string, tierMask int,
	hit, miss, out int64) int {
	t.Helper()
	p := Product{
		Name:       "__test_parts_" + Itoa(int(hit)) + "_" + Itoa(int(miss)) + "_" + Itoa(int(out)),
		Kind:       kind,
		PriceFen:   3000,
		TierMask:   tierMask,
		TokensHit:  hit,
		TokensMiss: miss,
		TokensOut:  out,
		Stock:      10,
		Enabled:    1,
	}
	id, err := a.ProductSave(p)
	if err != nil {
		t.Fatalf("插入分项商品失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM products WHERE id = ?", id) })
	return id
}

// grantBatchParts 读某用户唯一一份批次的三个分项额度
func grantBatchParts(t *testing.T, a *App, userID int) (hit, miss, out int64) {
	t.Helper()
	row, err := a.DB.QueryRow(
		"SELECT token_limit_hit, token_limit_miss, token_limit_out, token_limit "+
			"FROM user_extra_grant_batches WHERE user_id = ? ORDER BY id ASC LIMIT 1", userID)
	if err != nil || row == nil {
		t.Fatalf("读分项额度失败: %v", err)
	}
	return int64Of(row, "token_limit_hit"), int64Of(row, "token_limit_miss"),
		int64Of(row, "token_limit_out")
}

// TestDeliverPartsProductCreatesPartsBatch 买分项商品 → 发货后批次带分项额度
//
// 这是本次改造的**主验收点**：发货链路（productdeliver.go 的 addGrantPack）
// 若不写三项，用户买到的包永远被判成历史包，分项功能对新买家等于没上线。
func TestDeliverPartsProductCreatesPartsBatch(t *testing.T) {
	a := newDeliverTestApp(t)
	uid := newDeliverTestUser(t, a, 0)
	const (
		wantHit  = int64(900_000)
		wantMiss = int64(85_000)
		wantOut  = int64(15_000)
	)
	pid := partsTestProduct(t, a, ProductKindQuota, 1, wantHit, wantMiss, wantOut)
	order := newCreatedOrder(t, a, uid, pid, 3000)

	if err := a.settlePaidOrder(order, "PLAT_PARTS"); err != nil {
		t.Fatalf("入账失败: %v", err)
	}

	hit, miss, out := grantBatchParts(t, a, uid)
	if hit != wantHit || miss != wantMiss || out != wantOut {
		t.Fatalf("发货的分项额度应为 %d/%d/%d，实际 %d/%d/%d（漏写 = 新买家拿到历史包）",
			wantHit, wantMiss, wantOut, hit, miss, out)
	}
	// HasParts 必须为 true：这是「分项功能真的生效」的判据，
	// 三项数字对但判定方法变了同样算回归。
	g := &usergrant.Grant{TokenLimitHit: hit, TokenLimitMiss: miss, TokenLimitOut: out}
	if !g.HasParts() {
		t.Fatal("发货后该批次必须是分项包（HasParts=true），否则扣减仍走旧单列口径")
	}
	// 商品表的 token_limit 必须被镜像成三项之和，否则用户端展示与发货不一致
	p, err := a.ProductByID(pid)
	if err != nil || p == nil {
		t.Fatalf("读回商品失败: %v", err)
	}
	if p.TokenLimit != wantHit+wantMiss+wantOut {
		t.Fatalf("商品 token_limit 应镜像成三项之和 %d，实际 %d（展示与发货会对不上）",
			wantHit+wantMiss+wantOut, p.TokenLimit)
	}
}

// TestDeliverPartsFromSnapshotAfterProductDowngraded 付款前商品被改回历史包，仍按快照发分项
//
// 沿用 productorder_audit_test.go 的既有不变式（按快照发货），
// 本用例只补上分项这一维：快照漏抄三项时，这里会发成历史包。
func TestDeliverPartsFromSnapshotAfterProductDowngraded(t *testing.T) {
	a := newDeliverTestApp(t)
	uid := newDeliverTestUser(t, a, 0)
	const (
		wantHit  = int64(450_000)
		wantMiss = int64(42_500)
		wantOut  = int64(7_500)
	)
	pid := partsTestProduct(t, a, ProductKindQuota, 1, wantHit, wantMiss, wantOut)

	// 走真实建单路径（newPayOrderRowSnap + productSnapshotOf），不手工 UPDATE
	// 造数据：手工写快照测不到「下单时到底抄了哪些字段」，而漏抄正是要防的 bug。
	// 不调 requestPayOrder：那一步要跟支付平台打交道，与本用例无关。
	product, err := a.ProductByID(pid)
	if err != nil || product == nil {
		t.Fatalf("读回商品失败: %v", err)
	}
	order, err := a.newPayOrderRowSnap(uid, 3000, "测试商品", Itoa(pid), productSnapshotOf(product))
	if err != nil {
		t.Fatalf("建单失败: %v", err)
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM pay_orders WHERE out_trade_no = ?", order.OutTradeNo) })
	// 分项额度也必须在建单时就进快照
	snap, err := a.PayOrderByNo(order.OutTradeNo)
	if err != nil || snap == nil {
		t.Fatalf("读回订单失败: %v", err)
	}
	if !snap.HasSnapshot {
		t.Fatal("挂商品的订单必须写快照，否则发货会按付款时的商品配置发")
	}
	if snap.SnapTokensHit != wantHit || snap.SnapTokensMiss != wantMiss || snap.SnapTokensOut != wantOut {
		t.Fatalf("快照漏抄分项额度：期望 %d/%d/%d，实际 %d/%d/%d",
			wantHit, wantMiss, wantOut, snap.SnapTokensHit, snap.SnapTokensMiss, snap.SnapTokensOut)
	}

	// 付款前管理员把商品改回历史包（三项清 0、单列额度改成 100）
	if _, _, err := a.DB.Exec(
		"UPDATE products SET tokens_hit = 0, tokens_miss = 0, tokens_out = 0, "+
			"token_limit = 100 WHERE id = ?", pid); err != nil {
		t.Fatalf("改商品失败: %v", err)
	}
	// 必须重新读回订单：入账路径读的才是带快照的行
	order, err = a.PayOrderByNo(order.OutTradeNo)
	if err != nil || order == nil {
		t.Fatalf("重新读回订单失败: %v", err)
	}
	if err := a.settlePaidOrder(order, "PLAT_SNAP_PARTS"); err != nil {
		t.Fatalf("入账失败: %v", err)
	}

	hit, miss, out := grantBatchParts(t, a, uid)
	if hit != wantHit || miss != wantMiss || out != wantOut {
		t.Fatalf("必须按下单时的快照发分项包 %d/%d/%d，实际 %d/%d/%d"+
			"（按改后的配置发 = 用户付分项价拿到历史包）",
			wantHit, wantMiss, wantOut, hit, miss, out)
	}
}

// TestDeliverLegacyProductStaysLegacy 存量商品（三项全 0）发货后仍是历史包
//
// 这是灰度的另一半：老商品不能因为本次改造而突然变成「三项全 0 的分项包」
// ——那会被 HasParts 判成历史包没错，但若哪天真按分项扣，
// 三项全 0 意味着「进来就判定用尽」，用户付钱后立刻不能用。
func TestDeliverLegacyProductStaysLegacy(t *testing.T) {
	a := newDeliverTestApp(t)
	uid := newDeliverTestUser(t, a, 0)
	pid := newDeliverTestProduct(t, a, ProductKindQuota, 1, 777, 0)
	order := newCreatedOrder(t, a, uid, pid, 3000)

	if err := a.settlePaidOrder(order, "PLAT_LEGACY_PARTS"); err != nil {
		t.Fatalf("入账失败: %v", err)
	}
	hit, miss, out := grantBatchParts(t, a, uid)
	if hit != 0 || miss != 0 || out != 0 {
		t.Fatalf("存量商品的三项必须保持 0（历史包），实际 %d/%d/%d", hit, miss, out)
	}
	rows := userGrantRows(t, a, uid)
	if len(rows) != 1 {
		t.Fatalf("应恰好发一份额度包，实际 %d 份", len(rows))
	}
	if got := int64Of(rows[0], "token_limit"); got != 777 {
		t.Fatalf("存量商品必须仍按单列 token_limit 发 777，实际 %d", got)
	}
}
