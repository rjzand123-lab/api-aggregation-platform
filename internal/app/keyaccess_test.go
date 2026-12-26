// 阶段 7 T7.5/T7.6 访问控制判定的纯函数单测（不依赖 DB/Redis/HTTP）。
package app

import (
	"strings"
	"testing"
)

// KeyAccessList：两种存储形态（JSON 数组 / 逗号换行分隔）与去重
func TestKeyAccessListParsing(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{"   \n\t ", nil},
		{"a,b,c", []string{"a", "b", "c"}},
		{"a\nb\n c ", []string{"a", "b", "c"}},
		{"a，b；c", []string{"a", "b", "c"}},
		{"a,a,b", []string{"a", "b"}},
		{`["gpt-4o","claude-3-5-sonnet"]`, []string{"gpt-4o", "claude-3-5-sonnet"}},
		{`["a", "a"]`, []string{"a"}},
		{`["a", 12]`, []string{"a", "12"}},
		{"[broken", []string{"[broken"}}, // 非法 JSON 继续按分隔串，整条不丢
	}
	for _, c := range cases {
		got := KeyAccessList(c.raw)
		if len(got) != len(c.want) {
			t.Fatalf("KeyAccessList(%q) = %v, want %v", c.raw, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("KeyAccessList(%q)[%d] = %q, want %q", c.raw, i, got[i], c.want[i])
			}
		}
	}
}

func keyWithAccess(kv map[string]any) map[string]any {
	if kv == nil {
		kv = map[string]any{}
	}
	return kv
}

// IP 白名单：空=不限；命中放行；不命中 ip_not_allowed；IPv4/IPv6/CIDR 都认
func TestKeyAccessIPWhitelist(t *testing.T) {
	if r := KeyAccessIP(nil, "1.2.3.4"); r != "" {
		t.Fatalf("nil key 必须放行，got %s", r)
	}
	if r := KeyAccessIP(keyWithAccess(nil), "1.2.3.4"); r != "" {
		t.Fatalf("空白名单必须放行，got %s", r)
	}
	k := keyWithAccess(map[string]any{"ip_whitelist": "10.0.0.5, 192.168.1.0/24"})
	if r := KeyAccessIP(k, "10.0.0.5"); r != "" {
		t.Fatalf("白名单内应放行，got %s", r)
	}
	if r := KeyAccessIP(k, "192.168.1.77"); r != "" {
		t.Fatalf("CIDR 内应放行，got %s", r)
	}
	if r := KeyAccessIP(k, "8.8.8.8"); r != KeyAccessIPNotAllowed {
		t.Fatalf("白名单外应拒绝，got %q", r)
	}
	// IPv6 与 CIDR
	k6 := keyWithAccess(map[string]any{"ip_whitelist": "2001:db8::/32"})
	if r := KeyAccessIP(k6, "2001:db8::1"); r != "" {
		t.Fatalf("IPv6 CIDR 内应放行，got %s", r)
	}
	if r := KeyAccessIP(k6, "2001:db9::1"); r != KeyAccessIPNotAllowed {
		t.Fatalf("IPv6 CIDR 外应拒绝，got %q", r)
	}
}

// 黑名单优先：同时在白名单与黑名单里 → 黑名单赢（顺序不可调换）
func TestKeyAccessIPBlacklistWins(t *testing.T) {
	k := keyWithAccess(map[string]any{
		"ip_whitelist": "10.0.0.0/24",
		"ip_blacklist": "10.0.0.9,192.168.1.0/24",
	})
	if r := KeyAccessIP(k, "10.0.0.9"); r != KeyAccessIPBlocked {
		t.Fatalf("黑名单必须优先于白名单，got %q", r)
	}
	if r := KeyAccessIP(k, "10.0.0.10"); r != "" {
		t.Fatalf("白名单内且不在黑名单应放行，got %q", r)
	}
	// 只有黑名单，无白名单
	k2 := keyWithAccess(map[string]any{"ip_blacklist": "203.0.113.0/24"})
	if r := KeyAccessIP(k2, "203.0.113.5"); r != KeyAccessIPBlocked {
		t.Fatalf("黑名单命中应拒绝，got %q", r)
	}
	if r := KeyAccessIP(k2, "8.8.8.8"); r != "" {
		t.Fatalf("无白名单时未命中黑名单应放行，got %q", r)
	}
}

