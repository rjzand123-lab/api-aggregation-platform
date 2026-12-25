// 会话绑定统一判定与迁移原因测试：选源层/账号层/切源层同一口径，legacy 与新引擎开关默认值。
package app

import (
	"testing"
	"time"

	"aiapigo/internal/config"
	mydb "aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
)

func TestShouldTreatExpiredBindingAsNewSession(t *testing.T) {
	now := time.Now()
	route := &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 10,
		ExpiresAt: now.Add(-time.Minute).Unix()}
	if !ShouldTreatAsNewSession(route, 10) {
		t.Fatal("绑定已过期应判为新会话（即使消息数未回退）")
	}
	route.ExpiresAt = now.Add(time.Hour).Unix()
	if ShouldTreatAsNewSession(route, 10) {
		t.Fatal("未过期且消息数未回退不应判新会话")
	}
	route.ExpiresAt = 0
	if ShouldTreatAsNewSession(route, 10) {
		t.Fatal("ExpiresAt=0（未知）应按消息数判定，不误判")
	}
	// 同一绑定三层一致：账号层 boundKeyForRequest 与统一入口同结论
	a := switchApp(t, map[string]string{SettingAccountSessionGuard: "1"})
	expired := &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 10,
		ExpiresAt: now.Add(-time.Minute).Unix()}
	host := a.ResolveSessionBindingHost(expired, 10)
	if host.Usable() || host.Reason != MigrateReasonExpired {
		t.Fatalf("统一判定应给出 expired，实际 usable=%v reason=%q", host.Usable(), host.Reason)
	}
	if got := a.boundKeyForRequest(expired, 10); got != 0 {
		t.Fatalf("过期绑定时账号层不应锁定，得到 %d", got)
	}
	locked, id := a.sessionLockedState(nil, bindCtx{Affinity: true, Fingerprint: "fp",
		SourceID: 79, MsgCount: 10, BoundRoute: expired}, nil)
	if locked || id != 0 {
		t.Fatalf("切源判定不应锁定过期绑定，得到 locked=%v id=%d", locked, id)
	}
}

func TestBoundKeyForRequestAgreesWithResolveHost(t *testing.T) {
	a := switchApp(t, map[string]string{SettingAccountSessionGuard: "1"})
	route := &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 20}
	for _, msg := range []int{2, 18, 20, 25, 0} {
		host := a.ResolveSessionBindingHost(route, msg)
		want := 0
		if host.Usable() {
			want = 741
		}
		if got := a.boundKeyForRequest(route, msg); got != want {
			t.Fatalf("msg=%d 账号层 %d 与统一判定 %d 不一致", msg, got, want)
		}
	}
	if !a.ResolveSessionBindingHost(route, 20).Usable() {
		t.Fatal("正常续聊应可沿用绑定")
	}
}

