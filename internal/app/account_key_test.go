// 账号稳定标识（account_key）派生、读取与回填测试。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"testing"
	"time"
)

// TestDeriveAccountKeyMatchesRelay 派生结果必须与 RelayAccountKey 完全一致，空明文返回空串。
func TestDeriveAccountKeyMatchesRelay(t *testing.T) {
	protos := []string{"openai", "anthropic", "alipay", "trae", "workbuddy", "qoder", "doubao"}
	plains := []string{"sk-abc123", "sk-def456", "token-with-中文"}
	for _, p := range protos {
		for _, plain := range plains {
			got := DeriveAccountKey(p, plain)
			want := RelayAccountKey(p, plain)
			if got != want {
				t.Fatalf("DeriveAccountKey(%q, %q)=%q 与 RelayAccountKey=%q 不一致", p, plain, got, want)
			}
		}
		if got := DeriveAccountKey(p, ""); got != "" {
			t.Fatalf("空明文应返回空串，得到 %q", got)
		}
		if got := DeriveAccountKey(p, "   "); got != "" {
			t.Fatalf("纯空白明文应返回空串，得到 %q", got)
		}
	}
}

// TestAccountKeyForRowPrefersColumn 优先读 account_key 列；列空时解密 key_value 回退派生。
func TestAccountKeyForRowPrefersColumn(t *testing.T) {
	a := &App{}
	row := map[string]any{
		"account_key": "stored-key",
		"key_value":   "sk-plain",
	}
	if got := a.AccountKeyForRow("openai", row); got != "stored-key" {
		t.Fatalf("应优先返回列值 stored-key，得到 %q", got)
	}
	// 列值为空串/空白/缺失 → 用非 v2 明文回退派生（KeyDecrypt 对明文原样返回）
	for _, row := range []map[string]any{
		{"account_key": "", "key_value": "sk-plain"},
		{"account_key": "   ", "key_value": "sk-plain"},
		{"key_value": "sk-plain"},
	} {
		want := DeriveAccountKey("openai", "sk-plain")
		if got := a.AccountKeyForRow("openai", row); got != want {
			t.Fatalf("回退派生应为 %q，得到 %q（row=%v）", want, got, row)
		}
	}
	if got := a.AccountKeyForRow("openai", nil); got != "" {
		t.Fatalf("nil 行应返回空串，得到 %q", got)
	}
	if got := a.AccountKeyForRow("openai", map[string]any{"account_key": "", "key_value": ""}); got != "" {
		t.Fatalf("空明文应返回空串，得到 %q", got)
	}
}

// TestBackfillAccountKeys 回填幂等：新建密钥落 account_key 后与 RelayAccountKey 一致；
// 本机库缺列或连不上时跳过（不执行 DDL）。
func TestBackfillAccountKeys(t *testing.T) {
	a := newProductTestApp(t)
	if a.DB == nil {
		t.Skip("无 DB")
	}
	if !a.columnExists("source_keys", "account_key") {
		t.Skip("source_keys.account_key 列尚未迁移，跳过（不执行 DDL）")
	}
	suffix := Itoa(int(time.Now().UnixNano()))
	name := "__p3acct_src_" + suffix
	plain := "sk-p3acct-" + suffix
	_, srcID, err := a.DB.Exec(
		"INSERT INTO api_sources (user_id, name, base_url, protocol, status) VALUES (NULL,?,?,?,1)",
		name, "https://example.com", "openai")
	if err != nil {
		t.Fatalf("插入测试源失败: %v", err)
	}
	srcIDInt := int(srcID)
	t.Cleanup(func() {
		a.DB.Exec("DELETE FROM source_keys WHERE source_id = ?", srcIDInt)
		a.DB.Exec("DELETE FROM api_sources WHERE id = ?", srcIDInt)
	})
	_, keyID, err := a.DB.Exec(
		"INSERT INTO source_keys (source_id, note, key_value, enabled, shared, account_key) VALUES (?,?,?,?,?, '')",
		srcIDInt, "p3acct", plain, 1, 0)
	if err != nil {
		t.Fatalf("插入测试密钥失败: %v", err)
	}
	keyIDInt := int(keyID)

	if _, err := a.BackfillAccountKeys(); err != nil {
		t.Fatalf("BackfillAccountKeys 报错: %v", err)
	}
	row, err := a.DB.QueryRow("SELECT account_key, key_value FROM source_keys WHERE id = ?", keyIDInt)
	if err != nil || row == nil {
		t.Fatalf("读回填后的密钥失败: %v", err)
	}
	want := RelayAccountKey("openai", plain)
	if got := strOf(row, "account_key"); got != want {
		t.Fatalf("回填后 account_key=%q，期望 %q", got, want)
	}
	if got := a.AccountKeyForRow("openai", row); got != want {
		t.Fatalf("AccountKeyForRow 读列值=%q，期望 %q", got, want)
	}

	// 再跑一次幂等：本行 account_key 不变，且回填不会改坏它。
	if _, err := a.BackfillAccountKeys(); err != nil {
		t.Fatalf("第二次 BackfillAccountKeys 报错: %v", err)
	}
	row2, err := a.DB.QueryRow("SELECT account_key FROM source_keys WHERE id = ?", keyIDInt)
	if err != nil || row2 == nil {
		t.Fatalf("第二次读密钥失败: %v", err)
	}
	if got := strOf(row2, "account_key"); got != want {
		t.Fatalf("第二次回填后 account_key=%q，期望 %q（应幂等）", got, want)
	}
}
