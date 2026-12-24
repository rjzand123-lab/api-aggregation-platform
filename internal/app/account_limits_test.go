// 账号层限额字段 §4.5 语义测试（纯函数 + 行读取）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"testing"
	"time"
)

// TestAccountLimitsFromRowNullStaysNil NULL 必须保持 nil，不能伪装成 0。
func TestAccountLimitsFromRowNullStaysNil(t *testing.T) {
	row := map[string]any{
		"weight":          int64(0),
		"max_concurrency": nil,
		"rpm_limit":       nil,
		"tpm_limit":       nil,
		"expires_at":      nil,
		"status_reason":   nil,
		"last_error_at":   nil,
		"last_error_code": nil,
	}
	got := AccountLimitsFromRow(row)
	if got.Weight != 0 {
		t.Fatalf("显式 weight=0 应保留 0（不参与加权），得到 %d", got.Weight)
	}
	if got.MaxConcurrency != nil || got.RPMLimit != nil || got.TPMLimit != nil || got.ExpiresAt != nil {
		t.Fatalf("NULL 限额应保持 nil，得到 %+v", got)
	}
	if got.StatusReason != "" || got.LastErrorAt != "" || got.LastErrorCode != "" {
		t.Fatalf("NULL 文本列应为空串，得到 %+v", got)
	}
}

// TestAccountLimitsFromRowDefaults 列缺失时 weight 取列默认 100；其余 nil。
func TestAccountLimitsFromRowDefaults(t *testing.T) {
	got := AccountLimitsFromRow(map[string]any{})
	if got.Weight != 100 {
		t.Fatalf("weight 缺列应按默认 100，得到 %d", got.Weight)
	}
	if got.MaxConcurrency != nil || got.RPMLimit != nil || got.TPMLimit != nil || got.ExpiresAt != nil {
		t.Fatalf("缺列限额应为 nil，得到 %+v", got)
	}
}

// TestAccountLimitsFromRowValues 正数与 datetime 文本读取。
func TestAccountLimitsFromRowValues(t *testing.T) {
	row := map[string]any{
		"weight":          int64(30),
		"max_concurrency": int64(5),
		"rpm_limit":       int64(60),
		"tpm_limit":       int64(10000),
		"expires_at":      "2030-01-02 03:04:05",
		"status_reason":   "限流",
		"last_error_at":   "2026-01-01 00:00:00",
		"last_error_code": "429",
	}
	got := AccountLimitsFromRow(row)
	if got.Weight != 30 || got.MaxConcurrency == nil || *got.MaxConcurrency != 5 ||
		got.RPMLimit == nil || *got.RPMLimit != 60 ||
		got.TPMLimit == nil || *got.TPMLimit != 10000 ||
		got.ExpiresAt == nil || *got.ExpiresAt != "2030-01-02 03:04:05" {
		t.Fatalf("读取结果不符：%+v", got)
	}
	if got.StatusReason != "限流" || got.LastErrorCode != "429" || got.LastErrorAt != "2026-01-01 00:00:00" {
		t.Fatalf("状态字段不符：%+v", got)
	}
}

// TestNormalizeAccountLimitsMaxConcurrency max_concurrency：nil=不限，0 拒绝并提示停用，负数拒绝，正数合法。
func TestNormalizeAccountLimitsMaxConcurrency(t *testing.T) {
	// nil 保持 nil
	out, msg := NormalizeAccountLimits(AccountLimits{Weight: 100})
	if msg != "" || out.MaxConcurrency != nil {
		t.Fatalf("nil 应保持 nil 且通过：%+v msg=%q", out, msg)
	}
	// 0 拒绝，提示用 disabled/停用
	zero := 0
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, MaxConcurrency: &zero}); msg == "" ||
		(!strings.Contains(msg, "disabled") && !strings.Contains(msg, "停用")) {
		t.Fatalf("max_concurrency=0 应拒绝并提示停用，得到 %q", msg)
	}
	// 负数拒绝
	neg := -1
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, MaxConcurrency: &neg}); msg == "" {
		t.Fatal("max_concurrency 负数应拒绝")
	}
	// 正数保留
	pos := 3
	out, msg = NormalizeAccountLimits(AccountLimits{Weight: 100, MaxConcurrency: &pos})
	if msg != "" || out.MaxConcurrency == nil || *out.MaxConcurrency != 3 {
		t.Fatalf("正数应保留：%+v msg=%q", out, msg)
	}
}