// 真实 IP 为空/非法：白名单非空时保守拒绝（不能把「不知道来源」当成「来源在白名单」）
func TestKeyAccessIPUnknownSource(t *testing.T) {
	k := keyWithAccess(map[string]any{"ip_whitelist": "10.0.0.1"})
	if r := KeyAccessIP(k, ""); r != KeyAccessIPNotAllowed {
		t.Fatalf("IP 解析失败 + 白名单非空必须拒绝，got %q", r)
	}
	if r := KeyAccessIP(k, "not-an-ip"); r != KeyAccessIPNotAllowed {
		t.Fatalf("非法 IP + 白名单非空必须拒绝，got %q", r)
	}
	// 黑名单只有 CIDR 时，非法 IP 也不放行到「拒绝」以外（不 panic、不放行白名单）
	kb := keyWithAccess(map[string]any{"ip_blacklist": "10.0.0.0/8"})
	if r := KeyAccessIP(kb, "not-an-ip"); r != "" {
		t.Fatalf("非法 IP 未命中黑名单时不应误判 blacklist，got %q", r)
	}
	// 带端口的地址：先规范化再比
	if r := KeyAccessIP(k, "10.0.0.1:5678"); r != "" {
		t.Fatalf("带端口的白名单 IP 应规范化后命中，got %q", r)
	}
}

// 模型权限：空回退 key_tiers（不拦）；非空严格拦截；档位前缀用裸名匹配
func TestKeyAccessModel(t *testing.T) {
	if r := KeyAccessModel(nil, "gpt-4o"); r != "" {
		t.Fatalf("nil key 放行，got %s", r)
	}
	if r := KeyAccessModel(keyWithAccess(nil), "gpt-4o"); r != "" {
		t.Fatalf("allowed_models 空 → 回退 key_tiers，应放行，got %s", r)
	}
	k := keyWithAccess(map[string]any{"allowed_models": `["gpt-4o","claude-3-5-sonnet"]`})
	if r := KeyAccessModel(k, "gpt-4o"); r != "" {
		t.Fatalf("列表内模型应放行，got %s", r)
	}
	if r := KeyAccessModel(k, "claude-3-5-sonnet"); r != "" {
		t.Fatalf("列表内模型应放行，got %s", r)
	}
	if r := KeyAccessModel(k, "gpt-4o-mini"); r != KeyAccessModelForbidden {
		t.Fatalf("列表外模型应拒绝，got %q", r)
	}
	if r := KeyAccessModel(k, ""); r != "" {
		t.Fatalf("无模型名（如列表接口）不拦截，got %q", r)
	}
	// 请求带档位前缀：裸名在列表里 → 放行
	if r := KeyAccessModel(k, "中等/gpt-4o"); r != "" {
		t.Fatalf("档位前缀 + 裸名在列表应放行，got %q", r)
	}
	if r := KeyAccessModel(k, "最高/未知模型"); r != KeyAccessModelForbidden {
		t.Fatalf("档位前缀 + 裸名不在列表应拒绝，got %q", r)
	}
	// 逗号串写法同样生效；裸名列表也接受带前缀的完整名
	k2 := keyWithAccess(map[string]any{"allowed_models": "gpt-4o, gemini-2.5-pro"})
	if r := KeyAccessModel(k2, "gemini-2.5-pro"); r != "" {
		t.Fatalf("逗号串列表应放行，got %s", r)
	}
	if r := KeyAccessModel(k2, "o3"); r != KeyAccessModelForbidden {
		t.Fatalf("逗号串列表外应拒绝，got %s", r)
	}
	// 通配
	if r := KeyAccessModel(keyWithAccess(map[string]any{"allowed_models": "*"}), "anything"); r != "" {
		t.Fatalf("通配应放行，got %s", r)
	}
}