func TestBoundAccountRejectReasons(t *testing.T) {
	now := time.Now()
	activeKey := map[string]any{"id": 741, "enabled": 1}
	expiredKey := map[string]any{"id": 741, "enabled": 1,
		"expires_at": now.Add(-time.Hour).Format("2006-01-02 15:04:05")}
	futureKey := map[string]any{"id": 741, "enabled": 1,
		"expires_at": now.Add(time.Hour).Format("2006-01-02 15:04:05")}
	src := map[string]any{"id": 79, "protocol": "openai"}

	a := &App{l1: newTTLCache()}
	if got := a.boundAccountRejectReason(src, []map[string]any{activeKey}, 741); got != "" {
		t.Fatalf("正常账号不应被拒，得到 %q", got)
	}
	if got := a.boundAccountRejectReason(src, []map[string]any{futureKey}, 741); got != "" {
		t.Fatalf("未到期账号不应被拒，得到 %q", got)
	}
	if got := a.boundAccountRejectReason(src, []map[string]any{expiredKey}, 741); got != MigrateReasonAccountExpired {
		t.Fatalf("已过期账号应判 account_expired，得到 %q", got)
	}
	if got := a.boundAccountRejectReason(src, []map[string]any{activeKey}, 999); got != MigrateReasonKeyGone {
		t.Fatalf("不存在账号应判 key_gone，得到 %q", got)
	}
	// 额度耗尽：Redis 存在 qcd 键且账号非反代协议（积分判定不触发）→ quota
	pool, cleanup := testRedis(t)
	defer cleanup()
	aq := &App{l1: newTTLCache(), Redis: pool}
	if err := pool.SetEX("qcd:741", 600, "1"); err != nil {
		t.Skipf("Redis 写冷却键失败，跳过：%v", err)
	}
	if got := aq.boundAccountRejectReason(src, []map[string]any{activeKey}, 741); got != MigrateReasonQuotaExhausted {
		t.Fatalf("额度冷却中账号应判 quota，得到 %q", got)
	}
	// 熔断：账号熔断 open 时优先于额度
	openState := `{"state":"open","fail_count":5,"success_count":0,"consecutive_fail":5,"opened_at":1,"open_until":` +
		Itoa64(time.Now().Unix()+600) + `,"half_open_probes":0,"backoff":1,"manual_override":0}`
	if err := pool.SetEX(cbStateKey("account", 741), 600, openState); err != nil {
		t.Skipf("Redis 写熔断键失败，跳过：%v", err)
	}
	if got := aq.boundAccountRejectReason(src, []map[string]any{activeKey}, 741); got != MigrateReasonCircuitOpen {
		t.Fatalf("账号熔断 open 应判 circuit_open，得到 %q", got)
	}
}

func TestInferMigrateReasonExtends(t *testing.T) {
	prev := &SessionRoute{SourceID: 79, KeyID: 741, Generation: 2}
	a := &App{l1: newTTLCache()}
	if got := a.inferMigrateReason(prev, 79, 741); got != MigrateReasonNone {
		t.Fatalf("同组合不应有迁移原因，得到 %q", got)
	}
	if got := a.inferMigrateReason(prev, 80, 741); got != MigrateReasonSourceGone {
		t.Fatalf("换渠道应判 source_gone，得到 %q", got)
	}
	if got := a.inferMigrateReason(prev, 79, 742); got != MigrateReasonKeyGone {
		t.Fatalf("同渠道换账号（无冷却）应判 key_gone，得到 %q", got)
	}
	// 账号熔断 open
	pool, cleanup := testRedis(t)
	defer cleanup()
	openState := `{"state":"open","fail_count":5,"success_count":0,"consecutive_fail":5,"opened_at":1,"open_until":` +
		Itoa64(time.Now().Unix()+600) + `,"half_open_probes":0,"backoff":1,"manual_override":0}`
	if err := pool.SetEX(cbStateKey("account", 741), 600, openState); err != nil {
		t.Skipf("Redis 写熔断键失败，跳过：%v", err)
	}
	aq := &App{l1: newTTLCache(), Redis: pool}
	if got := aq.inferMigrateReason(prev, 79, 742); got != MigrateReasonCircuitOpen {
		t.Fatalf("账号熔断换号应判 circuit_open，得到 %q", got)
	}
	// 渠道熔断 + 换渠道
	if err := pool.SetEX(cbStateKey("channel", 79), 600, openState); err != nil {
		t.Skipf("Redis 写渠道熔断键失败，跳过：%v", err)
	}
	if got := aq.inferMigrateReason(prev, 80, 742); got != MigrateReasonCircuitOpen {
		t.Fatalf("渠道熔断换渠道应判 circuit_open，得到 %q", got)
	}
	// 额度冷却
	pool.Del(cbStateKey("account", 741))
	if err := pool.SetEX("qcd:741", 600, "1"); err != nil {
		t.Skipf("Redis 写冷却键失败，跳过：%v", err)
	}
	aq2 := &App{l1: newTTLCache(), Redis: pool}
	if got := aq2.inferMigrateReason(prev, 79, 743); got != MigrateReasonQuotaExhausted {
		t.Fatalf("额度冷却换号应判 quota，得到 %q", got)
	}
}

