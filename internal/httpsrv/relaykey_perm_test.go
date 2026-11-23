// 反代密钥（key_type=6）权限的回归测试。
//
// 事故（2026-11-22 发现，疑为长期存在）：
//
//	用户端 key_create 完全不读 body.key_type，只按 key_tiers 掩码推导类型。
//	前端勾「反代渠道」发的是 {"key_type":6} 且**纯反代不带 key_tiers**，于是：
//	    mask = 0 → `if mask == 0 { mask = allowed }` 补成该等级最大掩码(15)
//	    → KeyTypeFromMask(15) = 5（全权限）
//	key_type=6 被彻底丢掉，用户拿到的是**权限更大的全权限密钥**：
//	SourceAllowedFor 对 5 是「反代源与普通源全放行」，而真正的 6 走普通源时
//	还受 tierMask 限制。这不是「反代不生效」，是提权。
//
// 同时锁死 key_tiers_update 的同类提权：该路由曾直接采信客户端传来的 key_type，
// 传 5 即可把自己的密钥改成全权限。
package httpsrv

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// userKeyCreate 以某用户的会话发起 key_create，返回 HTTP 码与解析后的响应
func userKeyCreate(t *testing.T, s *Server, uid int, body string) (int, map[string]any) {
	t.Helper()
	urow, err := s.App.DB.QueryRow("SELECT id, username FROM users WHERE id = ?", uid)
	if err != nil || urow == nil {
		t.Skipf("用户 %d 不存在", uid)
	}
	sess, sid := s.sess.create(uid, strOf(urow, "username"), "user")
	req := httptest.NewRequest(http.MethodPost, "/api/user.php?route=key_create", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", sess.CSRF)
	req.AddCookie(&http.Cookie{Name: userCookieName, Value: sid})
	rec := httptest.NewRecorder()
	s.handleUserAPI(rec, req)

	var resp struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
		Err  string         `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return rec.Code, map[string]any{"ok": resp.OK, "error": resp.Err, "data": resp.Data}
}

// TestRelayKeyCreateStoresType6 反代密钥必须真的存成 key_type=6
func TestRelayKeyCreateStoresType6(t *testing.T) {
	s := testServer(t)

	// 找一个有反代权限（level>=4）的用户
	urow, err := s.App.DB.QueryRow("SELECT id FROM users WHERE level >= 4 ORDER BY id LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有 level>=4 的用户，无法验证反代创建")
	}
	uid := intOfAny(urow, "id")

	// 前端纯反代的真实提交体：只有 key_type=6，不带 key_tiers
	code, resp := userKeyCreate(t, s, uid, fmt.Sprintf(`{"name":"ZZTEST-RelayPure","key_type":6}`))
	if code != 200 {
		t.Fatalf("创建失败 HTTP %d: %v", code, resp["error"])
	}
	row, _ := s.App.DB.QueryRow(
		"SELECT id, key_type, key_tiers FROM client_keys WHERE user_id = ? ORDER BY id DESC LIMIT 1", uid)
	if row == nil {
		t.Fatal("未查到刚创建的密钥")
	}
	defer s.App.DB.Exec("DELETE FROM client_keys WHERE id = ?", intOfAny(row, "id"))

	gotType := intOfAny(row, "key_type")
	gotMask := intOfAny(row, "key_tiers")
	if gotType == 5 {
		t.Fatalf("❌ 提权：纯反代密钥被存成 key_type=5（全权限），应为 6")
	}
	if gotType != app.KEYTypeRelay {
		t.Fatalf("反代密钥 key_type=%d，应为 %d", gotType, app.KEYTypeRelay)
	}
	if gotMask != 0 {
		t.Fatalf("纯反代密钥 key_tiers=%d，应为 0（不该顺带获得公共档位）", gotMask)
	}
}

// TestRelayKeyCreateRequiresLevel 非特权用户建反代密钥必须 403
//
// 前端用 me.can_relay 控制勾选框是否渲染，但可见性不是权限——
// 直接构造请求就能绕过，后端必须独立校验。
func TestRelayKeyCreateRequiresLevel(t *testing.T) {
	s := testServer(t)

	urow, err := s.App.DB.QueryRow("SELECT id, level FROM users WHERE level < 4 ORDER BY id LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有 level<4 的用户")
	}
	uid := intOfAny(urow, "id")

	before, _ := s.App.DB.QueryRow("SELECT COUNT(*) c FROM client_keys WHERE user_id = ?", uid)

	code, _ := userKeyCreate(t, s, uid, `{"name":"ZZTEST-RelayDeny","key_type":6}`)
	if code != 403 {
		t.Fatalf("非特权用户建反代密钥 HTTP=%d，应 403", code)
	}

	after, _ := s.App.DB.QueryRow("SELECT COUNT(*) c FROM client_keys WHERE user_id = ?", uid)
	if intOfAny(after, "c") != intOfAny(before, "c") {
		t.Fatal("403 之后仍然写入了密钥记录")
	}
}

// TestKeyTypeUpdateCannotEscalate 改档位时不得通过传 key_type 提权
func TestKeyTypeUpdateCannotEscalate(t *testing.T) {
	s := testServer(t)

	urow, err := s.App.DB.QueryRow("SELECT id, level FROM users WHERE level < 4 ORDER BY id LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有 level<4 的用户")
	}
	uid := intOfAny(urow, "id")

	// 直接插一把普通密钥（key_type=0, mask=1）
	_, kid, err := s.App.DB.Exec(
		`INSERT INTO client_keys (user_id,name,key_value,key_type,key_tiers,enabled)
		 VALUES (?,?,?,0,1,1)`, uid, "ZZTEST-Escalate", "h:zztest-escalate")
	if err != nil {
		t.Fatalf("插入测试密钥失败: %v", err)
	}
	defer s.App.DB.Exec("DELETE FROM client_keys WHERE id = ?", kid)

	call := func(body string) int {
		sess, sid := s.sess.create(uid, "x", "user")
		req := httptest.NewRequest(http.MethodPost,
			"/api/user.php?route=key_tiers_update", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", sess.CSRF)
		req.AddCookie(&http.Cookie{Name: userCookieName, Value: sid})
		rec := httptest.NewRecorder()
		s.handleUserAPI(rec, req)
		return rec.Code
	}

	// ① 传 key_type=5 试图提权：允许 200，但库里绝不能变成 5
	call(fmt.Sprintf(`{"id":%d,"key_tiers":1,"key_type":5}`, kid))
	row, _ := s.App.DB.QueryRow("SELECT key_type FROM client_keys WHERE id = ?", kid)
	if got := intOfAny(row, "key_type"); got == 5 {
		t.Fatal("❌ 提权：传 key_type=5 后密钥变成了全权限")
	}

	// ② 非特权用户传 key_type=6：必须 403
	if code := call(fmt.Sprintf(`{"id":%d,"key_tiers":1,"key_type":6}`, kid)); code != 403 {
		t.Fatalf("非特权用户设置反代 HTTP=%d，应 403", code)
	}
	row, _ = s.App.DB.QueryRow("SELECT key_type FROM client_keys WHERE id = ?", kid)
	if got := intOfAny(row, "key_type"); got == app.KEYTypeRelay {
		t.Fatal("❌ 非特权用户仍被设成了反代密钥")
	}
}