// 源权限：空=不限；非空时必须命中；源 ID 未知时保守拒绝
func TestKeyAccessSource(t *testing.T) {
	if r := KeyAccessSource(nil, 7); r != "" {
		t.Fatalf("nil key 放行，got %s", r)
	}
	if r := KeyAccessSource(keyWithAccess(nil), 7); r != "" {
		t.Fatalf("allowed_sources 空 → 不限，got %s", r)
	}
	k := keyWithAccess(map[string]any{"allowed_sources": "3,7,9"})
	for _, id := range []int{3, 7, 9} {
		if r := KeyAccessSource(k, id); r != "" {
			t.Fatalf("源 %d 在列表内应放行，got %s", id, r)
		}
	}
	if r := KeyAccessSource(k, 5); r != KeyAccessSourceForbidden {
		t.Fatalf("源 5 不在列表应拒绝，got %q", r)
	}
	if r := KeyAccessSource(k, 0); r != KeyAccessSourceForbidden {
		t.Fatalf("源 ID 未知（0）+ 白名单非空应保守拒绝，got %q", r)
	}
	if !KeyAccessSourceAllowedID(k, 7) || KeyAccessSourceAllowedID(k, 5) {
		t.Fatal("KeyAccessSourceAllowedID 与 KeyAccessSource 口径不一致")
	}
	// JSON 数组 + source_ 前缀兼容写法
	k2 := keyWithAccess(map[string]any{"allowed_sources": `["source_11"]`})
	if r := KeyAccessSource(k2, 11); r != "" {
		t.Fatalf("source_ 前缀兼容写法应命中，got %s", r)
	}
}

// 总判定顺序：IP 黑 → IP 白 → 模型（黑名单否决一切，模型拒绝先于源判定）
func TestKeyAccessCheckOrder(t *testing.T) {
	k := keyWithAccess(map[string]any{
		"ip_blacklist":   "8.8.8.8",
		"ip_whitelist":   "8.8.8.8, 1.1.1.1",
		"allowed_models": "gpt-4o",
	})
	if r := KeyAccessCheck(k, "8.8.8.8", "gpt-4o"); r != KeyAccessIPBlocked {
		t.Fatalf("黑名单必须最先判定，got %q", r)
	}
	if r := KeyAccessCheck(k, "1.1.1.1", "gpt-4o"); r != "" {
		t.Fatalf("全通过应放行，got %q", r)
	}
	if r := KeyAccessCheck(k, "2.2.2.2", "gpt-4o"); r != KeyAccessIPNotAllowed {
		t.Fatalf("白名单外必须拒绝，got %q", r)
	}
	if r := KeyAccessCheck(k, "1.1.1.1", "gpt-4o-mini"); r != KeyAccessModelForbidden {
		t.Fatalf("模型越权必须拒绝，got %q", r)
	}
}

// 阶段 7 T7.4：6 列迁移项完整、挂载到 schemaMigrationsCore、幂等清单可重复
func TestMigrateKeyAccessCols(t *testing.T) {
	want := map[string]string{
		"ip_whitelist":    "text",
		"ip_blacklist":    "text",
		"allowed_models":  "text",
		"allowed_sources": "text",
		"max_concurrent":  "int(11)",
		"tpm_limit":       "int(11)",
	}
	seen := map[string]bool{}
	for _, c := range schemaMigrationsCore {
		if c.Table != "client_keys" {
			continue
		}
		if ddl, ok := want[c.Column]; ok {
			seen[c.Column] = true
			if !strings.Contains(c.DDL, ddl) {
				t.Errorf("client_keys.%s 的 DDL 应含 %q，实际 %q", c.Column, ddl, c.DDL)
			}
			if c.Why == "" {
				t.Errorf("client_keys.%s 缺少 Why 说明（告警日志需要）", c.Column)
			}
		}
	}
	for col := range want {
		if !seen[col] {
			t.Errorf("schemaMigrationsCore 缺少 client_keys.%s 的补列迁移", col)
		}
	}
	if len(schemaMigrationKeyAccessCols) != 6 {
		t.Errorf("T7.4 补列应为 6 条，实际 %d", len(schemaMigrationKeyAccessCols))
	}
	// 幂等性：每条列名在同一个清单里只出现一次（重复条目会让指纹漂移）
	count := map[string]int{}
	for _, c := range schemaMigrationKeyAccessCols {
		count[c.Table+"."+c.Column]++
		if count[c.Table+"."+c.Column] > 1 {
			t.Errorf("迁移清单出现重复条目 %s.%s", c.Table, c.Column)
		}
	}
}