// TestNormalizeAccountLimitsRateLimits rpm/tpm：0→NULL，负数拒绝，正数保留。
func TestNormalizeAccountLimitsRateLimits(t *testing.T) {
	zero := 0
	out, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, RPMLimit: &zero, TPMLimit: &zero})
	if msg != "" {
		t.Fatalf("0 应归一 NULL 而非报错：%q", msg)
	}
	if out.RPMLimit != nil || out.TPMLimit != nil {
		t.Fatalf("0 应归一为 nil，得到 %+v", out)
	}
	neg := -5
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, RPMLimit: &neg}); msg == "" {
		t.Fatal("rpm 负数应拒绝")
	}
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, TPMLimit: &neg}); msg == "" {
		t.Fatal("tpm 负数应拒绝")
	}
	pos := 120
	out, msg = NormalizeAccountLimits(AccountLimits{Weight: 100, RPMLimit: &pos, TPMLimit: &pos})
	if msg != "" || *out.RPMLimit != 120 || *out.TPMLimit != 120 {
		t.Fatalf("正数应保留：%+v msg=%q", out, msg)
	}
}

// TestNormalizeAccountLimitsWeight weight 0 合法、负数拒绝、默认 100 保留。
func TestNormalizeAccountLimitsWeight(t *testing.T) {
	out, msg := NormalizeAccountLimits(AccountLimits{Weight: 0})
	if msg != "" || out.Weight != 0 {
		t.Fatalf("weight=0 应合法（不参与加权）：%+v msg=%q", out, msg)
	}
	out, msg = NormalizeAccountLimits(AccountLimits{Weight: 100})
	if msg != "" || out.Weight != 100 {
		t.Fatalf("weight=100 应保留：%+v msg=%q", out, msg)
	}
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: -1}); msg == "" {
		t.Fatal("weight 负数应拒绝")
	}
}

// TestNormalizeAccountLimitsExpiresAt expires_at 各分支。
func TestNormalizeAccountLimitsExpiresAt(t *testing.T) {
	// nil 永不过期
	out, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: nil})
	if msg != "" || out.ExpiresAt != nil {
		t.Fatalf("nil 应永不过期：%+v msg=%q", out, msg)
	}
	// 空串→nil
	empty := ""
	out, msg = NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: &empty})
	if msg != "" || out.ExpiresAt != nil {
		t.Fatalf("空串应转 NULL：%+v msg=%q", out, msg)
	}
	// "0" 拒绝
	zero := "0"
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: &zero}); msg == "" {
		t.Fatal("expires_at=0 应拒绝")
	}
	// 全零日期拒绝
	zeroDate := "0000-00-00 00:00:00"
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: &zeroDate}); msg == "" {
		t.Fatal("全零日期应拒绝")
	}
	// 过去时间拒绝
	past := time.Now().Add(-48 * time.Hour).Format("2006-01-02 15:04:05")
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: &past}); msg == "" {
		t.Fatal("过去时间应拒绝")
	}
	// 非法格式拒绝
	bad := "not-a-date"
	if _, msg := NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: &bad}); msg == "" {
		t.Fatal("非法格式应拒绝")
	}
	// 未来通过并规范化
	future := time.Now().Add(72 * time.Hour).Format("2006-01-02 15:04:05")
	out, msg = NormalizeAccountLimits(AccountLimits{Weight: 100, ExpiresAt: &future})
	if msg != "" || out.ExpiresAt == nil || *out.ExpiresAt != future {
		t.Fatalf("未来时间应通过并保留：%+v msg=%q", out, msg)
	}
}

