// 阶段 3 后台管理接口离线测试：路由登记/只读标记/鉴权、纯校验函数、密钥脱敏与源输入解析。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

func TestAdminP3RoutesRegistered(t *testing.T) {
	want := map[string]bool{ // route -> 期望 ro
		"providers_list":                  true,
		"provider_save":                   false,
		"provider_delete":                 false,
		"model_definitions_list":          true,
		"model_definitions_save":          false,
		"model_versions_list":             true,
		"model_versions_save":             false,
		"upstream_models_list":            true,
		"upstream_models_save":            false,
		"model_capability_snapshots_list": true,
		"model_price_versions_list":       true,
		"model_price_versions_save":       false,
		"model_bindings_list":             true,
		"model_bindings_save":             false,
		"model_bindings_delete":           false,
		"accounts_bindings_list":          true,
		"abilities_rebuild":               false,
	}
	for route, ro := range want {
		e, ok := adminHandlers[route]
		if !ok {
			t.Fatalf("管理端路由 %s 未登记", route)
		}
		if e.h == nil {
			t.Fatalf("管理端路由 %s 没有处理器", route)
		}
		if e.pub {
			t.Fatalf("管理端业务路由 %s 不应登记为 pub", route)
		}
		if e.ro != ro {
			t.Fatalf("管理端路由 %s ro=%v，期望 %v", route, e.ro, ro)
		}
	}
}

func TestUserModelCenterRouteReadOnly(t *testing.T) {
	e, ok := userHandlers["user_model_bindings_list"]
	if !ok {
		t.Fatal("用户端路由 user_model_bindings_list 未登记")
	}
	if e.h == nil || !e.ro || e.pub {
		t.Fatalf("user_model_bindings_list 必须是已登录只读路由：%+v", e)
	}
	// 用户端不得出现绑定写路由，也不得暴露管理端新路由。
	for route := range userHandlers {
		lower := strings.ToLower(route)
		if route != "user_model_bindings_list" && (strings.Contains(lower, "binding") ||
			strings.HasPrefix(lower, "provider_") || strings.HasPrefix(lower, "model_definitions") ||
			strings.HasPrefix(lower, "model_versions") || strings.HasPrefix(lower, "model_price_versions") ||
			lower == "abilities_rebuild") {
			t.Fatalf("用户端不应登记写/管理类路由：%s", route)
		}
	}
}

func TestAdminRoutesRequireLogin(t *testing.T) {
	s := &Server{App: &app.App{}, sess: newSessionStore()}
	for _, tc := range []struct{ method, route string }{
		{http.MethodGet, "providers_list"},
		{http.MethodPost, "provider_save"},
		{http.MethodPost, "provider_delete"},
		{http.MethodPost, "model_bindings_save"},
		{http.MethodPost, "abilities_rebuild"},
		{http.MethodGet, "accounts_bindings_list"},
	} {
		req := httptest.NewRequest(tc.method, "/api/admin?route="+tc.route, nil)
		// 普通用户会话 Cookie 不能访问管理端路由
		_, uid := s.sess.create(9, "user", "user")
		req.AddCookie(&http.Cookie{Name: userCookieName, Value: uid})
		rec := httptest.NewRecorder()
		s.handleAdminAPI(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("管理端路由 %s 未登录应 401，实际 %d: %s", tc.route, rec.Code, rec.Body.String())
		}
	}
}

