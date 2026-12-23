// 谷价版预设商品补全的数据库测试（需本机 MySQL，连不上则跳过）。
//
// ## 为什么这个测试要自己收尾（重要）
//
// 项目测试连的是**真实数据库**（见 product_test.go 的 newProductTestApp），
// 不是临时库。本迁移会批量插入商品行，跑一次就改生产货架——所以这里
// 先记下测试前已存在的谷价版 id，结束时只删自己新插的那批。
//
// 覆盖三条「破了就卖错」的口径：
//
//	① 每个全峰版商品补出一个谷价版，名字/备注能被判成谷价版
//	② 谷价版额度按谷价基准算，必须比同价高峰版多
//	③ 迁移幂等：重跑不会重复插
package app

import (
	"fmt"
	"testing"
)

// TestMigrateValleyProducts 补全谷价版商品
func TestMigrateValleyProducts(t *testing.T) {
	a := newDeliverTestApp(t)

	// 测试前已有的谷价版 id：结束时只删「本次新增」的那些，
	// 绝不碰线上已有商品（否则跑一次测试就把货架清空）。
	pre := map[int]bool{}
	if rows, err := a.DB.Query("SELECT id FROM products WHERE kind = 'quota' AND remark LIKE '%谷价版%'"); err == nil {
		for _, r := range rows {
			pre[intOf(r, "id")] = true
		}
	}
	t.Cleanup(func() {
		rows, err := a.DB.Query("SELECT id FROM products WHERE kind = 'quota' AND remark LIKE '%谷价版%'")
		if err != nil {
			return
		}
		for _, r := range rows {
			id := intOf(r, "id")
			if !pre[id] {
				a.DB.Exec("DELETE FROM products WHERE id = ?", id)
			}
		}
		a.DB.Exec("DELETE FROM products WHERE name LIKE '__测试初级包%'")
		a.DB.Exec("DELETE FROM settings WHERE skey = ?", planValleyProductsMarkKey)
	})

	// 造一个干净的高峰版母版（唯一名字，避免与线上商品撞名）
	priceFen := 9800
	name := fmt.Sprintf("__测试初级包·%.2f元", float64(priceFen)/100)
	_, id, err := a.DB.Exec(
		"INSERT INTO products (name, kind, price_fen, tier_mask, token_limit, expire_days, stock, sold, enabled, sort, remark) "+
			"VALUES (?, 'quota', ?, 1, 100, 0, 10, 0, 1, 900001, '全峰版·测试母版')",
		name, priceFen)
	if err != nil {
		t.Skipf("插测试商品失败（跳过）: %v", err)
	}
	motherID := int(id)

	// 清标记，让迁移真的跑
	a.DB.Exec("DELETE FROM settings WHERE skey = ?", planValleyProductsMarkKey)

	ran, n, err := a.MigrateValleyProducts()
	if err != nil {
		t.Fatalf("迁移报错: %v", err)
	}
	if !ran {
		t.Fatal("迁移没执行（settings 标记已存在？）")
	}
	if n <= 0 {
		t.Fatalf("没有补出任何谷价版商品，新增 %d 个", n)
	}

	// ① 谷价版商品存在，且备注能被统一判据认成谷价版
	wantName := "__测试初级包·谷价版·98.00元"
	row, err := a.DB.QueryRow("SELECT id, token_limit, remark FROM products WHERE name = ?", wantName)
	if err != nil || row == nil {
		t.Fatalf("没找到谷价版商品 %q（err=%v）", wantName, err)
	}
	if got := PlanVersionOfRemark(strOf(row, "remark")); got != PlanVersionValley {
		t.Fatalf("补出的商品备注 %q 被判成 %q，不是谷价版", strOf(row, "remark"), got)
	}

	// ② 谷价版额度必须比同价高峰版多（谷价基准更便宜）
	valleyTok := int64Of(row, "token_limit")
	mother, err := a.DB.QueryRow("SELECT token_limit FROM products WHERE id = ?", motherID)
	if err != nil || mother == nil {
		t.Fatalf("读母版失败: %v", err)
	}
	if valleyTok <= int64Of(mother, "token_limit") {
		t.Fatalf("谷价版额度 %d 不多于高峰版 %d，公式算反了", valleyTok, int64Of(mother, "token_limit"))
	}

	// ③ 幂等：再跑一次不能重复插
	a.DB.Exec("DELETE FROM settings WHERE skey = ?", planValleyProductsMarkKey)
	before, _ := a.DB.QueryRow("SELECT COUNT(*) AS n FROM products WHERE name LIKE '__测试初级包%'")
	_, _, err = a.MigrateValleyProducts()
	if err != nil {
		t.Fatalf("第二次迁移报错: %v", err)
	}
	after, _ := a.DB.QueryRow("SELECT COUNT(*) AS n FROM products WHERE name LIKE '__测试初级包%'")
	if intOf(before, "n") != intOf(after, "n") {
		t.Fatalf("重跑后商品数从 %d 变成 %d，幂等被破坏", intOf(before, "n"), intOf(after, "n"))
	}
}
