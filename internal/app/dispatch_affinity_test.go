// 会话固定策略测试：命中固定、不可用迁移、新会话判定、手动优先与两层判定一致（离线）。
package app

import "testing"

func affinitySources() []map[string]any {
	return []map[string]any{
		dispatchTestSource(1, map[string]any{"session_affinity": 1}),
		dispatchTestSource(2, map[string]any{"session_affinity": 1}),
	}
}

func affinityAccounts() map[int][]map[string]any {
	return map[int][]map[string]any{
		1: {dispatchTestAccount(11, nil), dispatchTestAccount(12, nil)},
		2: {dispatchTestAccount(21, nil)},
	}
}

func TestDispatchAffinityHitPinsBoundAccount(t *testing.T) {
	sources := affinitySources()
	sources[0]["session_affinity"] = 1
	ctx := dispatchTestCtx(DispatchRequest{PublicModel: "m", MsgCount: 3}, sources, affinityAccounts())
	ctx.BoundRoute = &SessionRoute{SourceID: 1, KeyID: 12, MessageCount: 2}
	dec := ctx.App.dispatchWithContext(ctx)
	if dec.Chosen == nil || dec.Chosen.ChannelID != 1 || dec.Chosen.AccountID != 12 {
		t.Fatalf("会话绑定命中应固定到绑定账号：%+v", dec.Chosen)
	}
	if len(dec.Candidates) != 1 || dec.Candidates[0].AccountID != 12 {
		t.Fatalf("命中后候选应只保留绑定账号：%+v", dec.Candidates)
	}
}

func TestDispatchAffinityMigratesWhenBoundUnavailable(t *testing.T) {
	// 绑定账号已被停用（不在候选）：不锁死，迁移到其余候选
	accounts := map[int][]map[string]any{
		1: {dispatchTestAccount(11, nil), dispatchTestAccount(12, map[string]any{"enabled": 0})},
	}
	ctx := dispatchTestCtx(DispatchRequest{PublicModel: "m", MsgCount: 3},
		[]map[string]any{dispatchTestSource(1, map[string]any{"session_affinity": 1})}, accounts)
	ctx.BoundRoute = &SessionRoute{SourceID: 1, KeyID: 12, MessageCount: 2}
	dec := ctx.App.dispatchWithContext(ctx)
	if dec.Chosen == nil || dec.Chosen.AccountID != 11 {
		t.Fatalf("绑定不可用时应迁移到其余候选：%+v", dec.Chosen)
	}
	if !hasExcluded(dec.Excluded, "account", 12, "disabled") {
		t.Fatalf("应记录绑定账号被排除原因：%+v", dec.Excluded)
	}
}

func TestDispatchAffinityNewSessionIgnoresBinding(t *testing.T) {
	// 消息数回退 = 新会话：与账号层 boundKeyForRequest/sessionLockedState 同一判定函数
	ctx := dispatchTestCtx(DispatchRequest{PublicModel: "m", MsgCount: 1},
		[]map[string]any{dispatchTestSource(1, map[string]any{"session_affinity": 1})},
		map[int][]map[string]any{1: {dispatchTestAccount(11, nil), dispatchTestAccount(12, nil)}})
	bound := &SessionRoute{SourceID: 1, KeyID: 12, MessageCount: 5}
	ctx.BoundRoute = bound
	if !ShouldTreatAsNewSession(bound, ctx.Req.MsgCount) {
		t.Fatal("前置：消息数回退应判新会话")
	}
	dec := ctx.App.dispatchWithContext(ctx)
	if dec.Chosen == nil || dec.Chosen.AccountID != 11 {
		t.Fatalf("新会话不应继承旧绑定：%+v", dec.Chosen)
	}
	if len(dec.Candidates) != 2 {
		t.Fatalf("新会话应保留全部候选：%+v", dec.Candidates)
	}
}

func TestDispatchAffinityDisabledBySourceFlag(t *testing.T) {
	// 源级 session_affinity=0（或未开启全局默认）时不固定
	ctx := dispatchTestCtx(DispatchRequest{PublicModel: "m", MsgCount: 3},
		[]map[string]any{dispatchTestSource(1, map[string]any{"session_affinity": 0})},
		map[int][]map[string]any{1: {dispatchTestAccount(11, nil), dispatchTestAccount(12, nil)}})
	ctx.BoundRoute = &SessionRoute{SourceID: 1, KeyID: 12, MessageCount: 2}
	dec := ctx.App.dispatchWithContext(ctx)
	if dec.Chosen == nil || dec.Chosen.AccountID != 11 {
		t.Fatalf("源级关闭粘性时不应固定：%+v", dec.Chosen)
	}
}

func TestDispatchAffinityManualOverridesBinding(t *testing.T) {
	ctx := dispatchTestCtx(DispatchRequest{
		PublicModel: "m", MsgCount: 3, Manual: &ManualTarget{ChannelID: 1, AccountID: 11},
	}, affinitySources(), affinityAccounts())
	ctx.BoundRoute = &SessionRoute{SourceID: 1, KeyID: 12, MessageCount: 2}
	dec := ctx.App.dispatchWithContext(ctx)
	if dec.Chosen == nil || dec.Chosen.AccountID != 11 {
		t.Fatalf("手动指定应优先于历史会话绑定：%+v", dec.Chosen)
	}
}

func TestDispatchAffinityAccountAndSourceLayerAgree(t *testing.T) {
	// 选源层（session 策略）与账号层（boundKeyForRequest / sessionLockedState）共用
	// ShouldTreatAsNewSession：同一绑定与消息数，两边结论必须一致。
	cases := []struct {
		boundMsg int
		curMsg   int
	}{
		{2, 3}, {5, 1}, {0, 4}, {3, 0}, {4, 4},
	}
	for _, c := range cases {
		bound := &SessionRoute{SourceID: 1, KeyID: 12, MessageCount: c.boundMsg}
		wantNew := ShouldTreatAsNewSession(bound, c.curMsg)
		ctx := dispatchTestCtx(DispatchRequest{PublicModel: "m", MsgCount: c.curMsg},
			[]map[string]any{dispatchTestSource(1, map[string]any{"session_affinity": 1})},
			map[int][]map[string]any{1: {dispatchTestAccount(11, nil), dispatchTestAccount(12, nil)}})
		ctx.BoundRoute = bound
		dec := ctx.App.dispatchWithContext(ctx)
		pinned := len(dec.Candidates) == 1 && dec.Candidates[0].AccountID == 12
		if wantNew && pinned {
			t.Fatalf("boundMsg=%d curMsg=%d 新会话却仍固定绑定", c.boundMsg, c.curMsg)
		}
		if !wantNew && !pinned {
			t.Fatalf("boundMsg=%d curMsg=%d 非新会话却未固定绑定", c.boundMsg, c.curMsg)
		}
	}
}
