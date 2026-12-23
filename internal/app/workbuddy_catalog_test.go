package app

import "testing"

// TestWorkBuddyExtractModelItemsCliRoster 上游 agents 有 cli 清单时只保留清单里的模型
func TestWorkBuddyExtractModelItemsCliRoster(t *testing.T) {
	root := map[string]any{
		"data": map[string]any{
			"models": []any{
				map[string]any{"id": "auto", "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "deepseek-v4.1-flash", "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "hy4dev-exp1", "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "disabled-model", "disabled": true, "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "no-limit", "maxInputTokens": 0, "maxOutputTokens": 0},
			},
			"agents": []any{map[string]any{"name": "cli", "models": []any{"deepseek-v4.1-flash"}}},
		},
	}
	items := extractModelItems(root)
	if len(items) != 1 || items[0].ID != "deepseek-v4.1-flash" {
		t.Fatalf("应只保留 cli 清单里的模型：%v", items)
	}
}

// TestWorkBuddyExtractModelItemsFilters 没有 cli 清单时仍过滤路由模型、停用与无上限条目
func TestWorkBuddyExtractModelItemsFilters(t *testing.T) {
	root := map[string]any{
		"data": map[string]any{
			"models": []any{
				map[string]any{"id": "auto", "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "default-model", "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "real-model", "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "disabled-model", "disabled": true, "maxInputTokens": 1000, "maxOutputTokens": 100},
				map[string]any{"id": "no-limit", "maxInputTokens": 0, "maxOutputTokens": 0},
			},
		},
	}
	items := extractModelItems(root)
	if len(items) != 1 || items[0].ID != "real-model" {
		t.Fatalf("应只保留真实模型：%v", items)
	}
}

// TestWorkBuddyCatalogHeaders 目录请求必须用插件国区复合 UA 并带 X-Agent-Purpose
func TestWorkBuddyCatalogHeaders(t *testing.T) {
	in := []HeaderKV{{"User-Agent", workbuddyClientUA}, {"Authorization", "Bearer x"}}
	out := workbuddyCatalogHeaders(in)
	gotUA, gotPurpose := "", ""
	for _, h := range out {
		if h.Name == "User-Agent" { gotUA = h.Value }
		if h.Name == "X-Agent-Purpose" { gotPurpose = h.Value }
	}
	if gotUA != workbuddyCatalogUA {
		t.Fatalf("目录 UA 应为 %q，得到 %q", workbuddyCatalogUA, gotUA)
	}
	if gotPurpose != "conversation" {
		t.Fatalf("缺 X-Agent-Purpose: conversation，得到 %q", gotPurpose)
	}
	if in[0].Value != workbuddyClientUA {
		t.Fatal("不应改动传入的请求头切片")
	}
}
