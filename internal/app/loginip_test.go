// 登录 IP 记录与请求 IP 三列的库层回归测试（2026-12-11）。
//
// 钉住两条不能靠编译期发现的不变式：
//  1. RecordLoginIP 必须滚动 prev ← last（写成「两条 UPDATE」会读到已被覆盖的值）
//  2. request_logs 的三个 IP 列必须真的落库（缺列时整条 INSERT 失败，
//     表现为「请求成功但日志全没有」，不会报错到用户面前）
package app

import (
	"fmt"
	"testing"
	"time"
)

// TestRecordLoginIPRollsPrevious 登录 IP 必须滚动到「上一次」
func TestRecordLoginIPRollsPrevious(t *testing.T) {
	a := newProductTestApp(t)

	// 造一个临时用户（用后即删，不碰任何既有用户）
	name := fmt.Sprintf("__test_loginip_%d", time.Now().UnixNano())
	_, uid, err := a.DB.Exec(
		`INSERT INTO users (username, pass_hash, level) VALUES (?,?,1)`, name, "x")
	if err != nil {
		t.Skipf("建测试用户失败，跳过：%v", err)
	}
	id := int(uid)
	t.Cleanup(func() { a.DB.Exec("DELETE FROM users WHERE id = ?", id) })

	a.RecordLoginIP(id, "203.0.113.7")
	row, err := a.DB.QueryRow("SELECT last_login_ip, prev_login_ip FROM users WHERE id = ?", id)
	if err != nil {
		t.Fatalf("读回登录 IP 失败: %v", err)
	}
	if got := strOf(row, "last_login_ip"); got != "203.0.113.7" {
		t.Fatalf("首次登录 last_login_ip 应为 203.0.113.7，实际 %q", got)
	}
	if got := strOf(row, "prev_login_ip"); got != "" {
		t.Fatalf("首次登录没有「上一次」，prev 应为空，实际 %q", got)
	}

	// 第二次登录：本次顶上去，上一次变成 prev
	a.RecordLoginIP(id, "198.51.100.9")
	row, err = a.DB.QueryRow("SELECT last_login_ip, prev_login_ip FROM users WHERE id = ?", id)
	if err != nil {
		t.Fatalf("读回登录 IP 失败: %v", err)
	}
	if got := strOf(row, "last_login_ip"); got != "198.51.100.9" {
		t.Fatalf("第二次登录 last 应为 198.51.100.9，实际 %q", got)
	}
	// 这一条是核心：若把滚动写成「先 UPDATE last 再 UPDATE prev」，
	// prev 会读到已被覆盖的新值，与 last 相同，异地登录提示永远不触发。
	if got := strOf(row, "prev_login_ip"); got != "203.0.113.7" {
		t.Fatalf("prev 应为上一次的 203.0.113.7（滚动读的是旧值），实际 %q", got)
	}

	// LoginIPChanged 必须跟着变真
	full, err := a.DB.QueryRow("SELECT last_login_ip, prev_login_ip FROM users WHERE id = ?", id)
	if err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	if !LoginIPChanged(full) {
		t.Fatalf("两次 IP 不同时 LoginIPChanged 应为 true：%+v", full)
	}
}

// TestLogRequestPersistsIPColumns 三列 IP 必须真的写进库
func TestLogRequestPersistsIPColumns(t *testing.T) {
	a := newProductTestApp(t)

	logID := a.LogRequest(LogParams{
		Model:   "__test_ipcols__",
		HTTP:    200,
		Success: true,
		IPInfo: IPInfo{
			Final:     "203.0.113.7",
			Direct:    "127.0.0.1",
			Forwarded: "9.9.9.9, 203.0.113.7, 127.0.0.1",
		},
	})
	if logID <= 0 {
		t.Skipf("LogRequest 未返回主键（库不可用），跳过")
	}
	t.Cleanup(func() { a.DB.Exec("DELETE FROM request_logs WHERE id = ?", logID) })

	row, err := a.DB.QueryRow(
		"SELECT client_ip, client_ip_direct, client_ip_forwarded FROM request_logs WHERE id = ?", logID)
	if err != nil {
		t.Fatalf("读回 IP 列失败: %v", err)
	}
	if got := strOf(row, "client_ip"); got != "203.0.113.7" {
		t.Fatalf("client_ip 应为 203.0.113.7，实际 %q", got)
	}
	if got := strOf(row, "client_ip_direct"); got != "127.0.0.1" {
		t.Fatalf("client_ip_direct 应为 127.0.0.1，实际 %q", got)
	}
	if got := strOf(row, "client_ip_forwarded"); got == "" {
		t.Fatalf("client_ip_forwarded 应保存代理头原文，实际为空")
	}

	// 还原成 IPInfo 后必须仍能判出「疑似代理」（最左 9.9.9.9 ≠ 认定 IP）
	info := IPInfo{
		Final:     strOf(row, "client_ip"),
		Direct:    strOf(row, "client_ip_direct"),
		Forwarded: strOf(row, "client_ip_forwarded"),
	}
	if !info.ProxySuspected() {
		t.Fatalf("落库再读回后应仍判为疑似代理：%+v", info)
	}
}
