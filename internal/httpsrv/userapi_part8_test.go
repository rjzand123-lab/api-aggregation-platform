// 限速三态判定（throttleDeny）的回归测试 —— 2026-12-07 线上事故。
//
// 事故：用户端与管理端登录都把 mydb 的「无行」当成「查询失败」，按 fail-closed
// 直接锁定，于是任何人第一次输入账号密码就收到「尝试过于频繁，请 15 分钟后再试」，
// 登录完全不可用（日志：查询限速计数失败，按已锁定处理: mydb: no rows）。
//
// 本测试钉死三态：无行=放行 / 达阈值=锁定 / 真故障=fail-closed。
package httpsrv

import (
	"errors"
	"fmt"
	"testing"

	"aiapigo/internal/mydb"
)

// 窗口内一条计数都没有（ErrNoRows）是正常路径，必须放行。
func TestThrottleDenyNoRowsPasses(t *testing.T) {
	if throttleDeny(nil, mydb.ErrNoRows, throttleMaxFails, "test") {
		t.Fatal("ErrNoRows 必须放行，不能当成查询失败锁定")
	}
	// 包装过的 ErrNoRows 同样不能误判（errors.Is 而非 == 的原因）
	if throttleDeny(nil, fmt.Errorf("query: %w", mydb.ErrNoRows), throttleMaxFails, "test") {
		t.Fatal("包装后的 ErrNoRows 必须放行")
	}
}

// 计数未达阈值放行，达到阈值锁定。
func TestThrottleDenyThreshold(t *testing.T) {
	row := func(n any) map[string]any { return map[string]any{"count": n} }
	if throttleDeny(row(int64(throttleMaxFails-1)), nil, throttleMaxFails, "test") {
		t.Fatalf("%d 次失败未达阈值 %d，必须放行", throttleMaxFails-1, throttleMaxFails)
	}
	if !throttleDeny(row(int64(throttleMaxFails)), nil, throttleMaxFails, "test") {
		t.Fatalf("达到阈值 %d 必须锁定", throttleMaxFails)
	}
	// MySQL 文本协议可能把数值当字符串返回（intOfAny 已兼容）
	if !throttleDeny(row("5"), nil, 5, "test") {
		t.Fatal("字符串形式的 count 也必须能比较")
	}
}

// 真正的查询失败（DB 不可用）仍要 fail-closed。
func TestThrottleDenyDBErrorFailsClosed(t *testing.T) {
	if !throttleDeny(nil, errors.New("connection refused"), throttleMaxFails, "test") {
		t.Fatal("DB 故障必须 fail-closed（按已锁定处理）")
	}
}
