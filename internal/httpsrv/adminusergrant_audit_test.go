package httpsrv

import (
	"strings"
	"testing"

	"aiapigo/internal/app/usergrant"
)

// TestGrantAuditSummaryCarriesKeyValues 审计摘要必须带上四个关键值
//
// 这条字符串是事后唯一能回答「改前是多少」的东西（balance_audit_logs 没有
// 任意字段，只能写 remark）。漏一项 = 那条审计缺一项信息，且无法补。
func TestGrantAuditSummaryCarriesKeyValues(t *testing.T) {
	g := &usergrant.Grant{
		ID: 9, UserID: 1, TierMask: 15, TokenLimit: 10_000_000, TokenUsed: 250,
		ExpireAt: "2026-12-20 23:59:59", Kind: usergrant.GrantKindGift,
		DeductMode: usergrant.DeductHalf,
	}
	got := grantAuditSummary(g)
	for _, want := range []string{
		"10000000",   // 额度
		"250",        // 已用
		"0b1111",     // 档位（bit0-3）
		"2026-12-20", // 有效期
		usergrant.DeductModeName(usergrant.DeductHalf),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("摘要缺少 %q：%s", want, got)
		}
	}
}

// TestGrantAuditSummaryUnlimited 0 值必须读成「不限量 / 永不过期」
//
// 管理员最需要留痕的恰恰是这种包：token_limit=0（不限量）+ expire_at 空
// （永不过期），等于永久免费全档位。摘要若写成「额度 0」就完全看不出来了。
func TestGrantAuditSummaryUnlimited(t *testing.T) {
	got := grantAuditSummary(&usergrant.Grant{UserID: 1, TierMask: 15})
	if !strings.Contains(got, "不限量") {
		t.Errorf("0 额度应读成不限量：%s", got)
	}
	if !strings.Contains(got, "永不过期") {
		t.Errorf("空到期时间应读成永不过期：%s", got)
	}
	if grantAuditSummary(nil) != "-" {
		t.Error("nil 批次应显示 -（收回/新增时另一侧本来就是空的）")
	}
}

// TestGrantMaskText 档位掩码的可读写法
func TestGrantMaskText(t *testing.T) {
	cases := map[int]string{0: "0", 1: "0b1", 3: "0b11", 15: "0b1111", 5: "0b101"}
	for mask, want := range cases {
		if got := grantMaskText(mask); got != want {
			t.Errorf("grantMaskText(%d)=%q want %q", mask, got, want)
		}
	}
}