func TestDispatchEnabledTurnsSessionSwitchesOn(t *testing.T) {
	legacy := switchApp(t, nil)
	if legacy.MessagesBoundPriorityOn() || legacy.AccountSessionGuardOn() {
		t.Fatal("legacy 引擎下两个开关默认必须关闭")
	}
	enabled := switchApp(t, map[string]string{"dispatch_engine": "enabled"})
	if !enabled.MessagesBoundPriorityOn() || !enabled.AccountSessionGuardOn() {
		t.Fatal("新调度引擎启用时两个会话开关应统一视为开")
	}
	// 旧引擎 + 显式开关仍可单独打开，互不影响
	onlyMessages := switchApp(t, map[string]string{SettingMessagesBoundPriority: "1"})
	if !onlyMessages.MessagesBoundPriorityOn() || onlyMessages.AccountSessionGuardOn() {
		t.Fatal("legacy 下显式开关应互不影响")
	}
}

func TestExpiredBindingClearedOnResolve(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)
	const fp = "expired-binding"
	route := &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 10,
		ExpiresAt: time.Now().Add(-time.Minute).Unix(), SessionID: "s-exp"}
	if !a.SessionRouteCreate(1, fp, route, 120) {
		t.Fatal("创建绑定失败")
	}
	dec := a.ResolveBoundSource(1, fp, "m", 10, SelectCtx{})
	if dec.MigrateReason != MigrateReasonExpired {
		t.Fatalf("过期绑定应返回 expired，实际 %q", dec.MigrateReason)
	}
	if a.SessionRouteLoad(1, fp) != nil {
		t.Fatal("过期绑定应被清空（Redis 键删除）")
	}
}

func TestMigrateReasonLabelsCoverAllEnums(t *testing.T) {
	for _, r := range []string{
		MigrateReasonNone, MigrateReasonKeyGone, MigrateReasonKeyQuota, MigrateReasonKeyCredit,
		MigrateReasonSourceGone, MigrateReasonSourceNoModel, MigrateReasonNoKeyLeft, MigrateReasonLegacy,
		MigrateReasonQuotaExhausted, MigrateReasonCreditExhausted, MigrateReasonModelUnsupported,
		MigrateReasonCircuitOpen, MigrateReasonExpired, MigrateReasonAccountDisabled,
		MigrateReasonAccountExpired, MigrateReasonNewSession,
	} {
		if got := MigrateReasonLabel(r); got == "" || got == r && r != MigrateReasonNone {
			t.Fatalf("原因 %q 缺少中文文案，得到 %q", r, got)
		}
	}
}

func TestCommitSessionRouteWritesAuditFields(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newTestApp(pool)
	a.l1 = newTTLCache() // SettingGet 需要 l1 才读默认开关
	const fp = "commit-audit"
	if !a.CommitSessionRoute(1, fp, nil, 79, 741, 10, "pub-model") {
		t.Fatal("首次提交绑定应成功")
	}
	got := a.SessionRouteLoad(1, fp)
	if got == nil {
		t.Fatal("提交后应能读回绑定")
	}
	if got.SessionID != "fb_1_"+sanitizeSessionID(fp) || got.Source != SessionSourceFallback {
		t.Fatalf("降级会话 ID 不符：id=%q source=%q", got.SessionID, got.Source)
	}
	if got.ExpiresAt <= time.Now().Unix() {
		t.Fatalf("expires_at 应为未来时间，实际 %d", got.ExpiresAt)
	}
	if got.PublicModel != "pub-model" {
		t.Fatalf("public_model 应记录，实际 %q", got.PublicModel)
	}
	// 同组合续期：expires_at 随 TTL 前进
	before := got.ExpiresAt
	if !a.CommitSessionRoute(1, fp, got, 79, 741, 12, "pub-model") {
		t.Fatal("同组合续期应成功")
	}
	after := a.SessionRouteLoad(1, fp)
	if after.ExpiresAt < before {
		t.Fatalf("续期后 expires_at 不应倒退：%d → %d", before, after.ExpiresAt)
	}
	if after.MessageCount != 12 {
		t.Fatalf("message_count 应推进，实际 %d", after.MessageCount)
	}
	// 迁移：换账号 generation+1，旧组合记入 prev
	if !a.CommitSessionRoute(1, fp, after, 79, 742, 13, "pub-model") {
		t.Fatal("账号迁移提交应成功")
	}
	mig := a.SessionRouteLoad(1, fp)
	if mig.KeyID != 742 || mig.Generation != after.Generation+1 {
		t.Fatalf("迁移结果不符：key=%d gen=%d", mig.KeyID, mig.Generation)
	}
	if mig.PrevKeyID != 741 || mig.MigrationReason != MigrateReasonKeyGone {
		t.Fatalf("迁移审计字段不符：prev=%d reason=%q", mig.PrevKeyID, mig.MigrationReason)
	}
}

