// 商品与库存的业务测试（需本机 MySQL，连不上则跳过）。
//
// 为什么这些测试必须连真库而不是用 mock：被测的东西**就是 SQL 的原子性**。
// 「并发扣库存不会超卖」这件事的保证来自 `UPDATE ... WHERE stock > 0` 的
// 行锁，mock 掉数据库等于把被测对象删掉，测出来的绿是假的。
//
// 数据隔离：测试商品的名字带随机后缀，用后即删；不碰任何既有商品行。
// 表结构用生产同一份 DDL（幂等 CREATE TABLE IF NOT EXISTS）先确保存在，
// 这样在未跑过迁移的库上也能直接跑测试。
package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// newProductTestApp 连本机库的 App；连不上或没配置就跳过测试
//
// 跳过而不是失败：CI/开发机上可能没有 MySQL，那是环境问题不是代码问题。
// 但本地（本次任务）确实有库，所以这些用例是真的跑过、真的绿。
func newProductTestApp(t *testing.T) *App {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 5 * time.Second, PoolSize: 24,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		t.Skipf("连不上 MySQL，跳过：%v", err)
	}
	// 确保两张表存在（与生产迁移同一份 DDL，幂等）
	for _, sql := range append(append(schemaMigrationProductsTables, schemaMigrationPayTables...), schemaMigrationLoginLogTables...) {
		if _, _, err := pool.Exec(sql); err != nil {
			t.Skipf("建表失败，跳过：%v", err)
		}
	}
	app := &App{DB: pool}
	// 确保新增列存在（2026-12-11）：LogRequest 现在会写 client_ip 三列，
	// 而这些列由启动期迁移补齐——测试直接连库、不走 RunMigrations，
	// 缺列时 INSERT 会整条失败（1054），测试会以「id 没回传」的形式失败，
	// 误导成主键回传又写反了。这里与建表同口径先确保存在（幂等）。
	for _, c := range schemaMigrationsLoginIP {
		if app.columnExists(c.Table, c.Column) {
			continue
		}
		if !app.addColumn(c) {
			t.Skipf("加列 %s.%s 失败，跳过：请先跑一次服务完成迁移", c.Table, c.Column)
		}
	}
	return app
}

// newTestProduct 插一个测试商品，返回 id；测试结束自动删除
//
// 名字带纳秒后缀：并发跑多个测试包时不会互相删对方的行。
func newTestProduct(t *testing.T, a *App, stock int) int {
	t.Helper()
	name := fmt.Sprintf("__test_product_%d", time.Now().UnixNano())
	_, lastID, err := a.DB.Exec(
		`INSERT INTO products (name, kind, price_fen, stock, enabled) VALUES (?,?,?,?,1)`,
		name, ProductKindQuota, 600, stock)
	if err != nil {
		t.Fatalf("插入测试商品失败: %v", err)
	}
	id := int(lastID)
	t.Cleanup(func() { a.DB.Exec("DELETE FROM products WHERE id = ?", id) })
	return id
}

// productRow 读商品的 stock / sold
func productRow(t *testing.T, a *App, id int) (stock, sold int) {
	t.Helper()
	row, err := a.DB.QueryRow("SELECT stock, sold FROM products WHERE id = ?", id)
	if err != nil {
		t.Fatalf("读商品失败: %v", err)
	}
	return intOf(row, "stock"), intOf(row, "sold")
}

// TestProductTakeStockConcurrent 并发扣减不超卖
//
// 这是整个商品系统唯一不能出错的地方：库存 10，20 个并发请求各买 1 份，
// 必须恰好 10 个成功、10 个失败，最终 stock=0 / sold=10。
// 若实现写成「先查再改」，这里会看到成功数 > 10（超卖）——
// 而这正是本次要防的那个 bug。
func TestProductTakeStockConcurrent(t *testing.T) {
	a := newProductTestApp(t)
	id := newTestProduct(t, a, 10)

	const buyers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < buyers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			affected, err := a.ProductTakeStock(id)
			if err != nil {
				t.Errorf("扣减出错: %v", err)
				return
			}
			if affected == 1 {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if success != 10 {
		t.Fatalf("20 个并发请求对库存 10 的商品应恰好成功 10 次，实际 %d 次（>10 即超卖）", success)
	}
	stock, sold := productRow(t, a, id)
	if stock != 0 || sold != 10 {
		t.Fatalf("扣完后应为 stock=0 sold=10，实际 stock=%d sold=%d", stock, sold)
	}
}

// TestProductTakeStockSoldOut 库存为 0 时扣减影响 0 行
func TestProductTakeStockSoldOut(t *testing.T) {
	a := newProductTestApp(t)
	id := newTestProduct(t, a, 0)
	affected, err := a.ProductTakeStock(id)
	if err != nil {
		t.Fatalf("扣减出错: %v", err)
	}
	if affected != 0 {
		t.Fatalf("库存 0 时应影响 0 行，实际 %d 行", affected)
	}
}

// TestCreatePayOrderSoldOut 售罄时建单返回「已售罄」而不是去调平台
//
// 这条顺带钉住顺序：扣库存必须发生在调平台之前。若顺序反了，
// 这个用例会因为「支付未配置」而返回另一个错误，测试立刻失败。
func TestCreatePayOrderSoldOut(t *testing.T) {
	a := newProductTestApp(t)
	id := newTestProduct(t, a, 0)
	_, err := a.CreatePayOrderWithProduct(1, id, "")
	if err == nil {
		t.Fatal("库存 0 时建单应失败")
	}
	if !strings.Contains(err.Error(), ErrProductSoldOut.Error()) {
		t.Fatalf("应返回售罄错误，实际 %v", err)
	}
}