// TestValidateSourceKeyLimits 保存前拦截：空明文行跳过，非法限额整体拒绝（不触库）。
func TestValidateSourceKeyLimits(t *testing.T) {
	base := SaveSourceInput{
		Name: "测试源", BaseURL: "https://example.com", Protocol: "openai",
	}
	if msg := validateSourceKeyLimits([]SourceKeyInput{{Value: ""}}); msg != "" {
		t.Fatalf("空明文行应跳过限额校验，得到 %q", msg)
	}
	in := base
	zero := 0
	in.Keys = []SourceKeyInput{{Value: "sk-x", MaxConcurrency: &zero}}
	if res := (&App{}).SaveUserSource(in); res.Err == "" {
		t.Fatal("max_concurrency=0 应在保存前被拒绝")
	}
	neg := -1
	in.Keys = []SourceKeyInput{{Value: "sk-x", RPMLimit: &neg}}
	if res := (&App{}).SaveUserSource(in); res.Err == "" {
		t.Fatal("rpm_limit 负数应在保存前被拒绝")
	}
	badTime := "not-a-date"
	in.Keys = []SourceKeyInput{{Value: "sk-x", ExpiresAt: &badTime}}
	if res := (&App{}).SaveUserSource(in); res.Err == "" {
		t.Fatal("非法 expires_at 应在保存前被拒绝")
	}
}

// TestValidateSourceExtInput 渠道扩展列校验：空串转 NULL、非法格式拒绝。
func TestValidateSourceExtInput(t *testing.T) {
	out := saveSourceNormalized{}
	if msg := validateSourceExtInput(SaveSourceInput{WeightSet: true, Weight: -1}, &out); msg == "" {
		t.Fatal("weight 负数应拒绝")
	}
	if msg := validateSourceExtInput(SaveSourceInput{MaxConnsSet: true, MaxConns: -1}, &out); msg == "" {
		t.Fatal("max_conns 负数应拒绝")
	}
	if msg := validateSourceExtInput(SaveSourceInput{StatusReasonSet: true, StatusReason: strings.Repeat("a", 121)}, &out); msg == "" {
		t.Fatal("status_reason 超 120 应拒绝")
	}
	// 空串→NULL
	out = saveSourceNormalized{}
	if msg := validateSourceExtInput(SaveSourceInput{DisabledAtSet: true, DisabledAt: ""}, &out); msg != "" || out.disabledAt != nil {
		t.Fatalf("空禁用时间应转 NULL：%+v msg=%q", out, msg)
	}
	if msg := validateSourceExtInput(SaveSourceInput{ModelMapCapabilitySet: true, ModelMapCapability: "  "}, &out); msg != "" || out.modelMapCap != nil {
		t.Fatalf("空能力 JSON 应转 NULL：%+v msg=%q", out, msg)
	}
	// 合法时间与 JSON 通过
	out = saveSourceNormalized{}
	if msg := validateSourceExtInput(SaveSourceInput{DisabledAtSet: true, DisabledAt: "2026-01-02 03:04:05",
		ModelMapCapabilitySet: true, ModelMapCapability: `{"a":"b"}`}, &out); msg != "" {
		t.Fatalf("合法扩展列应通过：%q", msg)
	}
	if out.disabledAt == nil || *out.disabledAt != "2026-01-02 03:04:05" || out.modelMapCap == nil {
		t.Fatalf("归一结果不符：%+v", out)
	}
	if msg := validateSourceExtInput(SaveSourceInput{ModelMapCapabilitySet: true, ModelMapCapability: "not-json"}, &out); msg == "" {
		t.Fatal("非 JSON 能力列应拒绝")
	}
	// PreserveFeatureFlags 整体跳过
	out = saveSourceNormalized{}
	if msg := validateSourceExtInput(SaveSourceInput{PreserveFeatureFlags: true, WeightSet: true, Weight: -1}, &out); msg != "" {
		t.Fatalf("用户端（PreserveFeatureFlags）不应校验扩展列：%q", msg)
	}
}

// TestSourceAccountLimitsMethod App 方法读取密钥行限额。
func TestSourceAccountLimitsMethod(t *testing.T) {
	a := &App{}
	row := map[string]any{
		"weight":          int64(50),
		"max_concurrency": int64(2),
		"expires_at":      "2030-01-01 00:00:00",
	}
	got := a.SourceAccountLimits(row)
	if got.Weight != 50 || got.MaxConcurrency == nil || *got.MaxConcurrency != 2 ||
		got.ExpiresAt == nil || *got.ExpiresAt != "2030-01-01 00:00:00" {
		t.Fatalf("SourceAccountLimits 结果不符：%+v", got)
	}
}