// newResolveTestApp 构造可走完 ResolveBoundSource 校验链的最小 App：
// 源与账号行预置在 L1，避免测试依赖真实 MySQL（DB 仅需非 nil）。
func newResolveTestApp(t *testing.T, pool *redisclient.Pool) *App {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	a := &App{Cfg: cfg, Redis: pool, DB: mydb.Open(mydb.Config{Host: "127.0.0.1", Port: 1, Timeout: time.Second}), l1: newTTLCache()}
	a.l1.set("sources_enabled", []map[string]any{{
		"id": 79, "status": 1, "tier": 0, "user_id": nil,
		"models": `["m-ok"]`, "protocol": "openai",
	}}, time.Minute)
	a.l1.set("sk:79", []map[string]any{{
		"id": 741, "enabled": 1, "account_key": "sk:741",
	}}, time.Minute)
	return a
}

func TestResolveBoundSourceChannelReasons(t *testing.T) {
	pool, cleanup := testRedis(t)
	defer cleanup()
	a := newResolveTestApp(t, pool)
	const fp = "resolve-reasons"
	if !a.SessionRouteCreate(1, fp, &SessionRoute{SourceID: 79, KeyID: 741, MessageCount: 5, SessionID: "s-res"}, 120) {
		t.Fatal("创建绑定失败")
	}
	// 正常路径：绑定可用，返回源与 BoundKeyID
	dec := a.ResolveBoundSource(1, fp, "m-ok", 6, SelectCtx{})
	if dec.Source == nil || dec.BoundKeyID != 741 || dec.MigrateReason != "" {
		t.Fatalf("正常绑定应直接命中：%+v", dec)
	}
	// 渠道不支持模型 → unsupported_model
	dec = a.ResolveBoundSource(1, fp, "m-other", 6, SelectCtx{})
	if dec.MigrateReason != MigrateReasonModelUnsupported {
		t.Fatalf("渠道不支持模型应判 %q，实际 %q", MigrateReasonModelUnsupported, dec.MigrateReason)
	}
	// 渠道熔断 open → circuit_open
	openState := `{"state":"open","fail_count":5,"success_count":0,"consecutive_fail":5,"opened_at":1,"open_until":` +
		Itoa64(time.Now().Unix()+600) + `,"half_open_probes":0,"backoff":1,"manual_override":0}`
	if err := pool.SetEX(cbStateKey("channel", 79), 600, openState); err != nil {
		t.Skipf("Redis 写熔断键失败，跳过：%v", err)
	}
	dec = a.ResolveBoundSource(1, fp, "m-ok", 6, SelectCtx{})
	if dec.MigrateReason != MigrateReasonCircuitOpen {
		t.Fatalf("渠道熔断应判 %q，实际 %q", MigrateReasonCircuitOpen, dec.MigrateReason)
	}
	// 消息数回退 → 不作为迁移原因（按新会话空判定）；过期 → expired
	pool.Del(cbStateKey("channel", 79))
	if dec := a.ResolveBoundSource(1, fp, "m-ok", 2, SelectCtx{}); dec.MigrateReason != "" || dec.Source != nil {
		t.Fatalf("消息数回退应返回空决策，实际 %+v", dec)
	}
}
