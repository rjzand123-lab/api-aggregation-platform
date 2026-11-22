// 源保存的归属判定回归测试
//
// 这是一次真实事故的回归：后台「添加反代」后，该源立刻无法再编辑，
// 报「源不存在或无权修改」。
//
// 根因：全局源在 api_sources 里用 user_id IS NULL 表示，但新增时
// INSERT 写的是 0。NULL 与 0 在 SQL 里不相等，于是：
//   新增 → user_id=0 → 编辑时 WHERE ... user_id IS NULL 匹配不到 → 报无权。
//
// 修复两层：
//  1. 新增时 UserID==0 写 NULL（不再产生脏数据）
//  2. 编辑判定同时接受 NULL 与 0（兼容历史脏数据）
package app

import (
	"os"
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// smTestApp 连接真实库的 App；不可用时返回 nil（调用方 skip）
func smTestApp(t *testing.T) *App {
	t.Helper()
	roots := []string{}
	if r := os.Getenv("API_ROOT"); r != "" {
		roots = append(roots, r)
	}
	roots = append(roots, "/www/wwwroot/api.yiqion.cn")

	for _, root := range roots {
		cfg, err := config.Load(root)
		if err != nil || cfg == nil || cfg.DB.Host == "" {
			continue
		}
		loc, e := time.LoadLocation(cfg.Timezone)
		if e != nil {
			loc = time.FixedZone("CST", 8*3600)
		}
		a := &App{
			Cfg: cfg,
			DB: mydb.Open(mydb.Config{
				Host: cfg.DB.Host, Port: cfg.DB.Port,
				User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
				Timeout: 5 * time.Second, PoolSize: 4,
			}),
			loc: loc,
			l1:  newTTLCache(),
		}
		if _, err := a.DB.QueryRow("SELECT 1"); err != nil {
			continue
		}
		return a
	}
	return nil
}

// TestSaveGlobalSourceWritesNullUserID 新增全局源必须写 NULL 而非 0
//
// 写 0 会让该源「建完就改不了」——这是本次事故的直接原因。
func TestSaveGlobalSourceWritesNullUserID(t *testing.T) {
	a := smTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}

	name := "__test_global_src"
	// 清理可能的残留
	a.DB.Exec("DELETE FROM api_sources WHERE name = ?", name)

	res := a.SaveUserSource(SaveSourceInput{
		UserID:   0, // 全局源
		Name:     name,
		BaseURL:  "https://example.invalid",
		Protocol: "workbuddy",
		Status:   0,
	})
	if res.Err != "" {
		t.Fatalf("新增失败：%s", res.Err)
	}
	defer a.DB.Exec("DELETE FROM api_sources WHERE id = ?", res.ID)

	// 关键断言：user_id 必须是 NULL
	row, err := a.DB.QueryRow("SELECT user_id FROM api_sources WHERE id = ?", res.ID)
	if err != nil || row == nil {
		t.Fatalf("查不到刚建的源：%v", err)
	}
	if row["user_id"] != nil {
		t.Fatalf("全局源 user_id 必须是 NULL，实际 %#v（写 0 会导致之后无法编辑）", row["user_id"])
	}
}

// TestEditGlobalSourceAfterCreate 新建后必须能立刻编辑
//
// 这是用户实际遇到的场景：添加反代 → 想改一下 → 报「源不存在或无权修改」。
func TestEditGlobalSourceAfterCreate(t *testing.T) {
	a := smTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}

	name := "__test_edit_src"
	a.DB.Exec("DELETE FROM api_sources WHERE name LIKE '__test_edit%'")

	res := a.SaveUserSource(SaveSourceInput{
		UserID: 0, Name: name, BaseURL: "https://example.invalid",
		Protocol: "workbuddy", Status: 0,
	})
	if res.Err != "" {
		t.Fatalf("新增失败：%s", res.Err)
	}
	id := res.ID
	defer a.DB.Exec("DELETE FROM api_sources WHERE id = ?", id)

	// 紧接着编辑同一源
	res2 := a.SaveUserSource(SaveSourceInput{
		ID: id, UserID: 0, Name: name + "_renamed",
		BaseURL: "https://example.invalid", Protocol: "workbuddy", Status: 0,
	})
	if res2.Err != "" {
		t.Fatalf("新建后立刻编辑应成功，实际报错：%s（说明 user_id 写成了 0 而非 NULL）", res2.Err)
	}
}

// TestEditToleratesLegacyZeroUserID 兼容历史脏数据（user_id=0）
//
// 修复前已经产生了 user_id=0 的源，它们不能变成永久不可编辑的死数据。
func TestEditToleratesLegacyZeroUserID(t *testing.T) {
	a := smTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}

	name := "__test_legacy_src"
	a.DB.Exec("DELETE FROM api_sources WHERE name LIKE '__test_legacy%'")

	// 直接插入一条 user_id=0 的脏数据（模拟修复前的历史记录）
	_, lastID, err := a.DB.Exec(
		`INSERT INTO api_sources (user_id, name, base_url, protocol, tier, balance_url, priority, status)
		 VALUES (0, ?, 'https://example.invalid', 'workbuddy', 0, '', 100, 0)`, name)
	if err != nil {
		t.Fatalf("插入脏数据失败：%v", err)
	}
	id := int(lastID)
	defer a.DB.Exec("DELETE FROM api_sources WHERE id = ?", id)

	// 编辑必须能成功（判定要同时接受 NULL 与 0）
	res := a.SaveUserSource(SaveSourceInput{
		ID: id, UserID: 0, Name: name + "_fixed",
		BaseURL: "https://example.invalid", Protocol: "workbuddy", Status: 0,
	})
	if res.Err != "" {
		t.Fatalf("历史 user_id=0 的源应仍可编辑，实际报错：%s", res.Err)
	}
}

// TestEditRejectsOtherUsersSource 归属校验不能被放宽成「谁都能改」
//
// 修 NULL/0 兼容时最容易的失误是把条件写成恒真，导致 IDOR 漏洞。
func TestEditRejectsOtherUsersSource(t *testing.T) {
	a := smTestApp(t)
	if a == nil {
		t.Skip("无数据库")
	}

	name := "__test_owned_src"
	a.DB.Exec("DELETE FROM api_sources WHERE name LIKE '__test_owned%'")

	// 建一个属于 user 999999 的源
	_, lastID, err := a.DB.Exec(
		`INSERT INTO api_sources (user_id, name, base_url, protocol, tier, balance_url, priority, status)
		 VALUES (999999, ?, 'https://example.invalid', 'workbuddy', 0, '', 100, 0)`, name)
	if err != nil {
		t.Fatalf("插入失败：%v", err)
	}
	id := int(lastID)
	defer a.DB.Exec("DELETE FROM api_sources WHERE id = ?", id)

	// 以全局身份（UserID=0）改别人的源，必须被拒
	res := a.SaveUserSource(SaveSourceInput{
		ID: id, UserID: 0, Name: name + "_hijack",
		BaseURL: "https://example.invalid", Protocol: "workbuddy", Status: 0,
	})
	if res.Err == "" {
		t.Fatal("全局身份不该能修改他人拥有的源（IDOR）")
	}

	// 以另一个用户身份改，也必须被拒
	res2 := a.SaveUserSource(SaveSourceInput{
		ID: id, UserID: 888888, Name: name + "_hijack2",
		BaseURL: "https://example.invalid", Protocol: "workbuddy", Status: 0,
	})
	if res2.Err == "" {
		t.Fatal("其他用户不该能修改该源（IDOR）")
	}
}
