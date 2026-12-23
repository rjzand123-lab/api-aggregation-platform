// 账号层「新会话」复查的回归测试（2026-12-09）
//
// 锁定的缺陷：改造前 failover_keys.go 只要绑定属于当前源就直接用 KeyID，
// 不复查 ShouldTreatAsNewSession；而选源层与切源判定都复查过。
// 结果是「选源层判新会话、账号层仍锁旧账号」——识别改了但调度没改的假修复。
package app

import (
	"testing"
	"time"
)

// switchApp 构造一个只带 settings 内存缓存的 App（不接 DB/Redis）
//
// SettingGet 在 l1 命中时直接返回缓存值，所以这里预置开关即可，
// 不需要真实数据库。l1 未初始化时 SettingGet 会直接返回缺省值（全关）。
func switchApp(t *testing.T, kv map[string]string) *App {
	t.Helper()
	a := &App{l1: newTTLCache()}
	for k, v := range kv {
		a.l1.set("setting:"+k, v, time.Minute)
	}
	return a
}

// TestBoundKeyForRequestSwitchOffKeepsOldBehavior 开关关闭：行为与改造前一致
func TestBoundKeyForRequestSwitchOffKeepsOldBehavior(t *testing.T) {
	a := switchApp(t, nil)
	route := &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 100}

	// 消息数回退（100 → 2）在开关关闭时**仍应锁定旧账号**
	if got := a.boundKeyForRequest(route, 2); got != 741 {
		t.Fatalf("开关关闭时应保持旧行为（锁定 741），得到 %d", got)
	}
}

// TestBoundKeyForRequestSwitchOnRejectsNewSession 开关打开：回退判新会话，不锁
func TestBoundKeyForRequestSwitchOnRejectsNewSession(t *testing.T) {
	a := switchApp(t, map[string]string{SettingAccountSessionGuard: "1"})
	route := &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 100}

	if got := a.boundKeyForRequest(route, 2); got != 0 {
		t.Fatalf("消息数回退应判为新会话、不锁定，得到 %d", got)
	}
	// 同一会话继续（100 → 102）仍应锁定
	if got := a.boundKeyForRequest(route, 102); got != 741 {
		t.Fatalf("同一会话应继续锁定 741，得到 %d", got)
	}
}

// TestBoundKeyForRequestInvalidRoute 无效绑定一律不锁
func TestBoundKeyForRequestInvalidRoute(t *testing.T) {
	a := switchApp(t, map[string]string{SettingAccountSessionGuard: "1"})
	if got := a.boundKeyForRequest(&SessionRoute{}, 10); got != 0 {
		t.Fatalf("无效绑定不应锁定，得到 %d", got)
	}
	if got := a.boundKeyForRequest(nil, 10); got != 0 {
		t.Fatalf("nil 绑定不应锁定，得到 %d", got)
	}
}

// TestSessionSwitchesDefaultOff 两个开关默认都关
func TestSessionSwitchesDefaultOff(t *testing.T) {
	a := switchApp(t, nil)
	if a.MessagesBoundPriorityOn() {
		t.Fatal("messages_bound_priority 默认必须关闭")
	}
	if a.AccountSessionGuardOn() {
		t.Fatal("account_session_guard 默认必须关闭")
	}
}

// TestSessionSwitchesIndependent 两个开关互不影响（可分别回滚）
func TestSessionSwitchesIndependent(t *testing.T) {
	onlyMessages := switchApp(t, map[string]string{SettingMessagesBoundPriority: "1"})
	if !onlyMessages.MessagesBoundPriorityOn() {
		t.Fatal("只开 messages_bound_priority 时它应为开")
	}
	if onlyMessages.AccountSessionGuardOn() {
		t.Fatal("account_session_guard 不应被连带打开")
	}

	onlyGuard := switchApp(t, map[string]string{SettingAccountSessionGuard: "1"})
	if !onlyGuard.AccountSessionGuardOn() {
		t.Fatal("只开 account_session_guard 时它应为开")
	}
	if onlyGuard.MessagesBoundPriorityOn() {
		t.Fatal("messages_bound_priority 不应被连带打开")
	}
}