func TestUserModelBindingsRouteRequiresLogin(t *testing.T) {
	s := &Server{App: &app.App{}, sess: newSessionStore()}
	req := httptest.NewRequest(http.MethodGet, "/api/user?route=user_model_bindings_list", nil)
	rec := httptest.NewRecorder()
	s.handleUserAPI(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("用户端模型绑定路由未登录应 401，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestValidateProviderInput(t *testing.T) {
	st := func(v int) *int { return &v }
	if _, msg := app.ValidateProviderInput(app.ProviderInput{Code: "", Name: "x"}); msg == "" {
		t.Fatal("空 code 必须拒绝")
	}
	if _, msg := app.ValidateProviderInput(app.ProviderInput{Code: "Bad Code!", Name: "x"}); msg == "" {
		t.Fatal("非法 code 必须拒绝")
	}
	if _, msg := app.ValidateProviderInput(app.ProviderInput{Code: "deepseek", Name: "  "}); msg == "" {
		t.Fatal("空 name 必须拒绝")
	}
	if _, msg := app.ValidateProviderInput(app.ProviderInput{Code: "deepseek", Name: "x", Kind: "bad"}); msg == "" {
		t.Fatal("非法 kind 必须拒绝")
	}
	if _, msg := app.ValidateProviderInput(app.ProviderInput{Code: "deepseek", Name: "x", Status: st(2)}); msg == "" {
		t.Fatal("非法 status 必须拒绝")
	}
	got, msg := app.ValidateProviderInput(app.ProviderInput{Code: "  DeepSeek ", Name: " 深度求索 ", Kind: " Official "})
	if msg != "" {
		t.Fatalf("合法输入被拒: %s", msg)
	}
	if got.Code != "deepseek" || got.Name != "深度求索" || got.Kind != "official" {
		t.Fatalf("归一结果不对: %+v", got)
	}
}

func TestProviderDeleteGate(t *testing.T) {
	if msg := app.ProviderChannelBlockMessage(0); msg != "" {
		t.Fatalf("无渠道不应拦截删除: %s", msg)
	}
	msg := app.ProviderChannelBlockMessage(3)
	if !strings.Contains(msg, "不能删除") || !strings.Contains(msg, "停用") {
		t.Fatalf("有渠道应拒绝并提示停用: %s", msg)
	}
	if got := (&app.App{}).DeleteProvider(1); got != "数据库不可用" {
		t.Fatalf("空 App 应回数据库不可用: %s", got)
	}
}

func TestValidateModelCenterInputs(t *testing.T) {
	// 能力定义
	if _, msg := app.ValidateModelDefinitionInput(app.ModelDefinitionInput{ModelKey: "m", Scope: "bad"}); msg == "" {
		t.Fatal("非法 scope 必须拒绝")
	}
	if _, msg := app.ValidateModelDefinitionInput(app.ModelDefinitionInput{ModelKey: "m", Capabilities: "{bad"}); msg == "" {
		t.Fatal("非法能力 JSON 必须拒绝")
	}
	if _, msg := app.ValidateModelDefinitionInput(app.ModelDefinitionInput{ModelKey: "m", Source: "other"}); msg == "" {
		t.Fatal("非法来源必须拒绝")
	}
	def, msg := app.ValidateModelDefinitionInput(app.ModelDefinitionInput{ModelKey: "gpt-4o", Capabilities: `{"tools":true}`})
	if msg != "" || def.Scope != "public" || def.Source != "manual" {
		t.Fatalf("能力定义默认值不对: %+v %s", def, msg)
	}

	// 模型版本
	if _, msg := app.ValidateModelVersionInput(app.ModelVersionInput{ModelKey: "m", Version: ""}); msg == "" {
		t.Fatal("空版本必须拒绝")
	}
	from, to := "2026-02-01 00:00:00", "2026-01-01 00:00:00"
	if _, msg := app.ValidateModelVersionInput(app.ModelVersionInput{ModelKey: "m", Version: "v1", EffectiveFrom: &from, EffectiveTo: &to}); msg == "" {
		t.Fatal("结束早于开始必须拒绝")
	}
	ver, msg := app.ValidateModelVersionInput(app.ModelVersionInput{ModelKey: "m", Version: " v1 "})
	if msg != "" || ver.Scope != "upstream" || ver.Version != "v1" {
		t.Fatalf("版本默认值不对: %+v %s", ver, msg)
	}

	// 上游模型
	if _, msg := app.ValidateUpstreamModelInput(app.UpstreamModelInput{ProviderID: 0, UpstreamName: "x"}); msg == "" {
		t.Fatal("供应商 ID 必须 >0")
	}
	if _, msg := app.ValidateUpstreamModelInput(app.UpstreamModelInput{ProviderID: 1, UpstreamName: ""}); msg == "" {
		t.Fatal("上游模型名必填")
	}

	// 价格版本
	if _, msg := app.ValidateModelPriceVersionInput(app.ModelPriceVersionInput{ModelKey: "m", PriceRuleID: 0, EffectiveFrom: "2026-01-01 00:00:00"}); msg == "" {
		t.Fatal("price_rule_id 必须 >0")
	}
	if _, msg := app.ValidateModelPriceVersionInput(app.ModelPriceVersionInput{ModelKey: "m", PriceRuleID: 1, EffectiveFrom: ""}); msg == "" {
		t.Fatal("effective_from 必填")
	}
	if _, msg := app.ValidateModelPriceVersionInput(app.ModelPriceVersionInput{ModelKey: "m", PriceRuleID: 1, Scope: "x", EffectiveFrom: "2026-01-01 00:00:00"}); msg == "" {
		t.Fatal("非法 scope 必须拒绝")
	}
	pv, msg := app.ValidateModelPriceVersionInput(app.ModelPriceVersionInput{ModelKey: "m", PriceRuleID: 1, EffectiveFrom: "2026-01-01 00:00:00"})
	if msg != "" || pv.Scope != "public" || pv.EffectiveFrom != "2026-01-01 00:00:00" {
		t.Fatalf("价格版本合法输入被拒: %+v %s", pv, msg)
	}
}

func TestNormalizeAdminSourceInput(t *testing.T) {
	ip := func(v int) *int { return &v }
	okIn, msg := normalizeAdminSourceInput(app.SaveSourceInput{
		ID: 1, ProviderID: 2, ProviderIDSet: true, Weight: 0, WeightSet: true,
		ModelMapCapability: `{"gpt-4":"gpt-4o"}`, ModelMapCapabilitySet: true,
		Keys: []app.SourceKeyInput{{Weight: 0, WeightSet: true, MaxConcurrency: ip(5), RPMLimit: ip(0), TPMLimit: ip(0)}},
	})
	if msg != "" {
		t.Fatalf("合法输入被拒: %s", msg)
	}
	if okIn.Keys[0].MaxConcurrency == nil || *okIn.Keys[0].MaxConcurrency != 5 {
		t.Fatal("max_concurrency 应保留")
	}
	if okIn.Keys[0].RPMLimit != nil || okIn.Keys[0].TPMLimit != nil {
		t.Fatal("rpm/tpm=0 应归一为 nil（不限）")
	}
	if _, msg := normalizeAdminSourceInput(app.SaveSourceInput{ModelMapCapability: "{bad", ModelMapCapabilitySet: true}); msg == "" {
		t.Fatal("非法 model_map_capability 必须拒绝")
	}
	if _, msg := normalizeAdminSourceInput(app.SaveSourceInput{Weight: -1, WeightSet: true}); msg == "" {
		t.Fatal("负权重必须拒绝")
	}
	if _, msg := normalizeAdminSourceInput(app.SaveSourceInput{Keys: []app.SourceKeyInput{{MaxConcurrency: ip(0)}}}); msg == "" {
		t.Fatal("max_concurrency=0 必须拒绝")
	}
	if _, msg := normalizeAdminSourceInput(app.SaveSourceInput{Keys: []app.SourceKeyInput{{ExpiresAt: strPtr("2000-01-01 00:00:00")}}}); msg == "" {
		t.Fatal("过去时间有效期必须拒绝")
	}
}

func strPtr(s string) *string { return &s }

func TestParseSourceInputAdminNewFields(t *testing.T) {
	body := map[string]any{
		"provider_id":          float64(3),
		"weight":               float64(0),
		"connect_timeout_ms":   float64(5000),
		"max_conns":            float64(12),
		"status_reason":        "维护中",
		"disabled_at":          "2026-12-01 00:00:00",
		"model_map_capability": map[string]any{"gpt-4": "gpt-4o"},
		"keys": []any{map[string]any{
			"id": float64(1), "note": "主账号", "key_value": "sk-abc", "enabled": float64(1),
			"weight": float64(0), "max_concurrency": float64(3),
			"rpm_limit": "", "tpm_limit": float64(100),
			"expires_at": "2027-01-01 00:00:00",
		}},
	}
	in := parseSourceInput(body, 0, sourceInputOpts{Admin: true})
	if !in.ProviderIDSet || in.ProviderID != 3 {
		t.Fatalf("provider_id 解析不对: %+v", in)
	}
	if !in.WeightSet || in.Weight != 0 {
		t.Fatalf("weight=0 必须带 WeightSet: %+v", in)
	}
	if !in.ConnectTimeoutMsSet || in.ConnectTimeoutMs != 5000 || !in.MaxConnsSet || in.MaxConns != 12 {
		t.Fatalf("超时/并发解析不对: %+v", in)
	}
	if !in.StatusReasonSet || in.StatusReason != "维护中" || !in.DisabledAtSet || in.DisabledAt != "2026-12-01 00:00:00" {
		t.Fatalf("状态字段解析不对: %+v", in)
	}
	if !in.ModelMapCapabilitySet || in.ModelMapCapability != `{"gpt-4":"gpt-4o"}` {
		t.Fatalf("model_map_capability 解析不对: %q", in.ModelMapCapability)
	}
	if len(in.Keys) != 1 {
		t.Fatalf("keys 数量不对: %d", len(in.Keys))
	}
	k := in.Keys[0]
	if !k.WeightSet || k.Weight != 0 {
		t.Fatalf("key weight=0 必须带 WeightSet: %+v", k)
	}
	if k.MaxConcurrency == nil || *k.MaxConcurrency != 3 {
		t.Fatalf("key max_concurrency 解析不对: %+v", k)
	}
	if k.RPMLimit != nil {
		t.Fatalf("空串 rpm_limit 应为 nil（不限）: %+v", k.RPMLimit)
	}
	if k.TPMLimit == nil || *k.TPMLimit != 100 {
		t.Fatalf("key tpm_limit 解析不对: %+v", k)
	}
	if k.ExpiresAt == nil || *k.ExpiresAt != "2027-01-01 00:00:00" {
		t.Fatalf("key expires_at 解析不对: %+v", k)
	}

	// 缺失字段：XxxSet 必须保持 false，不覆盖库中原值
	empty := parseSourceInput(map[string]any{}, 0, sourceInputOpts{Admin: true})
	if empty.ProviderIDSet || empty.WeightSet || empty.ConnectTimeoutMsSet || empty.MaxConnsSet ||
		empty.StatusReasonSet || empty.DisabledAtSet || empty.ModelMapCapabilitySet {
		t.Fatalf("缺省字段不应置 Set: %+v", empty)
	}

	// 用户端：保留 PreserveFeatureFlags，不写管理端专属新字段
	userIn := parseSourceInput(body, 7, sourceInputOpts{Admin: false})
	if !userIn.PreserveFeatureFlags {
		t.Fatal("用户端必须保留 PreserveFeatureFlags")
	}
	if userIn.ProviderIDSet || userIn.WeightSet || userIn.ConnectTimeoutMsSet || userIn.ModelMapCapabilitySet {
		t.Fatalf("用户端不应解析管理端新字段: %+v", userIn)
	}
	if len(userIn.Keys) != 1 || userIn.Keys[0].WeightSet || userIn.Keys[0].MaxConcurrency != nil || userIn.Keys[0].ExpiresAt != nil {
		t.Fatalf("用户端不应解析账号限额: %+v", userIn.Keys)
	}
}

func TestProjectAccountBindingNoPlaintext(t *testing.T) {
	bindings := []app.ModelBinding{
		{UpstreamModel: "gpt-4o", PublicModel: "gpt-4o", Status: 1},
		{UpstreamModel: "gpt-4o", PublicModel: "gpt-4", Status: 1},
	}
	grants := app.BuildAccountGrants(12, "渠道A", bindings, nil)
	key := map[string]any{
		"id": 5, "note": "主账号", "enabled": 1,
		"key_value":   "sk-plain-secret-1234567890",
		"account_key": "acct-abc", "weight": 200,
		"max_concurrency": 5, "rpm_limit": int64(60), "tpm_limit": nil,
		"expires_at": "2027-01-01 00:00:00", "status_reason": "手工停用",
	}
	view := app.ProjectAccountBinding(12, "渠道A", key, grants)
	b, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	if strings.Contains(out, "sk-plain-secret") || strings.Contains(out, `"key_value"`) {
		t.Fatalf("账号授权视图绝不能含明文 key 或 key_value：%s", out)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["account_key"] != "acct-abc" || m["weight"].(float64) != 200 {
		t.Fatalf("账号标识/权重不对: %s", out)
	}
	if m["tpm_limit"] != nil {
		t.Fatalf("NULL 限额必须保持 null，不能变 0: %s", out)
	}
	if m["rpm_limit"].(float64) != 60 {
		t.Fatalf("rpm_limit 不对: %s", out)
	}
	if !strings.Contains(out, `"public_models":["gpt-4o","gpt-4"]`) {
		t.Fatalf("授权展开不对: %s", out)
	}

	// 无绑定时回退渠道模型列表（跳过通配 *）
	fb := app.BuildAccountGrants(9, "渠道B", nil, []string{"m1", "*", "m2"})
	if len(fb) != 2 || fb[0].UpstreamModel != "m1" || fb[1].UpstreamModel != "m2" {
		t.Fatalf("回退渠道模型不对: %+v", fb)
	}
}

func TestContribKeyMaskAndMaskedResolution(t *testing.T) {
	plain := "sk-plain-secret-1234567890"
	mask := app.ContribKeyMask(plain)
	if mask == plain || !isMaskedKeyValue(mask) {
		t.Fatalf("掩码必须脱敏且可识别: %q", mask)
	}
	if isMaskedKeyValue(plain) {
		t.Fatal("普通明文不应被识别为掩码")
	}
	// 新增源（无 source_id）提交掩码必须拒绝，防止把掩码当密钥写入
	s := &Server{App: &app.App{}}
	keys, msg := s.resolveMaskedSourceKeys(0, []app.SourceKeyInput{{Value: mask}})
	if msg == "" {
		t.Fatalf("新增源提交掩码必须拒绝: %+v", keys)
	}
}
